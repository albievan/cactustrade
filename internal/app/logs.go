package app

import (
	"context"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// LogPage is one page of the server's log (R82).
type LogPage struct {
	Entries  []domain.LogEntry
	More     bool // older matching lines exist: ask again with Before = the last Seq
	Capacity int  // lines the server keeps
}

// Logs returns the server's newest log lines passing f (R82). Admins only (the audit
// permission): the lines name every account, user and address.
func (s *Service) Logs(_ context.Context, p Principal, f domain.LogFilter) (LogPage, error) {
	if err := s.authorize(p, domain.PermViewAudit); err != nil {
		return LogPage{}, err
	}
	f, err := domain.ValidateLogFilter(f)
	if err != nil {
		return LogPage{}, err
	}
	if s.d.Logs == nil {
		return LogPage{}, fmt.Errorf("the log is not kept by this server: %w", domain.ErrUnavailable)
	}
	es, more := s.d.Logs.Logs(f)
	return LogPage{Entries: es, More: more, Capacity: domain.LogCapacity}, nil
}
