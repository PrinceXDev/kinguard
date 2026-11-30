// Package witness copies the audit log's head off the machine.
//
// The anchor file closes truncation only against someone who cannot also
// re-sign it, and the signing key sits next to both files. A copy of the head
// hash somewhere the machine cannot rewrite (a pushed git commit, a signed
// RFC 3161 timestamp) closes that last gap: a rewritten log would have to
// contradict a record held by someone else.
package witness

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
)

// Publisher sends one anchor somewhere off the machine.
type Publisher interface {
	Name() string
	Publish(ctx context.Context, a audit.Anchor) error
}

// Status is the outcome of the most recent publish, per publisher.
type Status struct {
	Seq  int64     `json:"seq"`
	Hash string    `json:"hash"`
	At   time.Time `json:"at"`
	Err  string    `json:"error,omitempty"`
}

// Witness publishes every Nth anchor, and always the final one written at
// shutdown, on a background worker so the audit log never waits on a network.
type Witness struct {
	pubs    []Publisher
	every   int
	timeout time.Duration

	mu     sync.Mutex
	seen   int
	status map[string]Status

	queue chan audit.Anchor
	done  chan struct{}
	once  sync.Once
}

func New(every int, pubs ...Publisher) *Witness {
	if every < 1 {
		every = 1
	}
	w := &Witness{pubs: pubs, every: every, timeout: 30 * time.Second, status: map[string]Status{},
		queue: make(chan audit.Anchor, 8), done: make(chan struct{})}
	go w.run()
	return w
}

// Offer is the audit log's anchor hook. It never blocks: when the queue is
// full the anchor is dropped, which is safe because every later anchor
// covers everything an earlier one did.
func (w *Witness) Offer(a audit.Anchor, final bool) {
	w.mu.Lock()
	w.seen++
	due := final || w.seen%w.every == 0
	w.mu.Unlock()
	if !due {
		return
	}
	select {
	case w.queue <- a:
	default:
		slog.Warn("audit witness queue full; a later anchor will cover this one", "seq", a.Seq)
	}
}

func (w *Witness) run() {
	defer close(w.done)
	for a := range w.queue {
		for _, p := range w.pubs {
			ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
			err := p.Publish(ctx, a)
			cancel()
			st := Status{Seq: a.Seq, Hash: a.Hash, At: time.Now().UTC()}
			if err != nil {
				st.Err = err.Error()
				slog.Warn("audit head not witnessed", "to", p.Name(), "seq", a.Seq, "err", err)
			} else {
				slog.Info("audit head witnessed", "to", p.Name(), "seq", a.Seq)
			}
			w.mu.Lock()
			w.status[p.Name()] = st
			w.mu.Unlock()
		}
	}
}

// Status reports the last publish per publisher.
func (w *Witness) Status() map[string]Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[string]Status, len(w.status))
	for k, v := range w.status {
		out[k] = v
	}
	return out
}

// Close waits up to wait for queued anchors (including the final one) to be
// published. Call it after the audit log is closed.
func (w *Witness) Close(wait time.Duration) {
	w.once.Do(func() { close(w.queue) })
	select {
	case <-w.done:
	case <-time.After(wait):
		slog.Warn("audit witness did not finish before shutdown")
	}
}
