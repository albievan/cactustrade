package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestLearningHubEndpoints (R109): settings (the token never comes back), upload as a new
// file, sync of another system's file, and the view of what was imported.
func TestLearningHubEndpoints(t *testing.T) {
	hub := &fakes.Hub{}
	x := newAgentTCWith(t, func(d *app.Deps) { d.Hub = hub })
	base := "/api/v1/accounts/" + x.acct + "/knowledge/hub"

	if code, _, _ := x.do("POST", base+"/upload", "", x.csrfHdr()...); code != 400 {
		t.Fatalf("upload without a repository: %d", code)
	}
	if code, _, _ := x.do("PUT", "/api/v1/knowledge/hub", `{"repo":"bad repo"}`, x.csrfHdr()...); code != 400 {
		t.Fatalf("bad repo: %d", code)
	}
	code, m, _ := x.do("PUT", "/api/v1/knowledge/hub", `{"repo":"owner/hub","token":"test-hub-token"}`, x.csrfHdr()...)
	if code != 200 || m["repo"] != "owner/hub" || m["branch"] != "main" || m["tokenSet"] != true || m["available"] != true {
		t.Fatalf("settings %d %v", code, m)
	}
	if strings.Contains(fmt.Sprint(m), "test-hub-token") {
		t.Fatal("the token came back")
	}
	at := time.Date(2026, 11, 20, 22, 0, 0, 0, time.UTC)
	if _, err := x.store.Knowledge().CreateVersion(context.Background(), domain.KnowledgeVersion{ID: "kv-1", AccountID: x.acct, CreatedAt: at},
		[]domain.TrackRecord{{Scope: domain.ScopeInstrument, Key: "1001", N: 12, Wins: 7, SumRbp: 20_000, SumNet: 300_00}}); err != nil {
		t.Fatal(err)
	}

	code, m, _ = x.do("POST", base+"/upload", "", x.csrfHdr()...)
	if code != 200 || m["already"] != false || !strings.HasPrefix(m["path"].(string), "learnings/") {
		t.Fatalf("upload %d %v", code, m)
	}

	other := domain.LearningBundle{
		Format: domain.LearningBundleFormat, System: "ffff0000aaaa1111", UploadedAt: at,
		Records:   []domain.SharedRecord{{Scope: domain.ScopePlaybookRegime, Key: "trend_breakout/trending", N: 3, Wins: 2, SumRbp: 15_000}},
		Watchlist: []domain.SharedShare{},
	}
	p, d, err := domain.EncodeBundle(other)
	if err != nil {
		t.Fatal(err)
	}
	hub.Put(p, d)
	code, m, _ = x.do("POST", base+"/sync", "", x.csrfHdr()...)
	if code != 200 || m["files"] != 1.0 || m["systems"] != 1.0 || m["more"] != false {
		t.Fatalf("sync %d %v", code, m)
	}
	if sh := m["shares"].(map[string]any); sh["added"] == nil || sh["themesCreated"] == nil {
		t.Fatalf("shares %v", sh)
	}

	code, m, _ = x.do("GET", "/api/v1/knowledge/hub", "")
	if code != 200 || m["systems"] != 1.0 || len(m["uploads"].([]any)) != 1 || len(m["imported"].([]any)) != 1 || m["lastSync"] == nil {
		t.Fatalf("view %d %v", code, m)
	}
	c := m["combined"].([]any)[0].(map[string]any)
	if c["key"] != "trend_breakout/trending" || c["trades"] != 3.0 || c["sumR"] != 1.5 || c["systems"] != 1.0 {
		t.Fatalf("combined %v", c)
	}
	if strings.Contains(fmt.Sprint(m), "test-hub-token") {
		t.Fatal("the token is in the view")
	}
	if code, _, _ := x.do("POST", "/api/v1/accounts/nope/knowledge/hub/sync", "", x.csrfHdr()...); code != 404 {
		t.Fatalf("another account: %d", code)
	}

	// The automatic sync and upload switch (R110).
	if code, _, _ := x.do("PUT", base+"/auto", `{"enabled":"yes"}`, x.csrfHdr()...); code != 400 {
		t.Fatalf("bad body: %d", code)
	}
	code, m, _ = x.do("PUT", base+"/auto", `{"enabled":true}`, x.csrfHdr()...)
	if code != 200 || m["auto"] != true || m["autoAccountId"] != x.acct {
		t.Fatalf("auto on %d %v", code, m)
	}
	code, m, _ = x.do("GET", "/api/v1/knowledge/hub", "")
	if code != 200 || m["setup"].(map[string]any)["auto"] != true {
		t.Fatalf("view auto %d %v", code, m)
	}
	code, m, _ = x.do("PUT", base+"/auto", `{"enabled":false}`, x.csrfHdr()...)
	if code != 200 || m["auto"] != false {
		t.Fatalf("auto off %d %v", code, m)
	}
	if code, _, _ := x.do("PUT", "/api/v1/accounts/nope/knowledge/hub/auto", `{"enabled":true}`, x.csrfHdr()...); code != 404 {
		t.Fatalf("auto for another account: %d", code)
	}
}
