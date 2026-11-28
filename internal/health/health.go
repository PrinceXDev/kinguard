// Package health is the daemon's self-supervisor.
//
// It watches the model path for repeated failures and flips Kinguard into
// degraded mode: the rule-based reader and planner instead of Claude. An API
// outage then slows the agent down instead of leaving the parent unprotected.
// Nothing here decides what is safe; degraded runs go through the same taint
// tags, the same Cedar gate and the same audit chain.
package health

import (
	"runtime"
	"sync"
	"time"
)

const (
	DefaultDegradeAfter = 3
	DefaultCooloff      = 60 * time.Second
)

// Supervisor is a small circuit breaker with counters. Safe for concurrent use.
type Supervisor struct {
	mu           sync.Mutex
	degradeAfter int
	cooloff      time.Duration
	now          func() time.Time
	started      time.Time
	// Streaks are per component. The reader and the planner both ride the same
	// API, but they are called at different points in a run: a shared counter
	// let one component's success wipe the other's failure streak, so a steady
	// drip of reader outages never opened the breaker. Found by a soak run.
	streak        map[string]int
	degradedUntil time.Time
	announced     bool

	failures      int64
	degradations  int64
	fallbackCalls int64
	lastErr       string
	lastFrom      string
	onChange      []func(mode, why string)

	// runtime.ReadMemStats stops the world. Snapshot is called from the
	// dashboard's /api/state, from every heartbeat and once per soak message,
	// so the reading is cached briefly rather than taken on every call.
	heapMB     float64
	goroutines int
	memAt      time.Time
}

const memCacheTTL = 2 * time.Second

func New(degradeAfter int, cooloff time.Duration) *Supervisor {
	if degradeAfter <= 0 {
		degradeAfter = DefaultDegradeAfter
	}
	if cooloff <= 0 {
		cooloff = DefaultCooloff
	}
	return &Supervisor{degradeAfter: degradeAfter, cooloff: cooloff, now: time.Now, started: time.Now(),
		streak: map[string]int{}}
}

// SetClock replaces the clock. Tests only.
func (s *Supervisor) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = fn
	s.started = fn()
}

// OnChange registers a hook fired when the mode flips. Hooks run outside the
// lock, so a hook may call back into the supervisor.
func (s *Supervisor) OnChange(fn func(mode, why string)) {
	s.mu.Lock()
	s.onChange = append(s.onChange, fn)
	s.mu.Unlock()
}

// Degraded reports whether the model path is currently skipped. Once the
// cooloff has passed it returns false again, so the next run retries the
// primary (half-open); if that fails the window simply re-opens.
func (s *Supervisor) Degraded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Before(s.degradedUntil)
}

// Failure records one failed call on the model path and reports whether that
// tipped the agent into degraded mode.
func (s *Supervisor) Failure(component string, err error) bool {
	s.mu.Lock()
	s.failures++
	s.streak[component]++
	n := s.streak[component]
	s.lastFrom = component
	if err != nil {
		s.lastErr = err.Error()
	}
	opened := false
	var why string
	if n >= s.degradeAfter {
		s.degradedUntil = s.now().Add(s.cooloff)
		if !s.announced {
			s.degradations++
			opened = true
		}
		s.announced = true
		why = component + " failed " + plural(n) + " in a row: " + s.lastErr
	}
	hooks := append([]func(string, string){}, s.onChange...)
	s.mu.Unlock()
	if opened {
		for _, h := range hooks {
			h("degraded", why)
		}
	}
	return s.Degraded()
}

// Success records a healthy call and closes the breaker.
func (s *Supervisor) Success(component string) {
	s.mu.Lock()
	// Only this component's streak is cleared: a healthy planner says nothing
	// about a reader that is still failing.
	delete(s.streak, component)
	recovered := s.announced && !s.now().Before(s.degradedUntil)
	if recovered {
		s.announced = false
		s.degradedUntil = time.Time{}
		s.streak = map[string]int{}
	}
	hooks := append([]func(string, string){}, s.onChange...)
	s.mu.Unlock()
	if recovered {
		for _, h := range hooks {
			h("normal", component+" answered again")
		}
	}
}

// CountFallback marks one component call served by the rule-based fallback.
// A single run can produce two: one for the reader and one for the planner.
func (s *Supervisor) CountFallback() {
	s.mu.Lock()
	s.fallbackCalls++
	s.mu.Unlock()
}

// Snapshot is one heartbeat line: what the daemon knows about itself.
type Snapshot struct {
	Mode          string  `json:"mode"` // normal | degraded
	UptimeSec     int64   `json:"uptime_sec"`
	Failures      int64   `json:"model_failures"`
	Degradations  int64   `json:"degradations"`
	FallbackCalls int64   `json:"fallback_calls"`
	LastError     string  `json:"last_error,omitempty"`
	LastFrom      string  `json:"last_error_from,omitempty"`
	HeapMB        float64 `json:"heap_mb"`
	Goroutines    int     `json:"goroutines"`
}

func (s *Supervisor) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := s.now(); now.Sub(s.memAt) > memCacheTTL {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		s.heapMB = float64(ms.HeapAlloc) / (1024 * 1024)
		s.goroutines = runtime.NumGoroutine()
		s.memAt = now
	}
	mode := "normal"
	if s.now().Before(s.degradedUntil) {
		mode = "degraded"
	}
	return Snapshot{
		Mode:          mode,
		UptimeSec:     int64(s.now().Sub(s.started).Seconds()),
		Failures:      s.failures,
		Degradations:  s.degradations,
		FallbackCalls: s.fallbackCalls,
		LastError:     cap200(s.lastErr),
		LastFrom:      s.lastFrom,
		HeapMB:        s.heapMB,
		Goroutines:    s.goroutines,
	}
}

func cap200(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

func plural(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	default:
		return itoa(n) + " times"
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
