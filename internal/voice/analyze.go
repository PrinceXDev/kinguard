package voice

import (
	"fmt"
	"math"
	"time"
)

// Verdicts, weakest to strongest. Only the last two lower trust.
const (
	Inconclusive      = "inconclusive"
	NoSigns           = "no_signs"
	PossiblySynthetic = "possibly_synthetic"
	LikelySynthetic   = "likely_synthetic"
)

// Inconclusive reasons (closed set; shown on the metrics page).
const (
	ReasonDecode   = "decode_error"
	ReasonTooShort = "too_short"
	ReasonNoSpeech = "no_speech"
	ReasonTooQuiet = "too_quiet"
	ReasonCoverage = "too_few_checks"
)

// Report is everything Kinguard learned from one recording. It holds numbers
// and enums only: safe to show the planner, the audit log and the dashboard.
type Report struct {
	Checked    bool     `json:"checked"` // false when there was no usable audio
	Verdict    string   `json:"verdict"`
	Score      float64  `json:"score"` // 0..1 synthetic likelihood
	Reason     string   `json:"reason,omitempty"`
	Error      string   `json:"error,omitempty"`
	Duration   float64  `json:"duration_sec"`
	Speech     float64  `json:"speech_sec"`
	Rate       int      `json:"sample_rate"`
	Format     string   `json:"format"`
	Channels   int      `json:"channels"`
	Truncated  bool     `json:"truncated,omitempty"`
	Transcoded bool     `json:"transcoded,omitempty"`
	Telephony  bool     `json:"telephony"` // band-limited like a phone line
	Coverage   float64  `json:"coverage"`  // share of check weight that could run
	Flagged    []string `json:"flagged"`
	Checks     []Check  `json:"checks"`
	Metrics    Metrics  `json:"metrics"`
	LatencyMS  int64    `json:"latency_ms"`
	Viz        *Viz     `json:"viz,omitempty"`
}

// Synthetic reports whether the voice should lower trust.
func (r *Report) Synthetic() bool {
	return r != nil && (r.Verdict == LikelySynthetic || r.Verdict == PossiblySynthetic)
}

// Check is one named forensic test.
type Check struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Applicable bool    `json:"applicable"`
	Suspicion  float64 `json:"suspicion"` // 0..1
	Weight     float64 `json:"weight"`
	Flag       bool    `json:"flag"`
	Detail     string  `json:"detail"` // measured values, Go template
	Why        string  `json:"why"`    // what a real voice does
}

// Metrics are the raw measurements behind the checks.
type Metrics struct {
	FloorDB      float64 `json:"floor_db"`
	ZeroFrac     float64 `json:"zero_frac"`
	EdgeHz       float64 `json:"edge_hz"`
	EdgeDropDB   float64 `json:"edge_drop_db"`
	F0Mean       float64 `json:"f0_mean_hz"`
	F0RangeST    float64 `json:"f0_range_st"`
	Jitter       float64 `json:"jitter"`
	Shimmer      float64 `json:"shimmer"`
	Aperiodicity float64 `json:"aperiodicity"`
	Breaths      int     `json:"breaths"`
	LongPauses   int     `json:"long_pauses"`
	Pauses       int     `json:"pauses"`
	PauseCV      float64 `json:"pause_cv"`
	VoicedSec    float64 `json:"voiced_sec"`
	ClipFrac     float64 `json:"clip_frac"`
	PeakDB       float64 `json:"peak_db"`
}

// Viz is a compact picture of the recording for the dashboard only; it is
// left out of the audit log.
type Viz struct {
	Cols     int          `json:"cols"`
	Rows     int          `json:"rows"`
	Spec     []byte       `json:"spec"` // rows*cols, row-major from the lowest band, 0..255 (JSON: base64)
	BandHz   []float64    `json:"band_hz"`
	Pitch    []float64    `json:"pitch"` // per column, Hz, 0 = unvoiced
	Level    []float64    `json:"level"` // per column, dBFS
	LTAS     []float64    `json:"ltas"`  // dB relative to the 300-3000 Hz speech band
	LTASHz   []float64    `json:"ltas_hz"`
	Speech   [][2]float64 `json:"speech"` // speech intervals, seconds
	PauseSeg []Pause      `json:"pauses"`
}

type Pause struct {
	Start  float64 `json:"start"`
	End    float64 `json:"end"`
	Breath bool    `json:"breath"`
	Zero   bool    `json:"digital_zero"`
}

// Failed builds the report for audio that could not be read. The voicemail
// is still checked from its transcript; the voice is just unverified.
func Failed(err error) *Report {
	return &Report{Verdict: Inconclusive, Reason: ReasonDecode, Error: err.Error(), Flagged: []string{}, Checks: []Check{}}
}

// AnalyzeBytes decodes and analyses a WAV upload.
func AnalyzeBytes(b []byte, transcoded bool) *Report {
	t0 := time.Now()
	a, err := DecodeWAV(b)
	if err != nil {
		r := Failed(err)
		r.LatencyMS = time.Since(t0).Milliseconds()
		return r
	}
	a.Transcoded = transcoded
	r := Analyze(a)
	r.LatencyMS = time.Since(t0).Milliseconds()
	return r
}

// Weights: how much one fully-suspicious check moves the score. Checks
// combine as a noisy-OR, and "likely" needs two independent flags, so no
// single measurement can brand a voice as fake on its own.
var weights = map[string]float64{
	"background": 0.55, "seam": 0.6, "jitter": 0.45, "periodicity": 0.35,
	"intonation": 0.3, "shimmer": 0.3, "breath": 0.3, "rhythm": 0.3,
}

var checkOrder = []string{"background", "seam", "jitter", "periodicity", "intonation", "shimmer", "breath", "rhythm"}

var labels = map[string]string{
	"background":  "Background noise",
	"seam":        "Bandwidth seam",
	"jitter":      "Pitch micro-tremor",
	"periodicity": "Harmonic purity",
	"intonation":  "Intonation range",
	"shimmer":     "Loudness micro-tremor",
	"breath":      "Breathing",
	"rhythm":      "Pause rhythm",
}

var whys = map[string]string{
	"background":  "A phone line or room always hisses a little between words. Generated speech often drops to perfect digital silence.",
	"seam":        "Many voice generators work at 16-24 kHz and are upsampled, leaving a brick-wall cutoff far below the file's limit.",
	"jitter":      "Vocal folds never repeat exactly; real pitch wobbles cycle to cycle. Vocoders produce unnaturally steady pitch.",
	"periodicity": "Real voices carry breath noise inside every vowel. Synthetic vowels are often too clean.",
	"intonation":  "A person in distress moves their pitch a lot. Flat, narrow intonation is typical of synthetic speech.",
	"shimmer":     "Real loudness flutters from moment to moment; generated audio is often smooth.",
	"breath":      "People inhale between phrases. Most clones leave the breaths out.",
	"rhythm":      "Human pauses vary in length. Generated speech often pauses with machine-like regularity.",
}

// Analyze runs every check on decoded audio.
func Analyze(a *Audio) *Report {
	r := &Report{Checked: true, Rate: a.Rate, Format: a.Format, Channels: a.Channels, Truncated: a.Truncated,
		Transcoded: a.Transcoded, Duration: round(a.Seconds(), 2), Flagged: []string{}}
	fr, n := analyseFrames(a)
	if a.Seconds() < 1.5 || len(fr) < 50 {
		r.Verdict, r.Reason = Inconclusive, ReasonTooShort
		r.Checks = naChecks()
		return r
	}
	floor, peak := markSpeech(fr)
	r.Metrics.PeakDB = round(peak, 1)
	trackPitch(a, fr)

	hop := hopSec
	ft := func(i int) float64 { return float64(i)*hop + float64(n)/2/float64(a.Rate) }
	first, last := -1, -1
	speechFrames := 0
	for i, f := range fr {
		if f.speech {
			if first < 0 {
				first = i
			}
			last = i
			speechFrames++
		}
	}
	r.Speech = round(float64(speechFrames)*hop, 2)
	var clip int
	for _, s := range a.Samples {
		if math.Abs(s) > 0.999 {
			clip++
		}
	}
	r.Metrics.ClipFrac = round(float64(clip)/float64(len(a.Samples)), 4)
	switch {
	case peak < -50:
		r.Verdict, r.Reason = Inconclusive, ReasonTooQuiet
	case first < 0 || r.Speech < 1.0:
		r.Verdict, r.Reason = Inconclusive, ReasonNoSpeech
	}
	if r.Reason != "" {
		r.Checks = naChecks()
		r.Viz = buildViz(a, fr, n, nil, ft)
		return r
	}

	// Internal pauses: silence between the first and last word.
	var pauses []pauseRun
	for i := first; i <= last; {
		if fr[i].speech {
			i++
			continue
		}
		j := i
		for j <= last && !fr[j].speech {
			j++
		}
		if j-i >= 12 { // >= 120 ms
			pauses = append(pauses, pauseRun{i, j})
		}
		i = j
	}

	checks := map[string]*Check{}
	for _, id := range checkOrder {
		checks[id] = &Check{ID: id, Label: labels[id], Weight: weights[id], Why: whys[id]}
	}

	// 1. Background noise and digital silence.
	{
		c := checks["background"]
		var pdb []float64
		var zsum float64
		var pf int
		for _, p := range pauses {
			for i := p.a; i < p.b; i++ {
				pdb = append(pdb, fr[i].db)
				zsum += fr[i].zeroFrac
				pf++
			}
		}
		_, canZero := a.zeroEps()
		if pf >= 30 && canZero {
			fl := math.Max(median(pdb), -120)
			zf := zsum / float64(pf)
			r.Metrics.FloorDB, r.Metrics.ZeroFrac = round(fl, 1), round(zf, 3)
			c.Applicable = true
			c.Suspicion = math.Max(clamp01((zf-0.02)/0.25), clamp01((-72-fl)/18))
			c.Detail = fmt.Sprintf("Background between words sits at %.0f dBFS; %.0f%% of pause time is perfect digital silence.", fl, zf*100)
		} else {
			r.Metrics.FloorDB = round(math.Max(floor, -120), 1)
			c.Detail = "Not enough silence between words, or the format (8-bit / phone codec) cannot show digital silence."
		}
	}

	// 2. Bandwidth seam (long-term average spectrum over speech).
	ltas, ltasHz, ref := longTermSpectrum(fr, n, a.Rate)
	{
		c := checks["seam"]
		nyq := float64(a.Rate) / 2
		edge, drop := findEdge(ltas, ltasHz, ref, nyq)
		r.Metrics.EdgeHz, r.Metrics.EdgeDropDB = round(edge, 0), round(drop, 1)
		r.Telephony = a.Rate <= 8000 || (edge > 2800 && edge <= 4200)
		switch {
		case a.Transcoded:
			c.Detail = "The audio was re-encoded before it reached Kinguard, so its bandwidth says nothing about how it was made."
		case a.Rate < 22050:
			c.Detail = fmt.Sprintf("Recorded at %d Hz; a seam would be hidden at this rate.", a.Rate)
		default:
			c.Applicable = true
			benign := edge >= 15000 || edge >= 0.85*nyq || (edge >= 2800 && edge <= 4200) || (edge >= 6800 && edge <= 7300)
			if !benign {
				c.Suspicion = clamp01((drop - 12) / 20)
			}
			c.Detail = fmt.Sprintf("Energy stops at %.1f kHz (falls %.0f dB within about 1 kHz) though the file can hold up to %.1f kHz.", edge/1000, drop, nyq/1000)
			if benign {
				c.Detail += " That edge matches a phone line, a common codec or the file's own limit."
			}
		}
	}

	// 3-5. Pitch-based checks over voiced runs.
	var f0s, jit, shim, aps []float64
	voiced := 0
	for i := 1; i+1 < len(fr); i++ {
		if fr[i].f0 == 0 {
			continue
		}
		voiced++
		f0s = append(f0s, fr[i].f0)
		aps = append(aps, fr[i].aperiod)
		if fr[i-1].f0 > 0 && fr[i+1].f0 > 0 {
			// A pitch halving/doubling error is not tremor.
			if math.Abs(math.Log2(fr[i-1].f0/fr[i].f0)) < 0.3 && math.Abs(math.Log2(fr[i+1].f0/fr[i].f0)) < 0.3 {
				jit = append(jit, math.Abs(fr[i].f0-(fr[i-1].f0+fr[i+1].f0)/2)/fr[i].f0)
				if fr[i].rms > 0 {
					shim = append(shim, math.Abs(fr[i].rms-(fr[i-1].rms+fr[i+1].rms)/2)/fr[i].rms)
				}
			}
		}
	}
	r.Metrics.VoicedSec = round(float64(voiced)*hop, 2)
	if voiced >= 60 && len(jit) >= 40 {
		m := median(f0s)
		r.Metrics.F0Mean = round(m, 1)
		var st []float64
		for _, f := range f0s {
			st = append(st, 12*math.Log2(f/m))
		}
		_, sd := meanStd(st)
		j := median(jit)
		sh := median(shim)
		ap := median(aps)
		r.Metrics.F0RangeST, r.Metrics.Jitter, r.Metrics.Shimmer, r.Metrics.Aperiodicity = round(sd, 2), round(j, 4), round(sh, 4), round(ap, 3)

		c := checks["jitter"]
		c.Applicable = true
		c.Suspicion = clamp01((0.0015 - j) / 0.001)
		c.Detail = fmt.Sprintf("Pitch wobbles %.2f%% from moment to moment (lab clones: under 0.1%%; live voices measure higher).", j*100)

		c = checks["intonation"]
		c.Applicable = true
		c.Suspicion = clamp01((1.3 - sd) / 0.8)
		c.Detail = fmt.Sprintf("Pitch moves over ±%.1f semitones around %.0f Hz.", sd, m)

		c = checks["shimmer"]
		c.Applicable = true
		c.Suspicion = clamp01((0.012 - sh) / 0.009)
		c.Detail = fmt.Sprintf("Loudness flutters %.1f%% from moment to moment.", sh*100)

		c = checks["periodicity"]
		c.Applicable = !r.Telephony || ap > 0 // phone noise only raises aperiodicity, so a low value still counts
		c.Suspicion = clamp01((0.035 - ap) / 0.025)
		c.Detail = fmt.Sprintf("Vowels are %.1f%% noise (aperiodicity %.3f).", ap*100, ap)
	} else {
		for _, id := range []string{"jitter", "intonation", "shimmer", "periodicity"} {
			checks[id].Detail = fmt.Sprintf("Only %.1f s of voiced speech; at least 0.6 s is needed.", float64(voiced)*hop)
		}
	}

	// 6. Breathing in phrase pauses.
	var vizPauses []Pause
	long, breaths := 0, 0
	speechThr := floor + 0.35*(peak-floor)
	for _, p := range pauses {
		vp := Pause{Start: round(ft(p.a), 2), End: round(ft(p.b), 2)}
		var z float64
		for i := p.a; i < p.b; i++ {
			z += fr[i].zeroFrac
		}
		vp.Zero = z/float64(p.b-p.a) > 0.5
		if p.b-p.a >= 25 {
			long++
			runLen := 0
			for i := p.a; i < p.b; i++ {
				f := fr[i]
				if f.db > floor+6 && f.db < speechThr && f.flat > 0.12 && f.f0 == 0 {
					runLen++
					if runLen >= 8 {
						vp.Breath = true
					}
				} else {
					runLen = 0
				}
			}
			if vp.Breath {
				breaths++
			}
		}
		vizPauses = append(vizPauses, vp)
	}
	r.Metrics.Breaths, r.Metrics.LongPauses, r.Metrics.Pauses = breaths, long, len(pauses)
	{
		c := checks["breath"]
		if r.Speech >= 5 && long >= 3 {
			c.Applicable = true
			ratio := float64(breaths) / float64(long)
			c.Suspicion = 0.85 * clamp01((0.2-ratio)/0.2)
			c.Detail = fmt.Sprintf("Heard a breath in %d of %d phrase pauses.", breaths, long)
		} else {
			c.Detail = fmt.Sprintf("Needs at least 5 s of speech and 3 phrase pauses (found %.1f s, %d).", r.Speech, long)
		}
	}

	// 7. Pause rhythm.
	{
		c := checks["rhythm"]
		if len(pauses) >= 4 {
			var ds []float64
			for _, p := range pauses {
				ds = append(ds, float64(p.b-p.a)*hop)
			}
			m, sd := meanStd(ds)
			cv := sd / m
			r.Metrics.PauseCV = round(cv, 3)
			c.Applicable = true
			c.Suspicion = clamp01((0.3 - cv) / 0.2)
			c.Detail = fmt.Sprintf("%d pauses averaging %.2f s, varying by %.0f%%.", len(pauses), m, cv*100)
		} else {
			c.Detail = fmt.Sprintf("Needs at least 4 pauses (found %d).", len(pauses))
		}
	}

	// Combine.
	keep, total, applied := 1.0, 0.0, 0.0
	for _, id := range checkOrder {
		c := checks[id]
		total += c.Weight
		c.Suspicion = round(c.Suspicion, 3)
		if !c.Applicable {
			c.Suspicion = 0
			continue
		}
		applied += c.Weight
		keep *= 1 - c.Weight*c.Suspicion
		if c.Suspicion >= 0.5 {
			c.Flag = true
			r.Flagged = append(r.Flagged, id)
		}
		r.Checks = append(r.Checks, *c)
	}
	for _, id := range checkOrder {
		if !checks[id].Applicable {
			r.Checks = append(r.Checks, *checks[id])
		}
	}
	r.Score = round(1-keep, 3)
	r.Coverage = round(applied/total, 2)
	switch {
	case r.Coverage < 0.3:
		r.Verdict, r.Reason = Inconclusive, ReasonCoverage
	case r.Score >= 0.6 && len(r.Flagged) >= 2:
		r.Verdict = LikelySynthetic
	case r.Score >= 0.35:
		r.Verdict = PossiblySynthetic
	default:
		r.Verdict = NoSigns
	}
	r.Viz = buildViz(a, fr, n, &vizData{ltas: ltas, ltasHz: ltasHz, pauses: vizPauses}, ft)
	return r
}

type pauseRun struct{ a, b int }

func naChecks() []Check {
	var out []Check
	for _, id := range checkOrder {
		out = append(out, Check{ID: id, Label: labels[id], Weight: weights[id], Why: whys[id], Detail: "Not enough usable audio."})
	}
	return out
}

func round(v float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(v*p) / p
}

// longTermSpectrum averages speech-frame power on a mel-like grid of 96
// points and expresses it relative to the core speech band.
func longTermSpectrum(fr []frame, n, rate int) (ltas, hz []float64, ref float64) {
	bins := n/2 + 1
	avg := make([]float64, bins)
	cnt := 0
	for _, f := range fr {
		if !f.speech {
			continue
		}
		for k, p := range f.power {
			avg[k] += p
		}
		cnt++
	}
	if cnt == 0 {
		return nil, nil, 0
	}
	binHz := float64(rate) / float64(n)
	db := make([]float64, bins)
	for k := range avg {
		db[k] = 10 * math.Log10(avg[k]/float64(cnt)+1e-20)
	}
	var rs float64
	var rc int
	for k := range db {
		if f := float64(k) * binHz; f >= 300 && f <= 3000 {
			rs += db[k]
			rc++
		}
	}
	ref = rs / math.Max(1, float64(rc))
	const pts = 96
	nyq := float64(rate) / 2
	lo, hi := mel(60), mel(nyq)
	for i := 0; i < pts; i++ {
		f := imel(lo + (hi-lo)*float64(i)/float64(pts-1))
		// average bins within ±100 Hz
		var s float64
		var c int
		for k := int((f - 100) / binHz); k <= int((f+100)/binHz); k++ {
			if k >= 0 && k < bins {
				s += db[k]
				c++
			}
		}
		if c == 0 {
			k := int(math.Min(float64(bins-1), f/binHz))
			s, c = db[k], 1
		}
		hz = append(hz, round(f, 0))
		ltas = append(ltas, round(s/float64(c)-ref, 1))
	}
	return ltas, hz, ref
}

// findEdge returns the highest frequency still within 65 dB of the speech
// band, and how sharply energy falls just above it.
func findEdge(ltas, hz []float64, _ float64, nyq float64) (edge, drop float64) {
	if len(ltas) == 0 {
		return 0, 0
	}
	at := func(f float64) float64 {
		best, bd := 0, math.Inf(1)
		for i, h := range hz {
			if d := math.Abs(h - f); d < bd {
				best, bd = i, d
			}
		}
		return ltas[best]
	}
	idx := -1
	for i := len(ltas) - 1; i >= 0; i-- {
		if ltas[i] > -65 {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, 0
	}
	edge = hz[idx]
	if edge >= nyq*0.97 {
		return edge, 0
	}
	below := at(edge - 300)
	above := at(math.Min(nyq, edge+700))
	return edge, below - above
}

func mel(f float64) float64  { return 2595 * math.Log10(1+f/700) }
func imel(m float64) float64 { return 700 * (math.Pow(10, m/2595) - 1) }

type vizData struct {
	ltas, ltasHz []float64
	pauses       []Pause
}

const vizRows = 64

func buildViz(a *Audio, fr []frame, n int, d *vizData, ft func(int) float64) *Viz {
	cols := len(fr)
	if cols > 240 {
		cols = 240
	}
	if cols == 0 {
		return nil
	}
	nyq := float64(a.Rate) / 2
	lo, hi := mel(60), mel(nyq)
	edges := make([]float64, vizRows+1)
	for i := range edges {
		edges[i] = imel(lo + (hi-lo)*float64(i)/vizRows)
	}
	binHz := float64(a.Rate) / float64(n)
	v := &Viz{Cols: cols, Rows: vizRows, Spec: make([]byte, vizRows*cols), Pitch: make([]float64, cols), Level: make([]float64, cols)}
	for _, e := range edges {
		v.BandHz = append(v.BandHz, round(e, 0))
	}
	cell := make([]float64, vizRows*cols)
	maxDB := -300.0
	per := float64(len(fr)) / float64(cols)
	for c := 0; c < cols; c++ {
		a0, a1 := int(float64(c)*per), int(float64(c+1)*per)
		if a1 <= a0 {
			a1 = a0 + 1
		}
		var pitch []float64
		lvl := -120.0
		for i := a0; i < a1 && i < len(fr); i++ {
			if fr[i].f0 > 0 {
				pitch = append(pitch, fr[i].f0)
			}
			lvl = math.Max(lvl, fr[i].db)
		}
		if len(pitch) > 0 {
			v.Pitch[c] = round(median(pitch), 1)
		}
		v.Level[c] = round(lvl, 1)
		for r := 0; r < vizRows; r++ {
			k0, k1 := int(edges[r]/binHz), int(edges[r+1]/binHz)
			if k1 <= k0 {
				k1 = k0 + 1
			}
			var s float64
			var cnt int
			for i := a0; i < a1 && i < len(fr); i++ {
				for k := k0; k < k1 && k < len(fr[i].power); k++ {
					s += fr[i].power[k]
					cnt++
				}
			}
			val := 10 * math.Log10(s/math.Max(1, float64(cnt))+1e-20)
			cell[r*cols+c] = val
			maxDB = math.Max(maxDB, val)
		}
	}
	for i, val := range cell {
		v.Spec[i] = byte(255 * clamp01((val-(maxDB-80))/80))
	}
	// Speech intervals.
	start := -1
	for i := 0; i <= len(fr); i++ {
		on := i < len(fr) && fr[i].speech
		if on && start < 0 {
			start = i
		}
		if !on && start >= 0 {
			v.Speech = append(v.Speech, [2]float64{round(ft(start), 2), round(ft(i), 2)})
			start = -1
		}
	}
	if d != nil {
		v.LTAS, v.LTASHz, v.PauseSeg = d.ltas, d.ltasHz, d.pauses
	}
	return v
}
