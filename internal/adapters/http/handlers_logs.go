package httpapi

import (
	"net/http"

	"github.com/albievan/cactustrade/internal/domain"
)

// ListLogs answers the server's newest log lines (R82, admin).
func (s *Server) ListLogs(w http.ResponseWriter, r *http.Request, params ListLogsParams) {
	f := domain.LogFilter{}
	if params.Level != nil {
		f.MinLevel = string(*params.Level)
	}
	if params.Q != nil {
		f.Query = *params.Q
	}
	if params.Exclude != nil {
		f.Exclude = *params.Exclude
	}
	if params.Since != nil {
		f.Since = *params.Since
	}
	if params.Until != nil {
		f.Until = *params.Until
	}
	if params.Account != nil {
		f.Account = *params.Account
	}
	if params.HideRequests != nil {
		f.HideRequests = *params.HideRequests
	}
	if params.Before != nil {
		if *params.Before < 1 {
			writeProblem(w, r, http.StatusBadRequest, "Invalid input", "before: 1 or more", "before")
			return
		}
		f.Before = *params.Before
	}
	if params.Limit != nil {
		if *params.Limit < 1 {
			writeProblem(w, r, http.StatusBadRequest, "Invalid input", "limit: 1 to 500", "limit")
			return
		}
		f.Limit = *params.Limit
	}
	page, err := s.svc.Logs(r.Context(), state(r).principal, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := LogPage{Entries: make([]LogEntry, 0, len(page.Entries)), More: page.More, Capacity: page.Capacity}
	for _, e := range page.Entries {
		x := LogEntry{Seq: e.Seq, At: e.At, Level: e.Level, Message: e.Msg, Attrs: make([]LogAttr, 0, len(e.Attrs))}
		for _, a := range e.Attrs {
			x.Attrs = append(x.Attrs, LogAttr{Key: a.Key, Value: a.Value})
		}
		out.Entries = append(out.Entries, x)
	}
	writeJSON(w, http.StatusOK, out)
}
