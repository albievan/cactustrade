package app

import (
	"context"
	"errors"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

type stubLogs struct {
	got domain.LogFilter
	es  []domain.LogEntry
}

func (s *stubLogs) Logs(f domain.LogFilter) ([]domain.LogEntry, bool) {
	s.got = f
	return s.es, true
}

func TestLogs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Logs(ctx, e.admin, domain.LogFilter{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("no log kept: %v", err)
	}
	src := &stubLogs{es: []domain.LogEntry{{Seq: 9, Level: domain.LogError, Msg: "request failed"}}}
	e.svc.d.Logs = src
	page, err := e.svc.Logs(ctx, e.admin, domain.LogFilter{MinLevel: "warn", Query: " ab12 "})
	if err != nil || len(page.Entries) != 1 || !page.More || page.Capacity != domain.LogCapacity {
		t.Fatalf("page %+v %v", page, err)
	}
	if src.got != (domain.LogFilter{MinLevel: domain.LogWarn, Query: "ab12", Limit: domain.DefaultLogPage}) {
		t.Errorf("filter passed on: %+v", src.got)
	}
	if _, err := e.svc.Logs(ctx, e.admin, domain.LogFilter{MinLevel: "loud"}); !errors.As(err, new(*domain.ValidationError)) {
		t.Errorf("bad level: %v", err)
	}
	for _, role := range []domain.Role{domain.RoleOperator, domain.RoleViewer} {
		p := e.user(t, "u"+string(role), role)
		if _, err := e.svc.Logs(ctx, p, domain.LogFilter{}); !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("%s: %v", role, err)
		}
	}
	if _, err := e.svc.Logs(ctx, Principal{}, domain.LogFilter{}); err == nil {
		t.Error("anonymous read the log")
	}
}
