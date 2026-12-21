package app

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// fetchEnv is an execEnv at 22:00 UTC on 23 November (every test market closed), with AAPL
// (NYSE) and an LSE share on the watchlist and fake public sources.
type fetchEnv struct {
	*execEnv
	src *fakes.Sources
}

func newFetchEnv(t *testing.T) *fetchEnv {
	t.Helper()
	x := supEnv(t, day(23, 22, 0))
	for _, id := range []domain.InstrumentID{instNYSE, instLSE} {
		if err := x.store.Watchlist().Add(x.ctx, x.a.ID, id, "test", x.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	src := &fakes.Sources{
		Tickers: map[string]int64{"AAPL": 320193, "BARC": 312069},
		Filed: map[int64][]domain.SourceItem{320193: {
			{Kind: domain.NoteFiling, Title: "8-K: 2.02 results of operations", URL: "https://www.sec.gov/Archives/edgar/data/320193/1/a.htm", Codes: []string{"8-K", "2.02"}, PublishedAt: day(23, 21, 30)},
			{Kind: domain.NoteFiling, Title: "10-Q filed", URL: "https://www.sec.gov/Archives/edgar/data/320193/2/b.htm", Codes: []string{"10-Q"}, PublishedAt: day(2, 12, 0)},
		}},
		Fed: []domain.SourceItem{
			{Kind: domain.NoteRelease, Title: "Federal Reserve issues FOMC statement", URL: "https://www.federalreserve.gov/newsevents/pressreleases/monetary20261123a.htm", Codes: []string{domain.CodeFOMC}, PublishedAt: day(23, 19, 0)},
			{Kind: domain.NoteRelease, Title: "Minutes", URL: "https://www.federalreserve.gov/newsevents/pressreleases/monetary20261103a.htm", Codes: []string{domain.CodeMonetary}, PublishedAt: day(3, 19, 0)},
			{Kind: domain.NoteRelease, Title: "Too old", URL: "https://www.federalreserve.gov/old.htm", Codes: []string{domain.CodeMonetary}, PublishedAt: day(23, 0, 0).Add(-401 * 24 * time.Hour)},
			{Kind: domain.NoteRelease, Title: "\u200b", URL: "https://www.federalreserve.gov/x.htm"}, // no usable title: not stored
		},
		BLS: []domain.SourceItem{
			{Kind: domain.NoteRelease, Title: "Consumer Price Index (scheduled)", URL: "https://www.bls.gov/schedule/news_release/bls.ics", Codes: []string{domain.CodeCPI}, PublishedAt: day(24, 13, 30)},
		},
		Feeds: map[string][]domain.SourceItem{"https://ir.example.com/rss": {
			{Kind: domain.NoteFeedItem, Title: "<script>x</script> results", URL: "https://ir.example.com/q3", PublishedAt: day(23, 21, 5)},
		}},
	}
	x.svc.d.Sources = src
	// EDGAR and BLS are not verified live (domain.SourceTermsVerified); here they are, to
	// cover them.
	x.svc.termsVerified = func(domain.NoteSource) (string, bool) { return "verified (test)", true }
	return &fetchEnv{execEnv: x, src: src}
}

func (f *fetchEnv) sources(t *testing.T, contact string, on ...domain.NoteSource) {
	t.Helper()
	m := map[domain.NoteSource]bool{}
	for _, s := range on {
		m[s] = true
	}
	if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, m, contact, nil); err != nil {
		t.Fatal(err)
	}
}

func (f *fetchEnv) fetch(t *testing.T) KnowledgeFetch {
	t.Helper()
	r, err := f.svc.FetchKnowledgeAll(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fetchEnv) notes(t *testing.T) []domain.KnowledgeNote {
	t.Helper()
	ns, err := f.store.Knowledge().Notes(f.ctx, ports.NoteFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

// keylessSources are the sources that need no key (Finnhub, R119, has its own tests).
var keylessSources = []domain.NoteSource{domain.SourceEDGAR, domain.SourceFed, domain.SourceBLS, domain.SourceFeeds}

func TestFetchKnowledgeAll(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "ops@example.com", keylessSources...)
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss"); err != nil {
		t.Fatal(err)
	}
	old, _ := domain.NewNote("old", domain.SourceFed, 0, domain.SourceItem{Kind: domain.NoteRelease, Title: "old", URL: "https://www.federalreserve.gov/o", PublishedAt: day(23, 0, 0).Add(-500 * 24 * time.Hour)}, day(1, 0, 0))
	if _, err := f.store.Knowledge().AddNote(f.ctx, old); err != nil {
		t.Fatal(err)
	}
	r := f.fetch(t)
	if r.Why != "" || len(r.Errors) != 0 || r.Purged != 1 || r.Feeds != 1 {
		t.Fatalf("fetch %+v", r)
	}
	want := map[domain.NoteSource]int{domain.SourceEDGAR: 2, domain.SourceFed: 2, domain.SourceBLS: 1, domain.SourceFeeds: 1}
	for src, n := range want {
		if r.Added[src] != n {
			t.Fatalf("added %v, want %v", r.Added, want)
		}
	}
	// EDGAR: the ticker map, then AAPL's filings of the last 30 days (the LSE share is not
	// a US company).
	if calls := f.src.Calls(); !slices.Equal(calls, []string{"tickers", "filings 320193", "fed", "bls", "feed https://ir.example.com/rss"}) {
		t.Fatalf("calls %v", calls)
	}
	ns := f.notes(t)
	byTitle := map[string]domain.KnowledgeNote{}
	for _, n := range ns {
		byTitle[n.Title] = n
	}
	if n := byTitle["8-K: 2.02 results of operations"]; n.Instrument != instNYSE || n.Source != domain.SourceEDGAR || !n.FetchedAt.Equal(day(23, 22, 0)) {
		t.Fatalf("filing note %+v", n)
	}
	if n := byTitle["<script>x</script> results"]; n.Instrument != instNYSE || n.Kind != domain.NoteFeedItem {
		t.Fatalf("feed note %+v (stored as text)", n)
	}
	if n := byTitle["Federal Reserve issues FOMC statement"]; n.Instrument != 0 || !n.IsEventRelease() {
		t.Fatalf("release note %+v", n)
	}
	if len(ns) != 6 {
		t.Fatalf("%d notes", len(ns))
	}
	// Audited and announced.
	var audited bool
	for _, e := range f.store.AuditEntries() {
		if e.Action == "knowledge.fetch" && e.Actor == "system" && strings.Contains(e.Details, "fed 2") && strings.Contains(e.Details, "purged 1") {
			audited = true
		}
		if strings.Contains(e.Details, "ops@example.com") {
			t.Fatalf("the contact is in the audit: %+v", e)
		}
	}
	if !audited {
		t.Fatalf("no audit row: %+v", f.store.AuditEntries())
	}
	st, _ := f.store.Knowledge().SourceSettings(f.ctx)
	for _, src := range keylessSources {
		if !st.LastFetch[src].Equal(day(23, 22, 0)) || st.LastError[src] != "" {
			t.Fatalf("%s last fetch %v %q", src, st.LastFetch[src], st.LastError[src])
		}
	}

	// Not again within KnowledgeFetchEvery.
	f.clock.Advance(time.Hour)
	if r := f.fetch(t); r.Why == "" || len(f.src.Calls()) != 5 {
		t.Fatalf("again after an hour: %+v", r)
	}
	// After it: the same items are not stored twice; the ticker map is cached for a day.
	f.clock.Advance(KnowledgeFetchEvery)
	r = f.fetch(t)
	if r.AddedTotal() != 0 || len(f.notes(t)) != 6 {
		t.Fatalf("second fetch %+v", r)
	}
	if calls := f.src.Calls(); slices.Index(calls[5:], "tickers") >= 0 {
		t.Fatalf("the ticker map was read again: %v", calls)
	}
}

func TestFetchKnowledgeNotDue(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "") // an admin saved every source off: a saved "off" beats the default
	if r := f.fetch(t); !strings.Contains(r.Why, "no source") {
		t.Fatalf("nothing on: %+v", r)
	}
	f.sources(t, "", domain.SourceFed)
	f.clock.Advance(day(24, 15, 0).Sub(f.clock.Now())) // LSE and NYSE in session
	if r := f.fetch(t); !strings.Contains(r.Why, "is in session") || len(f.src.Calls()) != 0 {
		t.Fatalf("in session: %+v %v", r, f.src.Calls())
	}
	f.svc.d.Calendar = nil
	if r := f.fetch(t); r.Why != "no market calendar" {
		t.Fatalf("no calendar: %+v", r)
	}
	f.svc.d.Calendar = failingCalendar{}
	if r := f.fetch(t); !strings.Contains(r.Why, "calendar cannot be read") {
		t.Fatalf("calendar error: %+v", r)
	}
	f.svc.d.Sources = nil
	if r := f.fetch(t); !strings.Contains(r.Why, "not available") {
		t.Fatalf("no sources: %+v", r)
	}
	// One fetch at a time.
	f.svc.d.Sources = f.src
	f.svc.kfetch.running.Store(true)
	if r := f.fetch(t); !strings.Contains(r.Why, "running") {
		t.Fatalf("while running: %+v", r)
	}
	f.svc.kfetch.running.Store(false)
	// A stored switch of a source that is not verified is not read (defence in depth).
	f.svc.termsVerified = domain.SourceTermsVerified
	if err := f.store.Knowledge().PutSourceSettings(f.ctx, domain.SourceSettings{On: map[domain.NoteSource]bool{domain.SourceBLS: true}, UpdatedAt: f.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	f.svc.d.Calendar = testCalendar{}
	f.clock.Advance(day(24, 22, 0).Sub(f.clock.Now()))
	if r := f.fetch(t); !strings.Contains(r.Why, "no source") || len(f.src.Calls()) != 0 {
		t.Fatalf("unverified BLS: %+v %v", r, f.src.Calls())
	}
}

// failingCalendar cannot tell any session.
type failingCalendar struct{}

func (failingCalendar) Session(domain.Market, time.Time) (time.Time, time.Time, bool, error) {
	return time.Time{}, time.Time{}, false, errors.New("calendar down")
}

// TestFetchKnowledgeErrors: a failing source, share or feed is recorded and the rest go on;
// EDGAR without a contact reads nothing; a failing store is the error.
func TestFetchKnowledgeErrors(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "ops@example.com", domain.SourceFed, domain.SourceBLS, domain.SourceFeeds)
	feed, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss")
	if err != nil {
		t.Fatal(err)
	}
	f.src.Err = map[domain.NoteSource]error{domain.SourceFed: errors.New("HTTP 503: sources: the host asked to wait")}
	f.src.FeedErr = map[string]error{"https://ir.example.com/rss": errors.New("not a feed")}
	r := f.fetch(t)
	if len(r.Errors) != 2 || r.Added[domain.SourceBLS] != 1 {
		t.Fatalf("fetch %+v", r)
	}
	st, _ := f.store.Knowledge().SourceSettings(f.ctx)
	if !strings.Contains(st.LastError[domain.SourceFed], "HTTP 503") || st.LastError[domain.SourceBLS] != "" || !strings.Contains(st.LastError[domain.SourceFeeds], "not a feed") {
		t.Fatalf("errors %v", st.LastError)
	}
	fs, _ := f.store.Knowledge().Feeds(f.ctx)
	if len(fs) != 1 || fs[0].ID != feed.ID || fs[0].LastError != "not a feed" || !fs[0].LastFetch.Equal(day(23, 22, 0)) {
		t.Fatalf("feed %+v", fs)
	}
	evs, err := f.store.Events().List(f.ctx, []string{""}, 20)
	if err != nil || !slices.ContainsFunc(evs, func(e domain.Event) bool {
		return e.Kind == "knowledge.fetched" && e.Severity == domain.SeverityWarning
	}) {
		t.Fatalf("events %+v %v", evs, err)
	}

	// EDGAR without a contact: nothing is read, the reason is recorded.
	g := newFetchEnv(t)
	if err := g.store.Knowledge().PutSourceSettings(g.ctx, domain.SourceSettings{On: map[domain.NoteSource]bool{domain.SourceEDGAR: true}, UpdatedAt: g.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	r = g.fetch(t)
	st, _ = g.store.Knowledge().SourceSettings(g.ctx)
	if len(g.src.Calls()) != 0 || !strings.Contains(st.LastError[domain.SourceEDGAR], "contact") || len(r.Errors) != 1 {
		t.Fatalf("no contact: %+v %v %v", r, g.src.Calls(), st.LastError)
	}
	// A failing ticker map or share is the source's error.
	h := newFetchEnv(t)
	h.sources(t, "ops@example.com", domain.SourceEDGAR)
	h.src.Err = map[domain.NoteSource]error{domain.SourceEDGAR: errors.New("HTTP 403")}
	if r := h.fetch(t); len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "ticker map") {
		t.Fatalf("ticker map: %+v", r)
	}
	// The notes store failing is the error.
	h.clock.Advance(KnowledgeFetchEvery)
	h.src.Err = nil
	h.store.NotesErr = errors.New("disk failed")
	if _, err := h.svc.FetchKnowledgeAll(h.ctx); err == nil {
		t.Fatal("a failing store fetched")
	}
}

// TestFetchKnowledgeNoBroker: reading the public sources never calls a broker — none of the
// broker's calls happen in a full fetch, and the fetch's code names no broker, market data,
// LLM or Trading 212 port at all.
func TestFetchKnowledgeNoBroker(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "ops@example.com", keylessSources...)
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss"); err != nil {
		t.Fatal(err)
	}
	opens, closes, cancels := f.b.Opens, f.b.Closes, f.b.Cancels
	if r := f.fetch(t); r.AddedTotal() == 0 {
		t.Fatalf("fetch %+v", r)
	}
	if f.b.Opens != opens || f.b.Closes != closes || f.b.Cancels != cancels || len(f.b.Violations) != 0 {
		t.Fatal("the fetch reached the broker")
	}
	fset := token.NewFileSet()
	for _, name := range []string{"knowledge_fetch.go", "knowledge_sources.go", "knowledge_summary.go"} {
		af, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			// Only the service's ports: s.d.<Port>.
			if d, ok := sel.X.(*ast.SelectorExpr); !ok || d.Sel.Name != "d" {
				return true
			}
			switch sel.Sel.Name {
			case "Broker", "T212", "Market", "LLM", "Researcher", "Holdings", "Watchlists", "Research", "Secrets":
				t.Errorf("%s: %s is used by the knowledge fetch", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}

// TestFetchKnowledgeStopsWhenAMarketOpens (review of R85): the session is checked again
// before each source and each feed; once a watched market is in session the fetch stops,
// keeps what it read and leaves the rest due. The whole fetch has a deadline.
func TestFetchKnowledgeStopsWhenAMarketOpens(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "ops@example.com", domain.SourceFed, domain.SourceBLS, domain.SourceFeeds)
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss"); err != nil {
		t.Fatal(err)
	}
	// The Fed read takes until LSE's open the next morning.
	f.src.OnCall = func(call string) {
		if call == "fed" {
			f.clock.Advance(day(24, 9, 0).Sub(f.clock.Now()))
		}
	}
	r := f.fetch(t)
	if !strings.Contains(r.Stopped, "is in session") || r.Added[domain.SourceFed] != 2 || r.Feeds != 0 {
		t.Fatalf("fetch %+v", r)
	}
	if calls := f.src.Calls(); !slices.Equal(calls, []string{"fed"}) {
		t.Fatalf("calls %v", calls)
	}
	st, _ := f.store.Knowledge().SourceSettings(f.ctx)
	if st.LastFetch[domain.SourceFed].IsZero() || !st.LastFetch[domain.SourceBLS].IsZero() || !st.LastFetch[domain.SourceFeeds].IsZero() {
		t.Fatalf("last reads %v", st.LastFetch)
	}
	if !slices.ContainsFunc(f.store.AuditEntries(), func(e domain.AuditEntry) bool {
		return e.Action == "knowledge.fetch" && strings.Contains(e.Details, "stopped early")
	}) {
		t.Fatal("the stop is not audited")
	}
	// Between two feeds.
	g := newFetchEnv(t)
	g.sources(t, "", domain.SourceFeeds)
	for _, u := range []string{"https://ir.example.com/rss", "https://ir.example.com/rss2"} {
		if _, err := g.svc.AddKnowledgeFeed(g.ctx, g.admin, instNYSE, u); err != nil {
			t.Fatal(err)
		}
	}
	g.src.OnCall = func(string) { g.clock.Advance(day(24, 15, 0).Sub(g.clock.Now())) }
	if r := g.fetch(t); r.Feeds != 1 || r.Stopped == "" || len(g.src.Calls()) != 1 {
		t.Fatalf("feeds %+v %v", r, g.src.Calls())
	}
	// The deadline: a fetch whose context ended stops with its error.
	h := newFetchEnv(t)
	h.sources(t, "", domain.SourceFed)
	if knowledgeFetchTimeout != 20*time.Minute {
		t.Fatalf("timeout %s", knowledgeFetchTimeout)
	}
	ended, cancel := context.WithCancel(h.ctx)
	cancel()
	if _, err := h.svc.FetchKnowledgeAll(ended); err == nil || len(h.src.Calls()) != 0 {
		t.Fatalf("an ended context = %v, calls %v", err, h.src.Calls())
	}
}

// Before an admin saves anything, the verified Federal Reserve source is on by default and is
// read after the close; EDGAR, BLS, feeds and AI summaries are not (R85, owner 2026-12-03).
func TestFetchKnowledgeFedOnByDefault(t *testing.T) {
	f := newFetchEnv(t)
	r := f.fetch(t)
	if len(r.Read) != 1 || r.Read[0] != domain.SourceFed || r.Added[domain.SourceFed] == 0 {
		t.Fatalf("default fetch %+v", r)
	}
	for _, c := range f.src.Calls() {
		if c != "fed" {
			t.Fatalf("a source other than the Fed was read by default: %v", f.src.Calls())
		}
	}
}

// TestFetchKnowledgeFeedForAllShares (R117): a feed for all shares is read like a share's,
// and its items are stored as market-wide feed notes: never an event release.
func TestFetchKnowledgeFeedForAllShares(t *testing.T) {
	f := newFetchEnv(t)
	f.sources(t, "", domain.SourceFeeds)
	// the fake serves its items at the IR address; here that address is a feed for all shares
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, "https://ir.example.com/rss"); err != nil {
		t.Fatal(err)
	}
	r := f.fetch(t)
	if len(r.Errors) != 0 || r.Feeds != 1 || r.Added[domain.SourceFeeds] != 1 {
		t.Fatalf("fetch %+v", r)
	}
	ns := f.notes(t)
	if len(ns) != 1 || ns[0].Instrument != 0 || ns[0].Kind != domain.NoteFeedItem || ns[0].IsEventRelease() {
		t.Fatalf("notes %+v", ns)
	}
}
