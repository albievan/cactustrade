package app

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// testFinnhubKey is a made-up key: never a real one.
const testFinnhubKey = "testkey0000000000000"

func strp(s string) *string { return &s }

// TestSetFinnhub (R119): the key is write-only and needs a web session and the secrets
// permission; the switch is refused without a key; removing the key switches the source off
// and deletes its notes; the key is never in the audit, events or the view.
func TestSetFinnhub(t *testing.T) {
	f := newFetchEnv(t)
	v, err := f.svc.FinnhubSetupView(f.ctx, f.admin)
	if err != nil || v.KeySet || v.On || !slices.Equal(v.Categories, []string{"general"}) || !v.Company {
		t.Fatalf("default view %+v %v", v, err)
	}
	if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceFinnhub: true}, "", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("switched on without a key: %v", err)
	}
	for name, tc := range map[string]struct {
		set domain.FinnhubSettings
		key *string
	}{
		"category": {domain.FinnhubSettings{Categories: []string{"sports"}}, nil},
		"key":      {domain.FinnhubSettings{}, strp("abc\r\nX-Evil: 1")},
		"long key": {domain.FinnhubSettings{}, strp(strings.Repeat("a", domain.MaxFinnhubKey+1))},
	} {
		if _, err := f.svc.SetFinnhub(f.ctx, f.admin, tc.set, tc.key); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	v, err = f.svc.SetFinnhub(f.ctx, f.admin, domain.FinnhubSettings{Categories: []string{"merger", "general", "merger"}, Company: true}, strp(" "+testFinnhubKey+"\n"))
	if err != nil || !v.KeySet || !slices.Equal(v.Categories, []string{"general", "merger"}) {
		t.Fatalf("set %+v %v", v, err)
	}
	if k, err := f.svc.d.Secrets.Get(f.ctx, domain.CredFinnhubKey); err != nil || k != testFinnhubKey {
		t.Fatalf("stored key %q %v", k, err)
	}
	sv, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceFinnhub: true, domain.SourceFed: true}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sv.Sources {
		if s.Source == domain.SourceFinnhub && (!s.On || !s.CanEnable) {
			t.Fatalf("finnhub %+v", s)
		}
	}
	// Settings without the key leave the key as it is.
	if v, err = f.svc.SetFinnhub(f.ctx, f.admin, domain.FinnhubSettings{Categories: []string{"crypto"}}, nil); err != nil || !v.KeySet || v.Company || !v.On {
		t.Fatalf("settings only %+v %v", v, err)
	}
	// Removing the key: off, notes deleted, other sources kept.
	fh, _ := domain.NewNote("fh-1", domain.SourceFinnhub, 0, domain.SourceItem{Kind: domain.NoteFeedItem, Title: "Market news", URL: "https://news.example.com/a", PublishedAt: day(23, 20, 0)}, day(23, 21, 0))
	if _, err := f.store.Knowledge().AddNote(f.ctx, fh); err != nil {
		t.Fatal(err)
	}
	v, err = f.svc.SetFinnhub(f.ctx, f.admin, domain.FinnhubSettings{Categories: []string{"crypto"}}, strp(""))
	if err != nil || v.KeySet || v.On {
		t.Fatalf("removed %+v %v", v, err)
	}
	if ns, _ := f.store.Knowledge().Notes(f.ctx, ports.NoteFilter{Limit: 10}); slices.ContainsFunc(ns, func(n domain.KnowledgeNote) bool { return n.Source == domain.SourceFinnhub }) {
		t.Fatal("a Finnhub note was kept")
	}
	if st, _ := f.store.Knowledge().SourceSettings(f.ctx); !st.Enabled(domain.SourceFed) {
		t.Fatal("removing the key switched the Fed off")
	}
	// Who may: an operator cannot see it; an API key cannot change it.
	if _, err := f.svc.FinnhubSetupView(f.ctx, f.user(t, "operator", domain.RoleOperator)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator: %v", err)
	}
	key := f.admin
	key.Via = ViaAPIKey
	if _, err := f.svc.SetFinnhub(f.ctx, key, domain.FinnhubSettings{}, strp(testFinnhubKey)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("API key: %v", err)
	}
	// Audited and announced, never with the key.
	var set, removed bool
	for _, e := range f.store.AuditEntries() {
		if strings.Contains(e.Details, testFinnhubKey) {
			t.Fatalf("the key is in the audit: %+v", e)
		}
		set = set || (e.Action == "knowledge.finnhub" && strings.Contains(e.Details, "API key set"))
		removed = removed || (e.Action == "knowledge.finnhub" && strings.Contains(e.Details, "1 Finnhub notes deleted"))
	}
	if !set || !removed {
		t.Fatalf("audit set %v removed %v", set, removed)
	}
	evs, err := f.store.Events().List(f.ctx, []string{f.a.ID}, 500) // system-wide events are listed for every account
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if strings.Contains(e.Title+e.Detail, testFinnhubKey) {
			t.Fatalf("the key is in an event: %+v", e)
		}
	}
}

// TestFetchFinnhub (R119): no key = nothing read; with a key the chosen categories as
// market-wide notes and the US shares' company news as their own notes, never an event day,
// from three days back the first time and the previous read minus a day after.
func TestFetchFinnhub(t *testing.T) {
	f := newFetchEnv(t)
	f.src.FinnhubNews = map[string][]domain.SourceItem{"general": {
		{Kind: domain.NoteFeedItem, Title: "Stocks rise", URL: "https://news.example.com/a", PublishedAt: day(23, 20, 0)},
	}}
	f.src.FinnhubCompany = map[string][]domain.SourceItem{"AAPL": {
		{Kind: domain.NoteFeedItem, Title: "Apple ships", URL: "https://news.example.com/b", PublishedAt: day(23, 19, 0)},
	}}
	// Switched on with a key, then the key goes missing: the read says so.
	if _, err := f.svc.SetFinnhub(f.ctx, f.admin, domain.DefaultFinnhubSettings(), strp(testFinnhubKey)); err != nil {
		t.Fatal(err)
	}
	f.sources(t, "", domain.SourceFinnhub)
	if err := f.svc.d.Secrets.Delete(f.ctx, domain.CredFinnhubKey); err != nil {
		t.Fatal(err)
	}
	r := f.fetch(t)
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "API key is not set") || len(f.src.Calls()) != 0 {
		t.Fatalf("no key: %+v %v", r, f.src.Calls())
	}
	if err := f.svc.d.Secrets.Put(f.ctx, domain.CredFinnhubKey, testFinnhubKey); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(KnowledgeFetchEvery)
	r = f.fetch(t)
	if len(r.Errors) != 0 || r.Added[domain.SourceFinnhub] != 2 {
		t.Fatalf("fetch %+v", r)
	}
	// AAPL (NYSE) only: the LSE share has no Finnhub company news. From: the keyless read minus a day.
	if calls := f.src.Calls(); !slices.Equal(calls, []string{"finnhub news general", "finnhub company AAPL 2026-11-22 2026-11-24"}) {
		t.Fatalf("calls %v", calls)
	}
	for _, k := range f.src.FinnhubKeys {
		if k != testFinnhubKey {
			t.Fatalf("key %q", k)
		}
	}
	for _, n := range f.notes(t) {
		if n.Source != domain.SourceFinnhub || n.Kind != domain.NoteFeedItem || n.IsEventRelease() {
			t.Fatalf("note %+v", n)
		}
		if (n.Title == "Stocks rise") != (n.Instrument == 0) || (n.Title == "Apple ships") != (n.Instrument == instNYSE) {
			t.Fatalf("note %q of %d", n.Title, n.Instrument)
		}
	}
	// The next read goes back to the previous one minus a day; company news off = market news only.
	if _, err := f.svc.SetFinnhub(f.ctx, f.admin, domain.FinnhubSettings{Categories: []string{"general"}, Company: true}, nil); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(KnowledgeFetchEvery)
	f.fetch(t)
	if calls := f.src.Calls(); calls[len(calls)-1] != "finnhub company AAPL 2026-11-23 2026-11-24" {
		t.Fatalf("second read %v", calls)
	}
	if _, err := f.svc.SetFinnhub(f.ctx, f.admin, domain.FinnhubSettings{Categories: []string{"general"}}, nil); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(16 * time.Hour) // Tuesday 22:00 UTC: every test market closed again
	n := len(f.src.Calls())
	f.fetch(t)
	if calls := f.src.Calls(); len(calls) != n+1 || calls[n] != "finnhub news general" {
		t.Fatalf("company news off %v", calls[n:])
	}
	// A failing call is recorded and the rest goes on.
	f.src.Err = map[domain.NoteSource]error{domain.SourceFinnhub: errors.New("HTTP 429")}
	f.clock.Advance(KnowledgeFetchEvery) // Wednesday 02:00 UTC
	if r := f.fetch(t); len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "finnhub general news") {
		t.Fatalf("failing %+v", r)
	}
}

// TestLearningHubNeverUploadsNotes (R119): Finnhub's data and anything derived from it are
// never redistributed. The learning hub, the one upload, reads no note of any source.
func TestLearningHubNeverUploadsNotes(t *testing.T) {
	files, err := filepath.Glob("learning_hub*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("files %v %v", files, err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if x.Name == "KnowledgeNote" || x.Name == "SourceFinnhub" || x.Name == "NoteFilter" {
					t.Errorf("%s: %s uses %s: notes must never reach the learning hub", f, fset.Position(x.Pos()), x.Name)
				}
			case *ast.SelectorExpr:
				if x.Sel.Name == "Notes" || x.Sel.Name == "Note" {
					t.Errorf("%s: %s reads notes: they must never reach the learning hub", f, fset.Position(x.Pos()))
				}
			}
			return true
		})
	}
}
