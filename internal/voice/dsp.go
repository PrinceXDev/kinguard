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
	ltas     []float32 // mean power per long-term-spectrum point (ltasPoints)
	bands    []float32 // mean power per picture row (vizRows)
	core     float64   // mean power in the 300-3000 Hz speech band
	speech   bool
	f0       float64 // Hz, 0 = unvoiced
	aperiod  float64 // YIN aperiodicity at the chosen lag (lower = cleaner)
	zeroFrac float64 // share of samples that are digital zero
}

const hopSec = 0.010

// bandGrid maps FFT bins onto a few dozen mel-spaced bands. Frames keep only
// these band means, never the full spectrum: a 3-minute 192 kHz upload would
// otherwise hold gigabytes of per-frame spectra.
type bandGrid struct {
	hz     []float64 // band centre (LTAS) or lower edge (picture; one extra upper edge)
	k0, k1 []int     // FFT bin range [k0, k1)
}

const (
	ltasPoints = 96
	vizRows    = 64
)

// ltasGrid: 96 mel-spaced points, each averaging bins within ±100 Hz.
func ltasGrid(rate, n int) bandGrid {
	binHz := float64(rate) / float64(n)
	bins := n/2 + 1
	lo, hi := mel(60), mel(float64(rate)/2)
	var g bandGrid
	for i := 0; i < ltasPoints; i++ {
		f := imel(lo + (hi-lo)*float64(i)/float64(ltasPoints-1))
		k0 := max(0, int((f-100)/binHz))
		k1 := min(bins, int((f+100)/binHz)+1)
		if k1 <= k0 {
			k0, k1 = min(bins-1, int(f/binHz)), min(bins, int(f/binHz)+1)
		}
		g.hz, g.k0, g.k1 = append(g.hz, f), append(g.k0, k0), append(g.k1, k1)
	}
	return g
}

// vizGrid: 64 mel-spaced rows between 60 Hz and Nyquist.
func vizGrid(rate, n int) bandGrid {
	binHz := float64(rate) / float64(n)
	bins := n/2 + 1
	lo, hi := mel(60), mel(float64(rate)/2)
	var g bandGrid
	for i := 0; i <= vizRows; i++ {
		g.hz = append(g.hz, imel(lo+(hi-lo)*float64(i)/vizRows))
	}
	for r := 0; r < vizRows; r++ {
		k0 := min(bins-1, int(g.hz[r]/binHz))
		k1 := min(bins, max(k0+1, int(g.hz[r+1]/binHz)))
		g.k0, g.k1 = append(g.k0, k0), append(g.k1, k1)
	}
	return g
}

func (g bandGrid) reduce(p []float64) []float32 {
	out := make([]float32, len(g.k0))
	for i := range g.k0 {
		var s float64
		for k := g.k0[i]; k < g.k1[i]; k++ {
			s += p[k]
		}
		out[i] = float32(s / float64(g.k1[i]-g.k0[i]))
	}
	return out
}

// analyseFrames computes level and band spectrum for each hop.
func analyseFrames(a *Audio) ([]frame, int) {
	rate := a.Rate
	n := nextPow2(int(0.032 * float64(rate)))
	hop := int(hopSec * float64(rate))
	win := hann(n)
	eps, canZero := a.zeroEps()
	x := a.Samples
	var frames []frame
	re, im := make([]float64, n), make([]float64, n)
	p := make([]float64, n/2+1) // reused: only band means survive the frame
	binHz := float64(rate) / float64(n)
	lg, vg := ltasGrid(rate, n), vizGrid(rate, n)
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
		var tot, hf, logSum, core float64
		coreN := 0
		for k := range p {
			p[k] = re[k]*re[k] + im[k]*im[k]
			tot += p[k]
			f := float64(k) * binHz
			if f >= 2000 {
				hf += p[k]
			}
			if f >= 300 && f <= 3000 {
				core += p[k]
				coreN++
			}
			logSum += math.Log(p[k] + 1e-20)
		}
		mean := tot / float64(len(p))
		flat := 0.0
		if mean > 1e-18 {
			flat = math.Exp(logSum/float64(len(p))) / mean
		}
		f := frame{db: toDB(rms), rms: rms, flat: flat, ltas: lg.reduce(p), bands: vg.reduce(p)}
		if coreN > 0 {
			f.core = core / float64(coreN)
		}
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
