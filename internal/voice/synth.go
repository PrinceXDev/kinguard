package voice

import "math"

// Lab fixtures. These are formant-synthesised signals, not recordings of
// people: Human carries the traits a live voice on a real line has (pitch and
// loudness tremor, breath noise, breaths, room hiss, uneven pauses) and Clone
// carries the traits voice generators leave (rendered at 22.05 kHz then
// upsampled, steady pitch, clean vowels, digital silence, metronome pauses).
// They exercise the detector end to end; they do not measure real-world
// accuracy, which is what the guardian feedback on the voice page is for.

// prng is a small deterministic xorshift generator, so fixtures are
// byte-identical across runs.
type prng struct{ s uint64 }

func (p *prng) next() uint64 {
	p.s ^= p.s << 13
	p.s ^= p.s >> 7
	p.s ^= p.s << 17
	return p.s
}

func (p *prng) float() float64 { return float64(p.next()>>11) / float64(1<<53) }

func (p *prng) norm() float64 {
	u1 := math.Max(p.float(), 1e-12)
	return math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*p.float())
}

func (p *prng) between(a, b float64) float64 { return a + (b-a)*p.float() }

// vowel formants (Hz) and bandwidths.
var vowels = [][3]float64{{730, 1090, 2440}, {270, 2290, 3010}, {300, 870, 2240}, {530, 1840, 2480}, {570, 840, 2410}, {440, 1020, 2240}}

type style struct {
	rate        int
	jitter      float64 // per-cycle relative period noise
	shimmer     float64 // per-cycle relative amplitude noise
	aspiration  float64 // breath noise inside vowels
	accent      float64 // semitones of pitch movement per syllable
	pauseMin    float64
	pauseMax    float64
	breaths     bool
	hiss        float64 // background noise amplitude
	digitalZero bool
}

// Human renders seconds of human-like speech at 44.1 kHz.
func Human(seconds float64, seed uint64) []float64 {
	return render(seconds, seed, style{rate: 44100, jitter: 0.012, shimmer: 0.09, aspiration: 0.04, accent: 3.5,
		pauseMin: 0.18, pauseMax: 0.95, breaths: true, hiss: 0.0025})
}

// Clone renders clone-like speech: generated at 22.05 kHz and upsampled to
// 44.1 kHz, the way many voice-cloning services deliver audio.
func Clone(seconds float64, seed uint64) []float64 {
	x := render(seconds, seed, style{rate: 22050, jitter: 0.0005, shimmer: 0.004, aspiration: 0.004, accent: 0.6,
		pauseMin: 0.30, pauseMax: 0.32, digitalZero: true})
	return upsample2(x)
}

// PhoneClone is Clone as it arrives over a phone line: 8 kHz, so only the
// voice-production checks can see it.
func PhoneClone(seconds float64, seed uint64) []float64 {
	return render(seconds, seed, style{rate: 8000, jitter: 0.0005, shimmer: 0.004, aspiration: 0.004, accent: 0.6,
		pauseMin: 0.30, pauseMax: 0.32, hiss: 0.002})
}

func render(seconds float64, seed uint64, st style) []float64 {
	r := &prng{s: seed*2654435761 + 88172645463325252}
	rate := float64(st.rate)
	n := int(seconds * rate)
	out := make([]float64, n)
	pos := int(0.35 * rate)
	baseF0 := 135.0
	for pos < n-int(0.6*rate) {
		// One phrase: 4-8 syllables with declining pitch.
		syl := 4 + int(r.float()*5)
		for s := 0; s < syl && pos < n-int(0.3*rate); s++ {
			dur := r.between(0.14, 0.26)
			if st.pauseMin > 0.29 && st.pauseMax < 0.33 {
				dur = 0.2 // machine timing
			}
			f0 := baseF0 * math.Pow(2, (r.norm()*st.accent-float64(s)*0.4*st.accent/3)/12)
			v := vowels[int(r.float()*float64(len(vowels)))]
			pos = syllable(out, pos, int(dur*rate), f0, v, rate, st, r)
		}
		gap := r.between(st.pauseMin, st.pauseMax)
		g := int(gap * rate)
		if st.breaths && gap > 0.3 && r.float() < 0.85 {
			breath(out, pos+int(0.05*rate), int(math.Min(0.35, gap-0.1)*rate), rate, r)
		}
		pos += g
	}
	for i := range out {
		if st.hiss > 0 {
			out[i] += st.hiss * r.norm()
		}
	}
	if st.digitalZero { // generators emit exact zeros between phrases
		for i := range out {
			if math.Abs(out[i]) < 2e-4 {
				out[i] = 0
			}
		}
	}
	return out
}

// syllable writes a glottal pulse train through three formant resonators.
func syllable(out []float64, pos, length int, f0 float64, v [3]float64, rate float64, st style, r *prng) int {
	buf := make([]float64, length)
	t := 0.0
	for t < float64(length) {
		period := math.Max(1, rate/f0*(1+st.jitter*r.norm())) // always advances
		amp := 1 + st.shimmer*r.norm()
		i := int(t)
		if i < length {
			buf[i] += amp
		}
		t += period
	}
	if st.aspiration > 0 {
		for i := range buf {
			buf[i] += st.aspiration * r.norm() * 0.3
		}
	}
	for k, f := range v {
		buf = resonate(buf, f*(1+0.01*r.norm()), 80+40*float64(k), rate)
	}
	// A fricative onset ("s", "f"): the high-frequency energy real speech has.
	if r.float() < 0.6 {
		fl := int(0.05 * rate)
		fric := make([]float64, fl)
		for i := range fric {
			fric[i] = r.norm()
		}
		fric = resonate(fric, math.Min(6000, 0.42*rate), 2500, rate)
		fp := 0.0
		for _, s := range fric {
			fp = math.Max(fp, math.Abs(s))
		}
		for i := range fric {
			if pos+i < len(out) && fp > 0 {
				out[pos+i] += 0.06 * math.Sin(math.Pi*float64(i)/float64(fl)) * fric[i] / fp
			}
		}
		pos += fl / 2
	}
	// Envelope: quick attack, slow release.
	peak := 0.0
	for _, s := range buf {
		peak = math.Max(peak, math.Abs(s))
	}
	if peak == 0 {
		return pos + length
	}
	for i := range buf {
		x := float64(i) / float64(length)
		env := math.Min(1, x/0.12) * math.Min(1, (1-x)/0.25)
		if pos+i < len(out) {
			out[pos+i] += 0.35 * env * buf[i] / peak
		}
	}
	return pos + length
}

func resonate(x []float64, f, bw, rate float64) []float64 {
	rr := math.Exp(-math.Pi * bw / rate)
	a1 := 2 * rr * math.Cos(2*math.Pi*f/rate)
	a2 := -rr * rr
	y := make([]float64, len(x))
	var y1, y2 float64
	for i, s := range x {
		y[i] = s + a1*y1 + a2*y2
		y2, y1 = y1, y[i]
	}
	return y
}

func breath(out []float64, pos, length int, rate float64, r *prng) {
	var lp float64
	for i := 0; i < length && pos+i < len(out); i++ {
		x := float64(i) / float64(length)
		env := math.Sin(math.Pi * x)
		n := r.norm()
		lp = 0.7*lp + 0.3*n // soften the very top end
		out[pos+i] += 0.012 * env * (n - lp)
	}
	_ = rate
}

// upsample2 doubles the rate with a windowed-sinc low-pass at the old
// Nyquist: exactly the seam a 22.05 kHz generator leaves in a 44.1 kHz file.
func upsample2(x []float64) []float64 {
	const taps = 127
	h := make([]float64, taps)
	w := hann(taps)
	for i := range h {
		t := float64(i - taps/2)
		if t == 0 {
			h[i] = 1
		} else {
			h[i] = math.Sin(math.Pi*t/2) / (math.Pi * t / 2)
		}
		h[i] *= w[i]
	}
	z := make([]float64, 2*len(x))
	for i, s := range x {
		z[2*i] = s
	}
	y := make([]float64, len(z))
	for i := range y {
		var acc float64
		for k := 0; k < taps; k++ {
			j := i + k - taps/2
			if j >= 0 && j < len(z) && z[j] != 0 {
				acc += h[k] * z[j]
			}
		}
		y[i] = acc
	}
	return y
}

// EncodeULawWAV writes 8-bit G.711 mu-law mono, the classic voicemail format.
func EncodeULawWAV(samples []float64, rate int) []byte {
	pcm := EncodeWAV(samples, rate) // reuse header layout, then rewrite
	n := len(samples)
	b := make([]byte, 44+n)
	copy(b, pcm[:44])
	put16 := func(o int, v uint16) { b[o], b[o+1] = byte(v), byte(v>>8) }                                           // #nosec G115 -- byte-wise little-endian write
	put32 := func(o int, v uint32) { b[o], b[o+1], b[o+2], b[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) } // #nosec G115 -- as above
	put32(4, uint32(36+n))                                                                                          // #nosec G115 -- n is bounded by the fixture length
	put16(20, 7)
	put32(28, uint32(rate)) // #nosec G115 -- fixture rates are small constants
	put16(32, 1)
	put16(34, 8)
	put32(40, uint32(n)) // #nosec G115 -- as above
	for i, s := range samples {
		b[44+i] = ulawEncode(int(math.Round(clampSample(s) * 32767)))
	}
	return b
}

func ulawEncode(s int) byte {
	const bias, clip = 0x84, 32635
	sign := 0
	if s < 0 {
		s, sign = -s, 0x80
	}
	if s > clip {
		s = clip
	}
	s += bias
	exp := 7
	for mask := 0x4000; s&mask == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mant := (s >> (exp + 3)) & 0x0F
	return ^byte(sign | exp<<4 | mant) // #nosec G115 -- sign, exp and mant together fit in 8 bits
}
