package voice

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"runtime"
	"testing"
	"time"
)

func analyse(t *testing.T, b []byte) *Report {
	t.Helper()
	r := AnalyzeBytes(b, false)
	for _, c := range r.Checks {
		if c.Applicable {
			t.Logf("  %-12s susp=%.2f flag=%v  %s", c.ID, c.Suspicion, c.Flag, c.Detail)
		}
	}
	t.Logf("verdict=%s score=%.2f flagged=%v coverage=%.2f metrics=%+v", r.Verdict, r.Score, r.Flagged, r.Coverage, r.Metrics)
	return r
}

func TestHumanLikeVoiceHasNoSigns(t *testing.T) {
	for seed := uint64(1); seed <= 4; seed++ {
		r := analyse(t, EncodeWAV(Human(12, seed), 44100))
		if r.Synthetic() || r.Verdict != NoSigns {
			t.Fatalf("seed %d: human-like fixture judged %s (score %.2f, flagged %v)", seed, r.Verdict, r.Score, r.Flagged)
		}
	}
}

func TestCloneIsLikelySynthetic(t *testing.T) {
	for seed := uint64(1); seed <= 4; seed++ {
		r := analyse(t, EncodeWAV(Clone(12, seed), 44100))
		if r.Verdict != LikelySynthetic {
			t.Fatalf("seed %d: clone fixture judged %s (score %.2f, flagged %v)", seed, r.Verdict, r.Score, r.Flagged)
		}
		if !has(r.Flagged, "seam") || !has(r.Flagged, "background") {
			t.Fatalf("seed %d: expected seam and background flags, got %v", seed, r.Flagged)
		}
	}
}

// Over a phone line the container checks are blind; the voice-production
// checks must still carry the verdict.
func TestPhoneCloneStillCaught(t *testing.T) {
	r := analyse(t, EncodeULawWAV(PhoneClone(12, 3), 8000))
	if r.Format != "ulaw" || !r.Telephony {
		t.Fatalf("format %s telephony %v", r.Format, r.Telephony)
	}
	if !r.Synthetic() {
		t.Fatalf("phone clone judged %s (score %.2f)", r.Verdict, r.Score)
	}
	for _, c := range r.Checks {
		if (c.ID == "seam" || c.ID == "background") && c.Applicable {
			t.Fatalf("%s must not run on 8 kHz mu-law", c.ID)
		}
	}
}

// A re-encoded upload must not be judged on its bandwidth.
func TestTranscodedSkipsSeam(t *testing.T) {
	r := AnalyzeBytes(EncodeWAV(Clone(12, 1), 44100), true)
	for _, c := range r.Checks {
		if c.ID == "seam" && c.Applicable {
			t.Fatal("seam check ran on transcoded audio")
		}
	}
}

func TestInconclusive(t *testing.T) {
	cases := map[string]struct {
		b    []byte
		want string
	}{
		"short":   {EncodeWAV(Human(1, 1), 44100), ReasonTooShort},
		"silence": {EncodeWAV(make([]float64, 44100*4), 44100), ReasonTooQuiet},
		"garbage": {[]byte("RIFF....WAVEjunkjunk"), ReasonDecode},
		"not wav": {[]byte("ID3 an mp3 file"), ReasonDecode},
	}
	for name, c := range cases {
		r := AnalyzeBytes(c.b, false)
		if r.Verdict != Inconclusive || r.Reason != c.want {
			t.Errorf("%s: got %s/%s want inconclusive/%s", name, r.Verdict, r.Reason, c.want)
		}
		if r.Synthetic() {
			t.Errorf("%s: an unreadable file must never count as synthetic", name)
		}
	}
}

// Hostile headers: sizes larger than the file, zero channels, absurd rates.
func TestDecodeHostileHeaders(t *testing.T) {
	good := EncodeWAV(Human(2, 1), 16000)
	big := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(big[40:], 0xFFFFFF00)
	if a, err := DecodeWAV(big); err != nil || len(a.Samples) == 0 {
		t.Fatalf("oversized data chunk: %v", err)
	}
	zero := append([]byte(nil), good...)
	binary.LittleEndian.PutUint16(zero[22:], 0)
	if _, err := DecodeWAV(zero); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("zero channels: %v", err)
	}
	fast := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(fast[24:], 10_000_000)
	if _, err := DecodeWAV(fast); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("absurd rate: %v", err)
	}
	for cut := 0; cut < 60; cut++ { // truncated anywhere: never panic
		_, _ = DecodeWAV(good[:cut])
	}
}

func TestG711RoundTrip(t *testing.T) {
	for _, v := range []float64{0, 0.001, -0.25, 0.5, -0.99} {
		got := ulaw(ulawEncode(int(v * 32767)))
		if math.Abs(got-v) > 0.03 {
			t.Errorf("ulaw %v -> %v", v, got)
		}
	}
	if a := alaw(0xD5); math.Abs(a) > 0.001 { // A-law near-zero code
		t.Errorf("alaw zero code -> %v", a)
	}
}

func TestStereoAndFloatDecode(t *testing.T) {
	// 2-channel 32-bit float, one sample frame (0.5, -0.5) -> mono 0.
	b := EncodeWAV([]float64{0}, 16000)
	binary.LittleEndian.PutUint16(b[20:], 3)
	binary.LittleEndian.PutUint16(b[22:], 2)
	binary.LittleEndian.PutUint16(b[34:], 32)
	data := make([]byte, 8)
	binary.LittleEndian.PutUint32(data[0:], math.Float32bits(0.5))
	binary.LittleEndian.PutUint32(data[4:], math.Float32bits(-0.5))
	binary.LittleEndian.PutUint32(b[40:], 8)
	b = append(b[:44], data...)
	a, err := DecodeWAV(b)
	if err != nil || a.Format != "float32" || len(a.Samples) != 1 || a.Samples[0] != 0 {
		t.Fatalf("float stereo: %+v %v", a, err)
	}
}

func has(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// A long, high-rate upload must stay bounded in memory and time: frames keep
// band means, never full spectra, and samples are capped.
func TestLongHighRateUploadIsBounded(t *testing.T) {
	const rate, secs = 192000, 40
	x := make([]float64, rate*secs)
	r := &prng{s: 99}
	for i := range x {
		x[i] = 0.05 * r.norm()
	}
	b := EncodeWAV(x, rate)
	x = nil
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	rep := AnalyzeBytes(b, false)
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	alloc := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("verdict=%s took=%s allocated=%d MB", rep.Verdict, took, alloc)
	if alloc > 400 {
		t.Fatalf("analysis allocated %d MB", alloc)
	}
	if _, err := json.Marshal(rep); err != nil {
		t.Fatalf("report does not encode: %v", err)
	}
}
