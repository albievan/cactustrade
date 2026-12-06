package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// bulk posts to a bulk agent route and decodes its rows.
func (x *agentTC) bulk(path, body string, hdr ...string) (int, []map[string]any) {
	x.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(context.Background(), "POST", x.srv.URL+path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := x.c.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	var rows []map[string]any
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &rows)
	return resp.StatusCode, rows
}

func rowFor(rows []map[string]any, acct, kind string) map[string]any {
	for _, r := range rows {
		if r["accountId"] == acct && r["kind"] == kind {
			return r
		}
	}
	return nil
}

// TestStartStopAllEndpoints (owner 2026-12-06): start-all and stop-all need CSRF, report one
// row per agent, and go through the one-account rules.
func TestStartStopAllEndpoints(t *testing.T) {
	x := newAgentTC(t)
	csrf := x.csrfHdr()
	limits := `{"tradingBudgetCents":500000,"dailyLossBp":200,"drawdownBp":1000,"maxPositionBp":2000,"maxOpenPositions":5,` +
		`"noEntryBeforeCloseMinutes":30,"flattenBeforeCloseMinutes":10,"maxPortfolioAgeSeconds":5,"maxQuoteAgeSeconds":5,"maxShortBp":2500}`
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", limits, csrf...); code != 200 {
		t.Fatalf("limits %d %v", code, m)
	}
	if code, m, _ := x.do("POST", "/api/v1/agent/reconcile", "", csrf...); code != 200 {
		t.Fatalf("reconcile %d %v", code, m)
	}
	if code, _ := x.bulk("/api/v1/agents/start-all", ""); code != 403 {
		t.Fatalf("start-all without CSRF: %d", code)
	}
	if code, _ := x.bulk("/api/v1/agents/start-all", `{"bogus":true}`, csrf...); code != 400 {
		t.Fatalf("start-all with an unknown field: %d", code)
	}
	code, rows := x.bulk("/api/v1/agents/start-all", `{"includeReal":false}`, csrf...)
	r := rowFor(rows, x.acct, "shares")
	if code != 200 || r == nil || r["outcome"] != "done" || r["state"] != "running" || r["mode"] != "demo" {
		t.Fatalf("start-all %d %v", code, rows)
	}
	if c := rowFor(rows, x.acct, "crypto"); c == nil || c["outcome"] != "skipped" || c["why"] == "" {
		t.Fatalf("crypto row %v", rows)
	}
	if code, m, _ := x.do("GET", "/api/v1/agent", ""); code != 200 || m["state"] != "running" {
		t.Fatalf("agent %d %v", code, m)
	}
	if code, _ := x.bulk("/api/v1/agents/stop-all", ""); code != 403 {
		t.Fatalf("stop-all without CSRF: %d", code)
	}
	code, rows = x.bulk("/api/v1/agents/stop-all", "", csrf...)
	if r := rowFor(rows, x.acct, "shares"); code != 200 || r == nil || r["outcome"] != "done" || r["state"] != "stopped" {
		t.Fatalf("stop-all %d %v", code, rows)
	}
}
