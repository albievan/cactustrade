package logring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/adapters/logctx"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

func logger(capacity int, level slog.Level) (*slog.Logger, *Ring, *bytes.Buffer) {
	var out bytes.Buffer
	r := New(capacity)
	return slog.New(logctx.New(Tee(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: level}), r))), r, &out
}

func attr(e domain.LogEntry, key string) (string, bool) {
	for _, a := range e.Attrs {
		if a.Key == key {
			return a.Value, true
		}
	}
	return "", false
}

func TestTeeKeepsWhatIsPrinted(t *testing.T) {
	log, r, out := logger(10, slog.LevelInfo)
	acct := domain.Account{ID: "acc-1", Mode: domain.ModeDemo}
	ctx := ports.WithAccount(context.Background(), acct)
	log.DebugContext(ctx, "not kept: below the level")
	log.With("component", "agent").WithGroup("req").InfoContext(ctx, "hello",
		"n", 3, "err", errors.New("db down"), slog.Group("llm", "model", "m1", "apiKey", "sk-secretsecret"),
		"at", time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), slog.Attr{})
	log.Error("boom", "password", "hunter2")
	if !strings.Contains(out.String(), `"msg":"hello"`) || strings.Contains(out.String(), "not kept") {
		t.Fatalf("printed: %s", out)
	}
	es, more := r.Logs(domain.LogFilter{})
	if more || len(es) != 2 {
		t.Fatalf("kept %d %v: %+v", len(es), more, es)
	}
	boom, hello := es[0], es[1]
	if boom.Msg != "boom" || boom.Level != "ERROR" || boom.Seq != 2 || hello.Seq != 1 {
		t.Errorf("order/seq: %+v %+v", boom, hello)
	}
	if v, _ := attr(boom, "password"); v != domain.Redacted {
		t.Errorf("password kept as %q", v)
	}
	want := map[string]string{
		"component": "agent", "req.n": "3", "req.err": "db down", "req.llm.model": "m1",
		"req.llm.apiKey": domain.Redacted, "req.at": "2026-12-02T09:00:00Z",
		// logctx adds the account to the record, so inside an open group, as on stdout
		"req.account_id": "acc-1", "req.mode": "demo",
	}
	for k, w := range want {
		if v, ok := attr(hello, k); !ok || v != w {
			t.Errorf("%s = %q %v, want %q (attrs %+v)", k, v, ok, w, hello.Attrs)
		}
	}
	if hello.At.IsZero() || hello.At.Location() != time.UTC {
		t.Errorf("at %v", hello.At)
	}
}

func TestRingWrapsAndPages(t *testing.T) {
	log, r, _ := logger(5, slog.LevelDebug)
	for i := 1; i <= 12; i++ {
		lvl := slog.LevelInfo
		if i%3 == 0 {
			lvl = slog.LevelWarn
		}
		log.Log(context.Background(), lvl, fmt.Sprintf("line %d", i))
	}
	es, more := r.Logs(domain.LogFilter{Limit: 100})
	if more || len(es) != 5 || es[0].Msg != "line 12" || es[4].Msg != "line 8" || es[0].Seq != 12 {
		t.Fatalf("kept: %+v %v", es, more)
	}
	page, more := r.Logs(domain.LogFilter{Limit: 2})
	if !more || len(page) != 2 || page[1].Msg != "line 11" {
		t.Fatalf("page 1: %+v %v", page, more)
	}
	page, more = r.Logs(domain.LogFilter{Limit: 2, Before: page[1].Seq})
	if !more || len(page) != 2 || page[0].Msg != "line 10" || page[1].Msg != "line 9" {
		t.Fatalf("page 2: %+v %v", page, more)
	}
	page, more = r.Logs(domain.LogFilter{Limit: 2, Before: page[1].Seq})
	if more || len(page) != 1 || page[0].Msg != "line 8" {
		t.Fatalf("page 3: %+v %v", page, more)
	}
	warn, _ := r.Logs(domain.LogFilter{MinLevel: domain.LogWarn})
	if len(warn) != 2 || warn[0].Msg != "line 12" || warn[1].Msg != "line 9" {
		t.Fatalf("warnings: %+v", warn)
	}
	// a page is a copy: changing it does not change the ring
	es[0].Attrs = append(es[0].Attrs, domain.LogAttr{Key: "x"})
	again, _ := r.Logs(domain.LogFilter{Limit: 1})
	if len(again[0].Attrs) != 0 {
		t.Error("the ring shares its attributes")
	}
	if bad, more := r.Logs(domain.LogFilter{Query: "rx:("}); bad != nil || more {
		t.Error("an invalid search matched")
	}
	rx, _ := r.Logs(domain.LogFilter{Query: `rx:^line (9|1[01])$`})
	if len(rx) != 3 || rx[0].Msg != "line 11" {
		t.Errorf("regex: %+v", rx)
	}
	if one := New(0); len(one.buf) != 1 {
		t.Error("capacity below 1")
	}
}

func TestRingConcurrent(t *testing.T) {
	log, r, _ := logger(100, slog.LevelInfo)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				log.Info("x", "g", g, "i", i)
				r.Logs(domain.LogFilter{Query: "x"})
			}
		}()
	}
	wg.Wait()
	es, more := r.Logs(domain.LogFilter{Limit: 500})
	if len(es) != 100 || more || es[0].Seq != 400 {
		t.Fatalf("kept %d, newest seq %d", len(es), es[0].Seq)
	}
}

type failing struct{ slog.Handler }

func (failing) Handle(context.Context, slog.Record) error { return errors.New("stdout closed") }

func TestKeptWhenThePrintFails(t *testing.T) {
	r := New(3)
	h := Tee(failing{slog.NewTextHandler(&bytes.Buffer{}, nil)}, r)
	if err := h.Handle(context.Background(), slog.NewRecord(time.Time{}, slog.LevelWarn, "m", 0)); err == nil {
		t.Error("the error of next is lost")
	}
	es, _ := r.Logs(domain.LogFilter{})
	if len(es) != 1 || es[0].At.IsZero() {
		t.Fatalf("%+v", es)
	}
	if g, ok := h.WithGroup("").(Handler); !ok || g.group != "" {
		t.Error("an empty group is not a no-op")
	}
}
