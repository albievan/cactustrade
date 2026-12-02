// Package logring keeps the server's newest log lines in memory for the Logs page (R82). Tee
// wraps the process's slog handler: every record still goes to it (stdout), and a copy, as
// text attributes with secret-looking values hidden (domain.RedactLogAttr), goes into a ring
// of fixed size. Nothing is written to disk; a restart starts an empty ring.
package logring

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Ring is a fixed-size, concurrency-safe store of the newest log lines.
type Ring struct {
	mu    sync.Mutex
	buf   []domain.LogEntry
	next  int // where the next line goes
	full  bool
	seq   int64
	clock func() time.Time
}

var _ ports.LogSource = (*Ring)(nil)

// New returns a ring keeping the newest capacity lines (at least 1).
func New(capacity int) *Ring {
	return &Ring{buf: make([]domain.LogEntry, max(1, capacity)), clock: time.Now}
}

func (r *Ring) add(e domain.LogEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	e.Seq = r.seq
	r.buf[r.next] = e
	r.next = (r.next + 1) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
}

// Logs returns the lines passing f, newest first, at most f.Limit (a Limit below 1 means
// domain.DefaultLogPage), and whether older matching lines remain.
func (r *Ring) Logs(f domain.LogFilter) ([]domain.LogEntry, bool) {
	limit := f.Limit
	if limit < 1 {
		limit = domain.DefaultLogPage
	}
	match, err := f.Matcher()
	if err != nil { // the use case validated f: an invalid search matches nothing
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.next
	if r.full {
		n = len(r.buf)
	}
	var out []domain.LogEntry
	for i := range n {
		e := r.buf[(r.next-1-i+len(r.buf))%len(r.buf)]
		if f.Before != 0 && e.Seq >= f.Before {
			continue
		}
		if !match(e) {
			continue
		}
		if len(out) == limit {
			return out, true
		}
		e.Attrs = slices.Clone(e.Attrs)
		out = append(out, e)
	}
	return out, false
}

// Handler passes every record to next and keeps a copy in the ring.
type Handler struct {
	next  slog.Handler
	ring  *Ring
	attrs []domain.LogAttr // from WithAttrs, already flattened and redacted
	group string           // the open group ("a.b"), prefixed to the record's attributes
}

var _ slog.Handler = Handler{}

// Tee wraps next so each record it handles is also kept in ring.
func Tee(next slog.Handler, ring *Ring) Handler { return Handler{next: next, ring: ring} }

// Enabled is next's.
func (h Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle writes r to next, then keeps it in the ring (also when next failed: the line is
// then at least on the page).
func (h Handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.next.Handle(ctx, r)
	attrs := slices.Clone(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		attrs = flatten(attrs, h.group, a)
		return true
	})
	at := r.Time
	if at.IsZero() {
		at = h.ring.clock()
	}
	h.ring.add(domain.LogEntry{At: at.UTC(), Level: r.Level.String(), Msg: domain.RedactLogText(r.Message), Attrs: attrs})
	return err
}

// WithAttrs returns a Handler whose lines carry attrs.
func (h Handler) WithAttrs(as []slog.Attr) slog.Handler {
	out := Handler{next: h.next.WithAttrs(as), ring: h.ring, group: h.group, attrs: slices.Clone(h.attrs)}
	for _, a := range as {
		out.attrs = flatten(out.attrs, h.group, a)
	}
	return out
}

// WithGroup returns a Handler that names its lines' attributes under name.
func (h Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return Handler{next: h.next.WithGroup(name), ring: h.ring, attrs: h.attrs, group: join(h.group, name)}
}

func join(prefix, key string) string {
	if prefix == "" {
		return key
	}
	if key == "" {
		return prefix
	}
	return prefix + "." + key
}

// flatten appends a as text attributes: a group becomes "group.key" entries, an empty
// attribute is dropped (as slog's handlers do).
func flatten(dst []domain.LogAttr, prefix string, a slog.Attr) []domain.LogAttr {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return dst
	}
	if a.Value.Kind() == slog.KindGroup {
		for _, g := range a.Value.Group() {
			dst = flatten(dst, join(prefix, a.Key), g)
		}
		return dst
	}
	return append(dst, domain.RedactLogAttr(domain.LogAttr{Key: join(prefix, a.Key), Value: text(a.Value)}))
}

func text(v slog.Value) string {
	switch v.Kind() {
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return err.Error()
		}
	}
	return v.String()
}
