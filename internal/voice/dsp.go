package voice

import (
	"math"
	"sort"
)

// fft is an in-place iterative radix-2 FFT; len(re) must be a power of two.
func fft(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		ang := -2 * math.Pi / float64(size)
		wr, wi := math.Cos(ang), math.Sin(ang)
		for start := 0; start < n; start += size {
			cr, ci := 1.0, 0.0
			for k := 0; k < size/2; k++ {
				a, b := start+k, start+k+size/2
				tr := re[b]*cr - im[b]*ci
				ti := re[b]*ci + im[b]*cr
				re[b], im[b] = re[a]-tr, im[a]-ti
				re[a], im[a] = re[a]+tr, im[a]+ti
				cr, ci = cr*wr-ci*wi, cr*wi+ci*wr
			}
		}
	}
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1))
	}
	return w
}

// frame holds per-10ms measurements.
type frame struct {
	db       float64   // RMS level, dBFS
	rms      float64   // linear RMS
	flat     float64   // spectral flatness 0..1 (1 = white noise)
	hfRatio  float64   // share of energy above 2 kHz
	power    []float64 // power spectrum (bins 0..N/2)
	speech   bool
	f0       float64 // Hz, 0 = unvoiced
	aperiod  float64 // YIN aperiodicity at the chosen lag (lower = cleaner)
	zeroFrac float64 // share of samples that are digital zero
}

const hopSec = 0.010

// analyseFrames computes level and spectrum for each hop.
func analyseFrames(a *Audio) ([]frame, int) {
	rate := a.Rate
	n := nextPow2(int(0.032 * float64(rate)))
	hop := int(hopSec * float64(rate))
	win := hann(n)
	eps, canZero := a.zeroEps()
	x := a.Samples
	var frames []frame
	re, im := make([]float64, n), make([]float64, n)
	binHz := float64(rate) / float64(n)
	for start := 0; start+n <= len(x); start += hop {
		var sum float64
		zeros := 0
		for i := 0; i < n; i++ {
			v := x[start+i]
			sum += v * v
			if canZero && math.Abs(v) <= eps {
				zeros++
			}
			re[i], im[i] = v*win[i], 0
		}
		rms := math.Sqrt(sum / float64(n))
		fft(re, im)
		p := make([]float64, n/2+1)
		var tot, hf, logSum float64
		for k := range p {
			p[k] = re[k]*re[k] + im[k]*im[k]
			tot += p[k]
			if float64(k)*binHz >= 2000 {
				hf += p[k]
			}
			logSum += math.Log(p[k] + 1e-20)
		}
		mean := tot / float64(len(p))
		flat := 0.0
		if mean > 1e-18 {
			flat = math.Exp(logSum/float64(len(p))) / mean
		}
		f := frame{db: toDB(rms), rms: rms, flat: flat, power: p}
		if tot > 0 {
			f.hfRatio = hf / tot
		}
		if canZero {
			f.zeroFrac = float64(zeros) / float64(n)
		}
		frames = append(frames, f)
	}
	return frames, n
}

func toDB(rms float64) float64 {
	if rms < 1e-10 {
		return -200
	}
	return 20 * math.Log10(rms)
}

// markSpeech is an energy voice-activity detector with an adaptive threshold
// and a short hangover so word-internal dips do not split phrases.
func markSpeech(fr []frame) (floor, peak float64) {
	if len(fr) == 0 {
		return -200, -200
	}
	dbs := make([]float64, len(fr))
	for i, f := range fr {
		dbs[i] = f.db
	}
	floor = percentile(dbs, 0.10)
	peak = percentile(dbs, 0.97)
	thr := floor + 0.35*(peak-floor)
	thr = math.Max(thr, floor+9)
	thr = math.Max(thr, peak-40)
	if peak-floor < 6 { // nothing stands out: no speech found
		return floor, peak
	}
	const hang = 4
	left := 0
	for i := range fr {
		if fr[i].db >= thr {
			fr[i].speech, left = true, hang
		} else if left > 0 {
			fr[i].speech = true
			left--
		}
	}
	return floor, peak
}

func percentile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(q * float64(len(s)-1))
	return s[i]
}

func median(v []float64) float64 { return percentile(v, 0.5) }

func meanStd(v []float64) (float64, float64) {
	if len(v) == 0 {
		return 0, 0
	}
	var s float64
	for _, x := range v {
		s += x
	}
	m := s / float64(len(v))
	var q float64
	for _, x := range v {
		q += (x - m) * (x - m)
	}
	return m, math.Sqrt(q / float64(len(v)))
}

// decimate low-passes and downsamples so pitch tracking stays cheap on
// 44.1/48 kHz files. Returns the signal and its rate.
func decimate(x []float64, rate int) ([]float64, int) {
	d := rate / 11025
	if d <= 1 {
		return x, rate
	}
	const taps = 31
	cut := 0.45 / float64(d) // normalised to the input rate
	h := make([]float64, taps)
	w := hann(taps)
	var sum float64
	for i := range h {
		t := float64(i - taps/2)
		if t == 0 {
			h[i] = 2 * cut
		} else {
			h[i] = math.Sin(2*math.Pi*cut*t) / (math.Pi * t)
		}
		h[i] *= w[i]
		sum += h[i]
	}
	for i := range h {
		h[i] /= sum
	}
	out := make([]float64, 0, len(x)/d+1)
	for i := 0; i < len(x); i += d {
		var acc float64
		for k := 0; k < taps; k++ {
			j := i + k - taps/2
			if j >= 0 && j < len(x) {
				acc += h[k] * x[j]
			}
		}
		out = append(out, acc)
	}
	return out, rate / d
}

// yin estimates F0 for one frame (de Cheveigné & Kawahara, 2002).
// Returns 0 when the frame is not periodic enough to be voiced.
func yin(x []float64, start, win, rate int, d, cmnd []float64) (f0, aperiod float64) {
	tauMin, tauMax := rate/500, rate/60
	if start+win+tauMax > len(x) {
		return 0, 1
	}
	for tau := 1; tau <= tauMax; tau++ {
		var s float64
		for j := 0; j < win; j++ {
			diff := x[start+j] - x[start+j+tau]
			s += diff * diff
		}
		d[tau] = s
	}
	cmnd[0] = 1
	var run float64
	for tau := 1; tau <= tauMax; tau++ {
		run += d[tau]
		if run == 0 {
			cmnd[tau] = 1
		} else {
			cmnd[tau] = d[tau] * float64(tau) / run
		}
	}
	const thr = 0.2
	best := -1
	for tau := tauMin; tau <= tauMax; tau++ {
		if cmnd[tau] < thr {
			for tau+1 <= tauMax && cmnd[tau+1] < cmnd[tau] {
				tau++
			}
			best = tau
			break
		}
	}
	if best < 0 {
		return 0, 1
	}
	// Parabolic interpolation for sub-sample lag.
	t := float64(best)
	if best > 1 && best < tauMax {
		a, b, c := cmnd[best-1], cmnd[best], cmnd[best+1]
		if den := a - 2*b + c; den != 0 {
			t += 0.5 * (a - c) / den
		}
	}
	return float64(rate) / t, cmnd[best]
}

// trackPitch fills f0/aperiodicity for speech frames.
func trackPitch(a *Audio, fr []frame) {
	x, rate := decimate(a.Samples, a.Rate)
	hop := hopSec * float64(rate)
	win := int(0.03 * float64(rate))
	tauMax := rate / 60
	d, cmnd := make([]float64, tauMax+2), make([]float64, tauMax+2)
	for i := range fr {
		if !fr[i].speech {
			continue
		}
		start := int(float64(i) * hop)
		f0, ap := yin(x, start, win, rate, d, cmnd)
		if f0 >= 60 && f0 <= 500 {
			fr[i].f0, fr[i].aperiod = f0, ap
		}
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(0, math.Min(1, v))
}
