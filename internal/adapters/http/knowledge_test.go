package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestKnowledgeEndpoints (PLAN 85.9): the status with its records, actions and constants;
// the mode (CSRF, invalid mode); learn now refused while NYSE is open (409); the reset with
// its typed phrase (400 when wrong); the versions and outcomes with paging; and on a real
// account an operator who owns it may not switch apply on (403, D76).
func TestKnowledgeEndpoints(t *testing.T) {
	x := newAgentTC(t)
	csrf := x.csrfHdr()
	ctx := context.Background()
	base := "/api/v1/accounts/" + x.acct + "/knowledge"
	at := time.Date(2026, 11, 20, 22, 0, 0, 0, time.UTC)
	if err := x.store.Knowledge().UpsertOutcome(ctx, domain.TradeOutcome{
		AccountID: x.acct, PositionID: 41, Instrument: 1001, Symbol: "AAPL", Market: domain.MarketNYSE, Direction: domain.Long,
		Playbook: "trend_breakout", Regime: domain.RegimeTrending, Entry: 100_000_000, Stop: 97_000_000, Open: 100_100_000, Close: 101_000_000,
		OpenedAt: at.Add(-time.Hour), ClosedAt: at, HoldSeconds: 3600, Net: 9_00, Invested: 1_000_00, Risk: 30_00, Rbp: 3_000, SlippageBp: 10, LearnedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.store.Knowledge().CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-1", AccountID: x.acct, CreatedAt: at, Outcomes: 12, Note: "positions 41"},
		[]domain.TrackRecord{{Scope: domain.ScopeInstrument, Key: "1001", N: 12, Wins: 1, SumRbp: -120_000, SumNet: -300_00}}); err != nil {
		t.Fatal(err)
	}

	code, m, _ := x.do("GET", base, "")
	if code != 200 || m["mode"] != "observe" || m["accountName"] != "Main demo" || m["canSetMode"] != true || m["canApply"] != true ||
		m["canLearnNow"] != false || m["resetPhrase"] != "RESET KNOWLEDGE Main demo" || m["lastLearnedAt"] == nil ||
		m["fomcDatesUntil"] != domain.FOMCDatesUntil().Format(time.DateOnly) || m["fomcDatesNeedUpdate"] != false {
		t.Fatalf("status %d %v", code, m)
	}
	if !strings.Contains(m["learnNowReason"].(string), "has not closed") {
		t.Fatalf("learn now reason %v", m["learnNowReason"])
	}
	recs := m["records"].([]any)
	r := recs[0].(map[string]any)
	if len(recs) != 1 || r["action"] != "skip" || r["factorBp"] != 5000.0 || r["meanRBp"] != -10_000.0 || r["scoreBp"] != -3750.0 || r["trades"] != 12.0 {
		t.Fatalf("records %v", recs)
	}
	c := m["constants"].(map[string]any)
	if c["priorK"] != 20.0 || c["maxFactorBp"] != 15_000.0 || c["skipBelowBp"] != -2_500.0 || c["learnAfterCloseMinutes"] != 30.0 || len(c["scopes"].([]any)) != 3 {
		t.Fatalf("constants %v", c)
	}
	if v := m["version"].(map[string]any); v["seq"] != 1.0 || v["by"] != "" || v["reset"] != false {
		t.Fatalf("version %v", v)
	}

	for _, s := range []agentStep{
		{"mode without CSRF", "PUT", base + "/settings", `{"mode":"apply"}`, nil, 403, ""},
		{"unknown mode", "PUT", base + "/settings", `{"mode":"always"}`, csrf, 400, ""},
		{"apply", "PUT", base + "/settings", `{"mode":"apply"}`, csrf, 200, ""},
		{"learn now while NYSE is open", "POST", base + "/learn", "", csrf, 409, ""},
		{"reset with the wrong phrase", "POST", base + "/reset", `{"confirm":"RESET Main demo"}`, csrf, 400, ""},
		{"reset", "POST", base + "/reset", `{"confirm":"RESET KNOWLEDGE Main demo"}`, csrf, 200, ""},
		{"versions: limit too large", "GET", base + "/versions?limit=999", "", nil, 400, ""},
		{"outcomes: limit too large", "GET", base + "/outcomes?limit=999", "", nil, 400, ""},
		{"another account: not found", "GET", "/api/v1/accounts/nope/knowledge", "", nil, 404, ""},
	} {
		code, m, _ := x.do(s.method, s.path, s.body, s.hdr...)
		if code != s.code {
			t.Fatalf("%s: %d %v", s.name, code, m)
		}
		switch s.name {
		case "apply":
			if m["mode"] != "apply" || m["modeUpdatedAt"] == nil {
				t.Fatalf("apply: %v", m)
			}
		case "learn now while NYSE is open":
			if !strings.Contains(m["detail"].(string), "has not closed") {
				t.Fatalf("learn now: %v", m)
			}
		case "reset with the wrong phrase":
			if !strings.Contains(m["detail"].(string), "RESET KNOWLEDGE Main demo") {
				t.Fatalf("reset: %v", m)
			}
		case "reset":
			if v := m["version"].(map[string]any); v["seq"] != 2.0 || v["reset"] != true || v["by"] != "admin" || len(m["records"].([]any)) != 0 {
				t.Fatalf("reset: %v", m)
			}
		}
	}

	var vs []map[string]any
	if code := x.getJSON(base+"/versions?limit=1", &vs); code != 200 || len(vs) != 1 || vs[0]["seq"] != 2.0 {
		t.Fatalf("versions %d %v", code, vs)
	}
	if code := x.getJSON(base+"/versions?beforeSeq=2", &vs); code != 200 || len(vs) != 1 || vs[0]["seq"] != 1.0 || vs[0]["note"] != "positions 41" {
		t.Fatalf("versions page 2 %d %v", code, vs)
	}
	var os []map[string]any
	if code := x.getJSON(base+"/outcomes", &os); code != 200 || len(os) != 1 || os[0]["positionId"] != 41.0 || os[0]["rBp"] != 3000.0 ||
		os[0]["entry"] != "100" || os[0]["openRate"] != "100.1" || os[0]["direction"] != "long" || os[0]["riskCents"] != 3000.0 {
		t.Fatalf("outcomes %d %v", code, os)
	}
	if code := x.getJSON(base+"/outcomes?before="+at.Format(time.RFC3339), &os); code != 200 || len(os) != 0 {
		t.Fatalf("outcomes page 2 %d %v", code, os)
	}
	as, err := x.store.Audit().List(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range as {
		got[e.Action] = true
	}
	if !got["knowledge.mode_changed"] || !got["knowledge.reset"] {
		t.Fatalf("audit %v", got)
	}

	// D76: an operator who owns a real-money account may observe but not apply.
	x.createUser("otto", "otto's long password", "operator")
	if code, _, _ := x.do("POST", "/api/v1/auth/logout", "", x.csrfHdr()...); code/100 != 2 {
		t.Fatalf("logout %d", code)
	}
	x.login("otto", "otto's long password")
	code, m, _ = x.do("POST", "/api/v1/accounts", `{"name":"Live","mode":"real"}`, x.csrfHdr()...)
	if code != 201 {
		t.Fatalf("create real %d %v", code, m)
	}
	real := "/api/v1/accounts/" + m["id"].(string) + "/knowledge"
	if code, m, _ := x.do("GET", real, ""); code != 200 || m["canSetMode"] != true || m["canApply"] != false || m["canReset"] != false {
		t.Fatalf("real status %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", real+"/settings", `{"mode":"apply"}`, x.csrfHdr()...); code != 403 || !strings.Contains(m["detail"].(string), "only an admin") {
		t.Fatalf("operator apply on real %d %v", code, m)
	}
	if code, m, _ := x.do("POST", real+"/reset", `{"confirm":"RESET KNOWLEDGE Live"}`, x.csrfHdr()...); code != 403 {
		t.Fatalf("operator reset on real %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", real+"/settings", `{"mode":"off"}`, x.csrfHdr()...); code != 200 || m["mode"] != "off" {
		t.Fatalf("operator off on real %d %v", code, m)
	}
	// Not shared with otto: not found.
	if code, _, _ := x.do("GET", base, ""); code != 404 {
		t.Fatalf("otto on the admin's account: %d", code)
	}
}

// TestKnowledgeNotesSourcesFeeds (85.11): the notes list (filters, paging, text as JSON
// strings); the sources (admin, an unverified source refused, CSRF) and the feeds (validated
// https, 201/204, audited); a viewer may list notes but not the sources or feeds.
func TestKnowledgeNotesSourcesFeeds(t *testing.T) {
	x := newAgentTC(t)
	csrf := x.csrfHdr()
	ctx := context.Background()
	at := time.Date(2026, 11, 23, 13, 30, 0, 0, time.UTC)
	if err := x.store.Instruments().Upsert(ctx, domain.Instrument{ID: 1001, Symbol: "AAPL", Type: "Stocks", Market: domain.MarketNYSE},
		domain.Eligibility{Instrument: 1001, RealLong: true}, at); err != nil {
		t.Fatal(err)
	}
	for i, it := range []struct {
		src  domain.NoteSource
		inst domain.InstrumentID
		item domain.SourceItem
	}{
		{domain.SourceBLS, 0, domain.SourceItem{Kind: domain.NoteRelease, Title: "Consumer Price Index", URL: "https://www.bls.gov/schedule/news_release/bls.ics", Codes: []string{"cpi"}, PublishedAt: at}},
		{domain.SourceFeeds, 1001, domain.SourceItem{Kind: domain.NoteFeedItem, Title: `<img src=x onerror="alert(1)"> results`, URL: "https://ir.example.com/q3", PublishedAt: at.Add(time.Hour)}},
	} {
		n, err := domain.NewNote([]string{"kn-b", "kn-c"}[i], it.src, it.inst, it.item, at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.store.Knowledge().AddNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	notes := "/api/v1/accounts/" + x.acct + "/knowledge/notes"
	var ns []map[string]any
	if code := x.getJSON(notes, &ns); code != 200 || len(ns) != 2 || ns[0]["title"] != `<img src=x onerror="alert(1)"> results` ||
		ns[0]["symbol"] != "AAPL" || ns[0]["host"] != "ir.example.com" || ns[0]["kind"] != "feed" || ns[1]["instrumentId"] != 0.0 {
		t.Fatalf("notes %d %v", code, ns)
	}
	if _, ok := ns[0]["summary"]; ok {
		t.Fatalf("a summary before 85.12: %v", ns[0])
	}
	if code := x.getJSON(notes+"?instrument=0", &ns); code != 200 || len(ns) != 1 || ns[0]["source"] != "bls" {
		t.Fatalf("market-wide %d %v", code, ns)
	}
	if code := x.getJSON(notes+"?limit=1&before="+at.Add(time.Hour).Format(time.RFC3339)+"&beforeId=kn-c", &ns); code != 200 || len(ns) != 1 || ns[0]["id"] != "kn-b" {
		t.Fatalf("page %d %v", code, ns)
	}

	for _, s := range []agentStep{
		{"notes: bad limit", "GET", notes + "?limit=999", "", nil, 400, ""},
		{"sources", "GET", "/api/v1/knowledge/sources", "", nil, 200, ""},
		{"sources without CSRF", "PUT", "/api/v1/knowledge/sources", `{"enabled":["fed"],"contact":""}`, nil, 403, ""},
		{"EDGAR not verified", "PUT", "/api/v1/knowledge/sources", `{"enabled":["edgar"],"contact":"ops@example.com"}`, csrf, 400, ""},
		{"unknown source", "PUT", "/api/v1/knowledge/sources", `{"enabled":["web"],"contact":""}`, csrf, 400, ""},
		{"fed and feeds", "PUT", "/api/v1/knowledge/sources", `{"enabled":["fed","feeds"],"contact":"ops@example.com"}`, csrf, 200, ""},
		{"summaries on", "PUT", "/api/v1/knowledge/sources", `{"enabled":["fed","feeds"],"contact":"ops@example.com","summaries":true}`, csrf, 200, ""},
		{"summaries left out: kept", "PUT", "/api/v1/knowledge/sources", `{"enabled":["fed","feeds"],"contact":"ops@example.com"}`, csrf, 200, ""},
		{"feed: http", "POST", "/api/v1/knowledge/feeds", `{"instrumentId":1001,"url":"http://ir.example.com/rss"}`, csrf, 400, ""},
		{"feed: metadata", "POST", "/api/v1/knowledge/feeds", `{"instrumentId":1001,"url":"https://169.254.169.254/rss"}`, csrf, 400, ""},
		{"feed", "POST", "/api/v1/knowledge/feeds", `{"instrumentId":1001,"url":"https://ir.example.com/rss"}`, csrf, 201, ""},
		{"feed twice", "POST", "/api/v1/knowledge/feeds", `{"instrumentId":1001,"url":"https://ir.example.com/rss"}`, csrf, 409, ""},
		{"remove unknown", "DELETE", "/api/v1/knowledge/feeds/nope", "", csrf, 404, ""},
	} {
		code, m, _ := x.do(s.method, s.path, s.body, s.hdr...)
		if code != s.code {
			t.Fatalf("%s: %d %v", s.name, code, m)
		}
		switch s.name {
		case "sources":
			if len(m["sources"].([]any)) != len(domain.NoteSources) || m["userAgent"] != "cactusTrade/9.9.9" || m["summaries"] != false ||
				m["summariesPerDay"] != float64(domain.KnowledgeSummariesPerDay) || m["summariesToday"] != 0.0 || m["summaryUnavailable"] == nil {
				t.Fatalf("sources %v", m)
			}
		case "fed and feeds":
			if m["contact"] != "ops@example.com" || m["userAgent"] != "cactusTrade/9.9.9 (ops@example.com)" || m["summaries"] != false {
				t.Fatalf("set %v", m)
			}
		case "summaries on", "summaries left out: kept":
			if m["summaries"] != true {
				t.Fatalf("%s: %v", s.name, m)
			}
		case "feed":
			if m["symbol"] != "AAPL" || m["host"] != "ir.example.com" || m["addedBy"] != "admin" || m["enabled"] != true {
				t.Fatalf("feed %v", m)
			}
		}
	}
	var fs []map[string]any
	if code := x.getJSON("/api/v1/knowledge/feeds", &fs); code != 200 || len(fs) != 1 {
		t.Fatalf("feeds %d %v", code, fs)
	}
	if code, m, _ := x.do("DELETE", "/api/v1/knowledge/feeds/"+fs[0]["id"].(string), "", csrf...); code != 204 {
		t.Fatalf("remove %d %v", code, m)
	}

	// A viewer with access sees the notes, not the sources or feeds.
	x.createUser("vera", "vera's long password", "viewer")
	if code, m, _ := x.do("PUT", "/api/v1/accounts/"+x.acct+"/shares", `{"username":"vera","access":"view"}`, csrf...); code/100 != 2 {
		t.Fatalf("share %d %v", code, m)
	}
	if code, _, _ := x.do("POST", "/api/v1/auth/logout", "", x.csrfHdr()...); code/100 != 2 {
		t.Fatalf("logout %d", code)
	}
	x.login("vera", "vera's long password")
	if code := x.getJSON(notes, &ns); code != 200 || len(ns) != 2 {
		t.Fatalf("viewer notes %d", code)
	}
	if code, _, _ := x.do("GET", "/api/v1/knowledge/sources", ""); code != 403 {
		t.Fatalf("viewer sources %d", code)
	}
	if code, _, _ := x.do("GET", "/api/v1/knowledge/feeds", ""); code != 403 {
		t.Fatalf("viewer feeds %d", code)
	}
}

// TestKnowledgeWhatIfEndpoint (goal 2026-12-06): position 41 opened before version 1 (kept);
// 42 after it, and version 1 skips AAPL.
func TestKnowledgeWhatIfEndpoint(t *testing.T) {
	x := newAgentTC(t)
	ctx := context.Background()
	base := "/api/v1/accounts/" + x.acct + "/knowledge"
	at := time.Date(2026, 11, 20, 22, 0, 0, 0, time.UTC)
	for _, o := range []domain.TradeOutcome{
		{
			AccountID: x.acct, PositionID: 41, Instrument: 1001, Symbol: "AAPL", Market: domain.MarketNYSE, Direction: domain.Long,
			Entry: 100_000_000, Stop: 97_000_000, Open: 100_100_000, Close: 101_000_000,
			OpenedAt: at.Add(-time.Hour), ClosedAt: at, HoldSeconds: 3600, Net: 9_00, Invested: 1_000_00, Risk: 30_00, Rbp: 3_000, LearnedAt: at,
		},
		{
			AccountID: x.acct, PositionID: 42, Instrument: 1001, Symbol: "AAPL", Market: domain.MarketNYSE, Direction: domain.Long,
			Entry: 100_000_000, Stop: 97_000_000, Open: 100_000_000, Close: 100_500_000,
			OpenedAt: at.Add(time.Hour), ClosedAt: at.Add(2 * time.Hour), HoldSeconds: 3600, Net: 5_00, Invested: 1_000_00, Risk: 30_00, Rbp: 1_666, LearnedAt: at.Add(3 * time.Hour),
		},
	} {
		if err := x.store.Knowledge().UpsertOutcome(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.store.Knowledge().CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-1", AccountID: x.acct, CreatedAt: at, Outcomes: 12, Note: "positions 41"},
		[]domain.TrackRecord{{Scope: domain.ScopeInstrument, Key: "1001", N: 12, Wins: 1, SumRbp: -120_000, SumNet: -300_00}}); err != nil {
		t.Fatal(err)
	}
	code, m, _ := x.do("GET", base+"/whatif", "")
	if code != 200 || m["trades"] != 2.0 || m["actualCents"] != 14_00.0 || m["whatIfCents"] != 9_00.0 || m["skipped"] != 1.0 || m["kept"] != 1.0 ||
		m["mode"] != "observe" || m["from"] == nil || m["capped"] != false {
		t.Fatalf("what-if %d %v", code, m)
	}
	if rows := m["rows"].([]any); len(rows) != 1 || rows[0].(map[string]any)["action"] != "skip" || rows[0].(map[string]any)["positionId"] != 42.0 {
		t.Fatalf("what-if rows %v", rows)
	}
	if code, _, _ := x.do("GET", "/api/v1/accounts/nope/knowledge/whatif", ""); code != 404 {
		t.Fatalf("what-if of another account: %d", code)
	}
}

// TestFinnhubEndpoints (R119): the setup round trip; the key is write-only (never in an
// answer), needs CSRF, and its switch is refused without it.
func TestFinnhubEndpoints(t *testing.T) {
	x := newAgentTC(t)
	csrf := x.csrfHdr()
	const key = "testkey0000000000000" // made up
	code, m, _ := x.do("GET", "/api/v1/knowledge/finnhub", "")
	if code != 200 || m["keySet"] != false || m["company"] != true || m["on"] != false {
		t.Fatalf("get %d %v", code, m)
	}
	for _, s := range []agentStep{
		{"switch without a key", "PUT", "/api/v1/knowledge/sources", `{"enabled":["finnhub"],"contact":""}`, csrf, 400, ""},
		{"without CSRF", "PUT", "/api/v1/knowledge/finnhub", `{"categories":["general"],"company":true,"apiKey":"` + key + `"}`, nil, 403, ""},
		{"bad category", "PUT", "/api/v1/knowledge/finnhub", `{"categories":["sports"],"company":true}`, csrf, 400, ""},
		{"bad key", "PUT", "/api/v1/knowledge/finnhub", `{"categories":["general"],"company":true,"apiKey":"a b"}`, csrf, 400, ""},
		{"set", "PUT", "/api/v1/knowledge/finnhub", `{"categories":["general","crypto"],"company":false,"apiKey":"` + key + `"}`, csrf, 200, ""},
		{"switch on", "PUT", "/api/v1/knowledge/sources", `{"enabled":["fed","finnhub"],"contact":""}`, csrf, 200, ""},
	} {
		code, m, _ = x.do(s.method, s.path, s.body, s.hdr...)
		if code != s.code {
			t.Fatalf("%s: %d %v", s.name, code, m)
		}
		if strings.Contains(fmt.Sprint(m), key) {
			t.Fatalf("%s: the key is in the answer", s.name)
		}
	}
	code, m, _ = x.do("GET", "/api/v1/knowledge/finnhub", "")
	if code != 200 || m["keySet"] != true || m["keyUpdatedAt"] == nil || m["on"] != true || m["company"] != false ||
		len(m["categories"].([]any)) != 2 || strings.Contains(fmt.Sprint(m), key) {
		t.Fatalf("after set %d %v", code, m)
	}
	if code, m, _ = x.do("PUT", "/api/v1/knowledge/finnhub", `{"categories":["general"],"company":true,"apiKey":""}`, csrf...); code != 200 || m["keySet"] != false || m["on"] != false {
		t.Fatalf("remove %d %v", code, m)
	}
}
