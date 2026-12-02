package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/adapters/logctx"
	"github.com/albievan/cactustrade/internal/adapters/logring"
	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

// TestLogsPage (R82): an unexpected failure answers with an error reference, and the admin
// finds the full error on the Logs page by searching for it.
func TestLogsPage(t *testing.T) {
	ring := logring.New(domain.LogCapacity)
	log := slog.New(logctx.New(logring.Tee(slog.NewJSONHandler(&syncBuffer{}, &slog.HandlerOptions{Level: slog.LevelInfo}), ring)))
	x := newAgentTCServer(t, func(d *app.Deps) { d.Logs = ring }, Config{}, log)

	// an unexpected error: 500 without internals, with a reference
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/llm/profiles", nil)
	withState(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x.h.fail(w, r, errors.New("app.SaveLLMProfile: dial tcp 10.0.0.9:11434: connection refused"))
	})).ServeHTTP(rec, req)
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 500 || p.ErrorId == nil || len(*p.ErrorId) != 12 {
		t.Fatalf("500: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Error("the error's detail reached the client")
	}
	ref := *p.ErrorId

	code, m, _ := x.do("GET", "/api/v1/system/logs?q="+ref, "")
	if code != 200 {
		t.Fatalf("logs %d %v", code, m)
	}
	es := m["entries"].([]any)
	if len(es) != 1 || m["capacity"] != float64(domain.LogCapacity) || m["more"] != false {
		t.Fatalf("search by reference: %v", m)
	}
	line := es[0].(map[string]any)
	got := map[string]string{}
	for _, a := range line["attrs"].([]any) {
		a := a.(map[string]any)
		got[a["key"].(string)] = a["value"].(string)
	}
	if line["level"] != "ERROR" || line["message"] != "request failed" || got["error_id"] != ref ||
		!strings.Contains(got["err"], "connection refused") || got["path"] != "/api/v1/llm/profiles" {
		t.Errorf("line %v", line)
	}

	// the request lines of this test are kept too, newest first, and page back
	code, m, _ = x.do("GET", "/api/v1/system/logs?level=INFO&q=http&limit=1", "")
	if code != 200 || len(m["entries"].([]any)) != 1 || m["more"] != true {
		t.Fatalf("page 1: %d %v", code, m)
	}
	seq := m["entries"].([]any)[0].(map[string]any)["seq"].(float64)
	code, m, _ = x.do("GET", "/api/v1/system/logs?level=INFO&q=http&limit=1&before="+jsonNum(seq), "")
	if code != 200 || len(m["entries"].([]any)) != 1 || m["entries"].([]any)[0].(map[string]any)["seq"].(float64) >= seq {
		t.Fatalf("page 2: %d %v", code, m)
	}

	// filters (R82): a regex on key=value, an exclusion, the request lines hidden, a time range
	code, m, _ = x.do("GET", "/api/v1/system/logs?q="+url.QueryEscape(`rx:^error_id=[0-9a-f]{12}$`)+"&hideRequests=true", "")
	if code != 200 || len(m["entries"].([]any)) != 1 || m["entries"].([]any)[0].(map[string]any)["message"] != "request failed" {
		t.Fatalf("regex: %d %v", code, m)
	}
	code, m, _ = x.do("GET", "/api/v1/system/logs?exclude="+url.QueryEscape("rx:^http$"), "")
	if code != 200 || len(m["entries"].([]any)) != 1 {
		t.Fatalf("exclude: %d %v", code, m)
	}
	code, m, _ = x.do("GET", "/api/v1/system/logs?since="+url.QueryEscape("2000-01-01T00:00:00Z")+"&until="+url.QueryEscape("2001-01-01T00:00:00Z"), "")
	if code != 200 || len(m["entries"].([]any)) != 0 {
		t.Fatalf("time range: %d %v", code, m)
	}
	code, m, _ = x.do("GET", "/api/v1/system/logs?q="+url.QueryEscape("rx:(unclosed"), "")
	if code != 400 || m["field"] != "q" || !strings.Contains(m["detail"].(string), "regular expression") {
		t.Fatalf("bad regex: %d %v", code, m)
	}

	for _, bad := range []string{"level=LOUD", "before=0", "limit=0", "limit=501", "q=" + strings.Repeat("x", 201)} {
		if code, m, _ := x.do("GET", "/api/v1/system/logs?"+bad, ""); code != 400 {
			t.Errorf("%s: %d %v", bad, code, m)
		}
	}
}

func jsonNum(f float64) string { b, _ := json.Marshal(f); return string(b) }

// TestPanicHasReference (R82): a panic answers with a reference that its log line carries.
func TestPanicHasReference(t *testing.T) {
	ring := logring.New(10)
	s := &Server{log: slog.New(logring.Tee(slog.NewTextHandler(io.Discard, nil), ring))}
	rec := httptest.NewRecorder()
	s.recoverer(withState(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("nil map") }))).
		ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 500 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	es, _ := ring.Logs(domain.LogFilter{})
	if p.ErrorId == nil || len(es) != 1 || !(domain.LogFilter{Query: *p.ErrorId}).Match(es[0]) {
		t.Fatalf("problem %+v, lines %+v", p, es)
	}
	// a problem with no failure behind it carries none
	rec = httptest.NewRecorder()
	writeProblem(rec, httptest.NewRequest("GET", "/x", nil).WithContext(context.Background()), 404, "Not found", "", "")
	if strings.Contains(rec.Body.String(), "errorId") {
		t.Errorf("404 with a reference: %s", rec.Body)
	}
}
