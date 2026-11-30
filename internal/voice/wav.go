// Package voice listens to voicemail audio and turns it into facts about
// whether the voice was machine-made (a voice clone or text-to-speech).
//
// It is deterministic Go signal processing: no model ever hears the audio, so
// a recording cannot carry instructions to the agent, and the parent's voice
// mail never leaves the box. Like the email sender checks, every fact here can
// only lower trust: a clean result proves nothing, a flag is evidence.
package voice

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Limits for untrusted uploads.
const (
	MaxBytes   = 24 << 20
	MaxSeconds = 180
	MinRate    = 4000
	MaxRate    = 192000
	// MaxSamples caps decoded audio (3 minutes at 48 kHz, ~70 MB as float64)
	// whatever the rate, so one upload's memory is bounded.
	MaxSamples = MaxSeconds * 48000
)

var (
	ErrNotWAV      = errors.New("not a WAV file")
	ErrUnsupported = errors.New("unsupported WAV encoding")
	ErrCorrupt     = errors.New("corrupt WAV file")
	ErrEmpty       = errors.New("no audio samples")
)

// Audio is decoded mono audio in [-1, 1].
type Audio struct {
	Rate     int
	Channels int
	Bits     int
	Format   string // pcm8 | pcm16 | pcm24 | pcm32 | float32 | float64 | ulaw | alaw
	Samples  []float64
	// Truncated: longer than MaxSeconds; only the start was analysed.
	Truncated bool
	// Transcoded: the audio went through a lossy codec or resampler before
	// reaching us (e.g. a browser decoding an MP3), so container-level checks
	// such as the bandwidth seam are not meaningful.
	Transcoded bool
}

// Seconds is the decoded duration.
func (a *Audio) Seconds() float64 {
	if a == nil || a.Rate == 0 {
		return 0
	}
	return float64(len(a.Samples)) / float64(a.Rate)
}

// zeroEps is the largest magnitude that is still "digital zero" for the
// format; nil when the format cannot tell silence from a quiet line
// (companded telephony codes and 8-bit audio quantise room tone to zero).
func (a *Audio) zeroEps() (float64, bool) {
	switch a.Format {
	case "pcm16":
		return 0.5 / 32768, true
	case "pcm24":
		return 0.5 / 8388608, true
	case "pcm32":
		return 0.5 / 2147483648, true
	case "float32", "float64":
		return 1e-7, true
	}
	return 0, false
}

// DecodeWAV parses a RIFF/WAVE file. Every size field is attacker-controlled,
// so lengths are clamped to the bytes actually present.
func DecodeWAV(b []byte) (*Audio, error) {
	if len(b) > MaxBytes {
		b = b[:MaxBytes]
	}
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, ErrNotWAV
	}
	var (
		haveFmt          bool
		format, channels uint16
		rate             uint32
		bits             uint16
		data             []byte
	)
	off := 12
	for off+8 <= len(b) {
		id := string(b[off : off+4])
		size := int64(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := off + 8
		end := int64(body) + size
		if end > int64(len(b)) || size == 0xFFFFFFFF { // streaming writers leave the size unset
			end = int64(len(b))
		}
		chunk := b[body:end]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, ErrCorrupt
			}
			format = binary.LittleEndian.Uint16(chunk[0:2])
			channels = binary.LittleEndian.Uint16(chunk[2:4])
			rate = binary.LittleEndian.Uint32(chunk[4:8])
			bits = binary.LittleEndian.Uint16(chunk[14:16])
			if format == 0xFFFE { // WAVE_FORMAT_EXTENSIBLE: real format is the subformat GUID's first two bytes
				if len(chunk) < 26 {
					return nil, ErrCorrupt
				}
				format = binary.LittleEndian.Uint16(chunk[24:26])
			}
			haveFmt = true
		case "data":
			if data == nil {
				data = chunk
			}
		}
		next := end + (end-int64(body))%2 // chunks are word-aligned
		if next <= int64(off) {
			break
		}
		off = int(next)
	}
	if !haveFmt {
		return nil, ErrCorrupt
	}
	if channels < 1 || channels > 8 || rate < MinRate || rate > MaxRate {
		return nil, fmt.Errorf("%w: %d channels at %d Hz", ErrUnsupported, channels, rate)
	}
	a := &Audio{Rate: int(rate), Channels: int(channels), Bits: int(bits)}
	var dec func([]byte) float64
	switch {
	case format == 1 && bits == 8:
		a.Format, dec = "pcm8", func(p []byte) float64 { return (float64(p[0]) - 128) / 128 }
	case format == 1 && bits == 16:
		a.Format, dec = "pcm16", func(p []byte) float64 {
			return float64(int16(binary.LittleEndian.Uint16(p))) / 32768 // #nosec G115 -- two's-complement sample, reinterpreting the bits is the point
		}
	case format == 1 && bits == 24:
		a.Format, dec = "pcm24", func(p []byte) float64 {
			v := int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24) >> 8 // #nosec G115 -- sign-extends a 24-bit sample
			return float64(v) / 8388608
		}
	case format == 1 && bits == 32:
		a.Format, dec = "pcm32", func(p []byte) float64 {
			return float64(int32(binary.LittleEndian.Uint32(p))) / 2147483648 // #nosec G115 -- two's-complement sample
		}
	case format == 3 && bits == 32:
		a.Format, dec = "float32", func(p []byte) float64 {
			return clampSample(float64(math.Float32frombits(binary.LittleEndian.Uint32(p))))
		}
	case format == 3 && bits == 64:
		a.Format, dec = "float64", func(p []byte) float64 { return clampSample(math.Float64frombits(binary.LittleEndian.Uint64(p))) }
	case format == 6 && bits == 8:
		a.Format, dec = "alaw", func(p []byte) float64 { return alaw(p[0]) }
	case format == 7 && bits == 8:
		a.Format, dec = "ulaw", func(p []byte) float64 { return ulaw(p[0]) }
	default:
		return nil, fmt.Errorf("%w: format %d, %d bits", ErrUnsupported, format, bits)
	}
	width := int(bits) / 8
	frame := width * int(channels) // recomputed: the header's block align is not trusted
	n := len(data) / frame
	if maxN := min(MaxSeconds*int(rate), MaxSamples); n > maxN {
		n, a.Truncated = maxN, true
	}
	if n == 0 {
		return nil, ErrEmpty
	}
	a.Samples = make([]float64, n)
	inv := 1 / float64(channels)
	for i := 0; i < n; i++ {
		base := i * frame
		var s float64
		for c := 0; c < int(channels); c++ {
			s += dec(data[base+c*width : base+(c+1)*width])
		}
		a.Samples[i] = s * inv
	}
	return a, nil
}

func clampSample(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(-1, math.Min(1, v))
}

// G.711 decoders.
func ulaw(u byte) float64 {
	u = ^u
	exp := (u >> 4) & 7
	s := ((int(u&0x0F) << 3) + 0x84) << exp
	s -= 0x84
	if u&0x80 != 0 {
		s = -s
	}
	return float64(s) / 32768
}

func alaw(v byte) float64 {
	v ^= 0x55
	exp := (v >> 4) & 7
	m := int(v & 0x0F)
	var s int
	if exp == 0 {
		s = (m << 4) + 8
	} else {
		s = ((m << 4) + 0x108) << (exp - 1)
	}
	if v&0x80 == 0 {
		s = -s
	}
	return float64(s) / 32768
}

// EncodeWAV writes mono 16-bit PCM. Used by the fixture generator and tests.
// Inputs beyond the analysis limits are clipped so every header field fits.
func EncodeWAV(samples []float64, rate int) []byte {
	rate = max(MinRate, min(MaxRate, rate))
	if limit := MaxSeconds * rate; len(samples) > limit {
		samples = samples[:limit]
	}
	n := len(samples)
	b := make([]byte, 44+2*n)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n)) // #nosec G115 -- n <= MaxSeconds*MaxRate
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))   // #nosec G115 -- rate clamped above
	binary.LittleEndian.PutUint32(b[28:], uint32(rate*2)) // #nosec G115 -- as above
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n)) // #nosec G115 -- as above
	for i, s := range samples {
		v := math.Round(clampSample(s) * 32767)
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(int16(v))) // #nosec G115 -- v is in [-32767, 32767]
	}
	return b
}
