// Package events is the single path every observable action takes: it is
// written to the audit log first, then fanned out to live subscribers (SSE).
package events

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
)

type Event struct {
	Seq   int64           `json:"seq"`
	TS    time.Time       `json:"ts"`
	RunID string          `json:"run_id,omitempty"`
	Type  string          `json:"type"`
	Data  json.RawMessage `json:"data"`
}

type Bus struct {
	log  *audit.Log
	mu   sync.RWMutex
	subs map[chan Event]struct{}
	now  func() time.Time

	lastMu sync.Mutex
	last   map[string]time.Time
}

func NewBus(l *audit.Log) *Bus {
	return &Bus{log: l, subs: map[chan Event]struct{}{}, now: time.Now, last: map[string]time.Time{}}
}

func (b *Bus) noteEmit(typ string, at time.Time) {
	b.lastMu.Lock()
	b.last[typ] = at
	b.lastMu.Unlock()
}

// LastEmit is when an event of this type was last written to the audit log by
// this process. /metrics uses it to report heartbeat age.
func (b *Bus) LastEmit(typ string) (time.Time, bool) {
	b.lastMu.Lock()
	defer b.lastMu.Unlock()
	t, ok := b.last[typ]
	return t, ok
}

// Emit audits then broadcasts. If the audit write fails the event is not
// broadcast, so the dashboard never shows something the log does not have.
func (b *Bus) Emit(runID, typ string, data any) Event {
	e, err := b.log.Append(runID, typ, data, b.now())
	if err != nil {
		slog.Error("audit write failed", "type", typ, "err", err)
		return Event{}
	}
	b.noteEmit(typ, e.TS)
	ev := Event{Seq: e.Seq, TS: e.TS, RunID: runID, Type: typ, Data: e.Data}
	b.mu.RLock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default: // slow subscriber: drop rather than block the agent
		}
	}
	b.mu.RUnlock()
	return ev
}

// EmitSplit sends `live` to dashboards but writes `audited` to the log. Used
// for message text: the audit keeps a redacted form, not the parent's mail.
func (b *Bus) EmitSplit(runID, typ string, live, audited any) Event {
	e, err := b.log.Append(runID, typ, audited, b.now())
	if err != nil {
		slog.Error("audit write failed", "type", typ, "err", err)
		return Event{}
	}
	b.noteEmit(typ, e.TS)
	raw, _ := json.Marshal(live)
	ev := Event{Seq: e.Seq, TS: e.TS, RunID: runID, Type: typ, Data: raw}
	b.mu.RLock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	b.mu.RUnlock()
	return ev
}

func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

func (b *Bus) AuditPath() string { return b.log.Path() }

// Head is the current end of the audit chain.
func (b *Bus) Head() audit.Anchor { return b.log.Head() }
