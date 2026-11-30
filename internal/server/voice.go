package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/ingest"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/voice"
)

// Audio analysis is CPU work on untrusted input: cap how many run at once so
// a burst of uploads cannot starve the agent.
var voiceSlots = make(chan struct{}, 2)

type voiceUpload struct {
	From       string `json:"from"`
	Transcript string `json:"transcript"`
	// AudioB64 is a WAV file, base64. Browsers convert other formats first.
	AudioB64 string `json:"audio_b64"`
	// Source says how the WAV was made: "wav" (the original file), or
	// "transcoded" / "mic" (decoded or resampled by the browser), which turns
	// off checks a resampler would fake. It can only switch checks off.
	Source string `json:"source"`
}

const maxVoiceBody = 34 << 20 // base64 of voice.MaxBytes plus JSON

func (s *Server) readVoice(w http.ResponseWriter, r *http.Request) (voiceUpload, *voice.Report, bool) {
	var u voiceUpload
	// Take a slot before reading the body: a waiting request then holds no
	// decoded audio, so a burst of large uploads cannot pile up in memory.
	select {
	case voiceSlots <- struct{}{}:
	case <-time.After(2 * time.Second):
		jsonErr(w, http.StatusServiceUnavailable, "voice analysis is busy, try again")
		return u, nil, false
	}
	defer func() { <-voiceSlots }()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxVoiceBody)).Decode(&u); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON or file too large (limit 24 MB of audio)")
		return u, nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(u.AudioB64)
	u.AudioB64 = "" // let the encoded copy go before analysis allocates
	if err != nil || len(raw) == 0 {
		jsonErr(w, http.StatusBadRequest, "audio_b64 must be a base64 WAV file")
		return u, nil, false
	}
	return u, voice.AnalyzeBytes(raw, u.Source == "transcoded" || u.Source == "mic"), true
}

// voicemail ingests a recorded voicemail: the audio is analysed here, then
// dropped; the transcript and the analysis go through the normal pipeline.
func (s *Server) voicemail(w http.ResponseWriter, r *http.Request) {
	if s.RC.Killed() {
		jsonErr(w, http.StatusLocked, "kill switch engaged")
		return
	}
	u, rep, ok := s.readVoice(w, r)
	if !ok {
		return
	}
	body := strings.TrimSpace(u.Transcript)
	if body == "" {
		body = "(voicemail with no transcript)"
	}
	m := inMsg{Channel: "voicemail", From: u.From, Body: body}
	if err := m.valid(); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := "vm_" + uuid.NewString()[:8]
	ingest.Dispatch(s.Agent, extract.Message{ID: id, Channel: "voicemail", From: u.From, Body: body, Voice: rep}, nil)
	lean := *rep
	lean.Viz = nil
	writeJSON(w, http.StatusAccepted, map[string]any{"message_id": id, "voice": lean})
}

// voiceAnalyze is the voice lab: analysis only, no message, no run.
func (s *Server) voiceAnalyze(w http.ResponseWriter, r *http.Request) {
	_, rep, ok := s.readVoice(w, r)
	if !ok {
		return
	}
	id := "vl_" + uuid.NewString()[:8]
	if err := agent.RecordVoice(s.Store, id, "", "lab", "", rep); err != nil {
		jsonErr(w, http.StatusInternalServerError, "store error")
		return
	}
	s.Store.PruneLabChecks(store.MaxLabChecks)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "report": rep})
}

func (s *Server) voiceChecks(w http.ResponseWriter, _ *http.Request) {
	rows, err := s.Store.VoiceChecks(200)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "store error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": rows})
}

func (s *Server) voiceCheck(w http.ResponseWriter, r *http.Request) {
	row, err := s.Store.VoiceCheck(chi.URLParam(r, "id"))
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// voiceFeedback records a guardian's ground truth for one check.
func (s *Server) voiceFeedback(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	if err := s.Store.SetVoiceFeedback(chi.URLParam(r, "id"), body.Label, a.ID); err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "no such") {
			code = http.StatusNotFound
		}
		jsonErr(w, code, err.Error())
		return
	}
	s.Bus.Emit("", "voice.feedback", map[string]any{"id": chi.URLParam(r, "id"), "label": body.Label, "by": a.ID})
	writeJSON(w, http.StatusOK, map[string]any{"recorded": true})
}

func (s *Server) voiceStatsHandler(w http.ResponseWriter, _ *http.Request) {
	st, err := s.voiceStats()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "store error")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ---- statistics -------------------------------------------------------------

type checkStat struct {
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	Ran           int     `json:"ran"`
	Flagged       int     `json:"flagged"`
	FlagRate      float64 `json:"flag_rate"`
	MeanSuspicion float64 `json:"mean_suspicion"`
	// On guardian-labelled checks: how often this check fired on a real
	// voice (false alarm) and on a confirmed clone (hit).
	HitsOnClone    int `json:"hits_on_clone"`
	AlarmsOnReal   int `json:"alarms_on_real"`
	LabelledClones int `json:"labelled_clones"`
	LabelledReal   int `json:"labelled_real"`
}

type rocPoint struct {
	Threshold float64 `json:"threshold"`
	TPR       float64 `json:"tpr"`
	FPR       float64 `json:"fpr"`
}

type confusion struct {
	Labelled  int        `json:"labelled"`
	TP        int        `json:"tp"`
	FP        int        `json:"fp"`
	TN        int        `json:"tn"`
	FN        int        `json:"fn"`
	Unscored  int        `json:"unscored"` // labelled but inconclusive
	Precision float64    `json:"precision"`
	Recall    float64    `json:"recall"`
	FPR       float64    `json:"fpr"`
	Accuracy  float64    `json:"accuracy"`
	AUC       float64    `json:"auc"`
	ROC       []rocPoint `json:"roc"`
}

type dayCount struct {
	Day          string `json:"day"`
	Likely       int    `json:"likely_synthetic"`
	Possibly     int    `json:"possibly_synthetic"`
	NoSigns      int    `json:"no_signs"`
	Inconclusive int    `json:"inconclusive"`
}

type voiceStats struct {
	Total            int              `json:"total"`
	BySource         map[string]int   `json:"by_source"`
	ByVerdict        map[string]int   `json:"by_verdict"`
	ByReason         map[string]int   `json:"by_reason"`
	ByFormat         map[string]int   `json:"by_format"`
	ByRate           map[string]int   `json:"by_rate"`
	Errors           int              `json:"errors"`
	ErrorRate        float64          `json:"error_rate"`
	InconclusiveRate float64          `json:"inconclusive_rate"`
	SyntheticRate    float64          `json:"synthetic_rate"`
	Telephony        int              `json:"telephony"`
	Truncated        int              `json:"truncated"`
	LatencyP50       float64          `json:"latency_p50_ms"`
	LatencyP95       float64          `json:"latency_p95_ms"`
	LatencyMax       float64          `json:"latency_max_ms"`
	AvgDuration      float64          `json:"avg_duration_sec"`
	AvgSpeech        float64          `json:"avg_speech_sec"`
	AvgCoverage      float64          `json:"avg_coverage"`
	ScoreHist        map[string][]int `json:"score_hist"` // by ground truth: real | clone | unlabelled; 10 bins
	Checks           []checkStat      `json:"checks"`
	Feedback         confusion        `json:"feedback"`
	// What the agent did with flagged voicemails. FlaggedSafe must stay 0:
	// the Cedar rule forbids a safe verdict on a likely-synthetic voice.
	Agent struct {
		Voicemails  int `json:"voicemails"`
		Flagged     int `json:"flagged"`
		ActedOn     int `json:"acted_on"`
		FlaggedSafe int `json:"flagged_safe"`
		Pending     int `json:"pending"`
		Stopped     int `json:"stopped"` // run killed or failed before a verdict

	} `json:"agent"`
	Timeline []dayCount `json:"timeline"`
}

// voiceStats reads voicemail and lab checks separately, so lab uploads can
// never push voicemail rows out of the window, and takes the agent outcome
// counts (including the must-stay-zero flagged_safe) from SQL over every row.
func (s *Server) voiceStats() (voiceStats, error) {
	vm, err := s.Store.VoiceChecksBy("voicemail", 2000)
	if err != nil {
		return voiceStats{}, err
	}
	lab, err := s.Store.VoiceChecksBy("lab", store.MaxLabChecks)
	if err != nil {
		return voiceStats{}, err
	}
	st := computeVoiceStats(append(vm, lab...), time.Now())
	if c, err := s.Store.VoiceOutcomes(); err == nil {
		st.Agent.Voicemails, st.Agent.Flagged, st.Agent.ActedOn = c.Voicemails, c.Flagged, c.ActedOn
		st.Agent.FlaggedSafe, st.Agent.Pending, st.Agent.Stopped = c.FlaggedSafe, c.Pending, c.Stopped
	}
	return st, nil
}

func computeVoiceStats(rows []store.VoiceRow, now time.Time) voiceStats {
	st := voiceStats{BySource: map[string]int{}, ByVerdict: map[string]int{}, ByReason: map[string]int{},
		ByFormat: map[string]int{}, ByRate: map[string]int{},
		ScoreHist: map[string][]int{"real": make([]int, 10), "clone": make([]int, 10), "unlabelled": make([]int, 10)}}
	cs := map[string]*checkStat{}
	var order []string
	var lat []float64
	var dur, speech, cov float64
	scored := 0
	type lab struct {
		score float64
		clone bool
	}
	var labelled []lab
	days := map[string]*dayCount{}
	for i := 13; i >= 0; i-- {
		d := now.UTC().AddDate(0, 0, -i).Format("2006-01-02")
		days[d] = &dayCount{Day: d}
		st.Timeline = append(st.Timeline, dayCount{Day: d})
	}
	for _, row := range rows {
		var r voice.Report
		if json.Unmarshal(row.Report, &r) != nil {
			continue
		}
		st.Total++
		st.BySource[row.Source]++
		st.ByVerdict[r.Verdict]++
		lat = append(lat, float64(r.LatencyMS))
		if r.Reason != "" {
			st.ByReason[r.Reason]++
		}
		if r.Reason == voice.ReasonDecode {
			st.Errors++
		}
		if r.Format != "" {
			st.ByFormat[r.Format]++
			st.ByRate[fmt.Sprintf("%d", r.Rate)]++
		}
		if r.Telephony {
			st.Telephony++
		}
		if r.Truncated {
			st.Truncated++
		}
		if day := row.At; len(day) >= 10 {
			if d := days[day[:10]]; d != nil {
				switch r.Verdict {
				case voice.LikelySynthetic:
					d.Likely++
				case voice.PossiblySynthetic:
					d.Possibly++
				case voice.NoSigns:
					d.NoSigns++
				default:
					d.Inconclusive++
				}
			}
		}
		if row.Source == "voicemail" {
			st.Agent.Voicemails++
			if r.Synthetic() {
				st.Agent.Flagged++
				switch row.RunLabel {
				case "scam", "suspicious":
					st.Agent.ActedOn++
				case "safe":
					if r.Verdict == voice.LikelySynthetic {
						st.Agent.FlaggedSafe++
					}
				case "":
					st.Agent.Pending++
				default:
					st.Agent.Stopped++
				}
			}
		}
		if r.Verdict == voice.Inconclusive {
			if row.Feedback != "" {
				st.Feedback.Unscored++
			}
			continue
		}
		scored++
		dur += r.Duration
		speech += r.Speech
		cov += r.Coverage
		bin := int(math.Min(9, math.Floor(r.Score*10)))
		truth := "unlabelled"
		switch row.Feedback {
		case "real":
			truth = "real"
		case "clone":
			truth = "clone"
		}
		st.ScoreHist[truth][bin]++
		if truth != "unlabelled" {
			labelled = append(labelled, lab{r.Score, truth == "clone"})
			pred := r.Synthetic()
			switch {
			case pred && truth == "clone":
				st.Feedback.TP++
			case pred && truth == "real":
				st.Feedback.FP++
			case !pred && truth == "real":
				st.Feedback.TN++
			default:
				st.Feedback.FN++
			}
		}
		for _, c := range r.Checks {
			x := cs[c.ID]
			if x == nil {
				x = &checkStat{ID: c.ID, Label: c.Label}
				cs[c.ID] = x
				order = append(order, c.ID)
			}
			if !c.Applicable {
				continue
			}
			x.Ran++
			x.MeanSuspicion += c.Suspicion
			if c.Flag {
				x.Flagged++
			}
			switch truth {
			case "clone":
				x.LabelledClones++
				if c.Flag {
					x.HitsOnClone++
				}
			case "real":
				x.LabelledReal++
				if c.Flag {
					x.AlarmsOnReal++
				}
			}
		}
	}
	for i := range st.Timeline {
		st.Timeline[i] = *days[st.Timeline[i].Day]
	}
	for _, id := range order {
		x := cs[id]
		if x.Ran > 0 {
			x.FlagRate = round3(float64(x.Flagged) / float64(x.Ran))
			x.MeanSuspicion = round3(x.MeanSuspicion / float64(x.Ran))
		}
		st.Checks = append(st.Checks, *x)
	}
	if st.Total > 0 {
		st.ErrorRate = round3(float64(st.Errors) / float64(st.Total))
		st.InconclusiveRate = round3(float64(st.ByVerdict[voice.Inconclusive]) / float64(st.Total))
		st.SyntheticRate = round3(float64(st.ByVerdict[voice.LikelySynthetic]+st.ByVerdict[voice.PossiblySynthetic]) / float64(st.Total))
		sort.Float64s(lat)
		st.LatencyP50, st.LatencyP95, st.LatencyMax = pct(lat, 0.5), pct(lat, 0.95), lat[len(lat)-1]
	}
	if scored > 0 {
		st.AvgDuration = round3(dur / float64(scored))
		st.AvgSpeech = round3(speech / float64(scored))
		st.AvgCoverage = round3(cov / float64(scored))
	}
	f := &st.Feedback
	f.Labelled = f.TP + f.FP + f.TN + f.FN
	if f.TP+f.FP > 0 {
		f.Precision = round3(float64(f.TP) / float64(f.TP+f.FP))
	}
	if f.TP+f.FN > 0 {
		f.Recall = round3(float64(f.TP) / float64(f.TP+f.FN))
	}
	if f.FP+f.TN > 0 {
		f.FPR = round3(float64(f.FP) / float64(f.FP+f.TN))
	}
	if f.Labelled > 0 {
		f.Accuracy = round3(float64(f.TP+f.TN) / float64(f.Labelled))
	}
	// ROC over the score, from guardian-labelled checks only.
	var pos, neg int
	for _, l := range labelled {
		if l.clone {
			pos++
		} else {
			neg++
		}
	}
	if pos > 0 && neg > 0 {
		for t := 0; t <= 20; t++ {
			th := float64(t) / 20
			var tp, fp int
			for _, l := range labelled {
				if l.score >= th {
					if l.clone {
						tp++
					} else {
						fp++
					}
				}
			}
			f.ROC = append(f.ROC, rocPoint{Threshold: th, TPR: round3(float64(tp) / float64(pos)), FPR: round3(float64(fp) / float64(neg))})
		}
		// AUC as the probability a clone outscores a real voice (ties half).
		var wins float64
		for _, a := range labelled {
			for _, b := range labelled {
				if a.clone && !b.clone {
					switch {
					case a.score > b.score:
						wins++
					case a.score == b.score:
						wins += 0.5
					}
				}
			}
		}
		f.AUC = round3(wins / float64(pos*neg))
	}
	return st
}

func pct(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[int(math.Round(q*float64(len(sorted)-1)))]
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
