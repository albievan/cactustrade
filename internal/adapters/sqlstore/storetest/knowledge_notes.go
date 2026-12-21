package storetest

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runKnowledgeNotes covers the notes from public sources, the IR feeds and the sources'
// settings (PLAN 85.11, migrations 00030–00032), on SQLite (make test) and MariaDB (make
// test-int).
func runKnowledgeNotes(t *testing.T, s ports.Store, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	k := s.Knowledge()
	note := func(id string, src domain.NoteSource, kind domain.NoteKind, inst domain.InstrumentID, title string, pub time.Time, codes ...string) domain.KnowledgeNote {
		t.Helper()
		n, err := domain.NewNote(id, src, inst, domain.SourceItem{
			Kind: kind, Title: title, URL: "https://www.sec.gov/Archives/edgar/data/320193/" + id, Codes: codes, PublishedAt: pub,
		}, t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("knowledge_notes", func(t *testing.T) {
		full := note("kn-1", domain.SourceEDGAR, domain.NoteFiling, 1001, "8-K: 2.02 results of operations", t0, domain.Form8K, "2.02", "9.01")
		full.Summary, full.SummaryModel = "a summary", "model-x"
		added, err := k.AddNote(ctx, full)
		if err != nil || !added {
			t.Fatalf("AddNote = %v %v", added, err)
		}
		// The same content again (another id, another fetch) is not stored twice.
		dup := full
		dup.ID, dup.FetchedAt = "kn-dup", t0.Add(48*time.Hour)
		if added, err := k.AddNote(ctx, dup); err != nil || added {
			t.Fatalf("duplicate AddNote = %v %v", added, err)
		}
		// Another note with a taken id is a conflict.
		clash := note("kn-1", domain.SourceFed, domain.NoteRelease, 0, "FOMC statement", t0, domain.CodeFOMC)
		if _, err := k.AddNote(ctx, clash); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("id clash = %v", err)
		}
		if _, err := k.AddNote(ctx, domain.KnowledgeNote{ID: "bad"}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("invalid note = %v", err)
		}
		inst := domain.InstrumentID(1001)
		got, err := k.Notes(ctx, ports.NoteFilter{Instrument: &inst, Limit: 10})
		if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], full) {
			t.Fatalf("Notes = %+v %v\nwant %+v", got, err, full)
		}
		// Unicode and markup round-trip as text; an empty summary is NULL and reads back "".
		odd := note("kn-2", domain.SourceFeeds, domain.NoteFeedItem, 1001, "Ünïcödé <b>bold</b> & “quotes” "+strings.Repeat("x", 300), t0.Add(time.Hour))
		if _, err := k.AddNote(ctx, odd); err != nil {
			t.Fatal(err)
		}
		for _, n := range []domain.KnowledgeNote{
			note("kn-3", domain.SourceFed, domain.NoteRelease, 0, "FOMC statement", t0.Add(2*time.Hour), domain.CodeFOMC),
			note("kn-4", domain.SourceBLS, domain.NoteRelease, 0, "Consumer Price Index", t0.Add(2*time.Hour), domain.CodeCPI),
			note("kn-5", domain.SourceEDGAR, domain.NoteFiling, 1002, "10-Q filed", t0.Add(-time.Hour), "10-Q"),
			note("kn-6", domain.SourceEDGAR, domain.NoteFiling, 1001, "10-K filed", t0.Add(-500*24*time.Hour), "10-K"),
		} {
			if _, err := k.AddNote(ctx, n); err != nil {
				t.Fatal(err)
			}
		}
		ids := func(ns []domain.KnowledgeNote) string {
			out := make([]string, 0, len(ns))
			for _, n := range ns {
				out = append(out, n.ID)
			}
			return strings.Join(out, ",")
		}
		zero := domain.InstrumentID(0)
		for _, c := range []struct {
			name string
			f    ports.NoteFilter
			want string
		}{
			{"all", ports.NoteFilter{Limit: 10}, "kn-4,kn-3,kn-2,kn-1,kn-5,kn-6"},
			{"limit", ports.NoteFilter{Limit: 2}, "kn-4,kn-3"},
			{"market-wide", ports.NoteFilter{Instrument: &zero, Limit: 10}, "kn-4,kn-3"},
			{"share", ports.NoteFilter{Instrument: &inst, Limit: 10}, "kn-2,kn-1,kn-6"},
			{"window", ports.NoteFilter{From: t0, To: t0.Add(time.Hour), Limit: 10}, "kn-2,kn-1"},
			{"keyset tie", ports.NoteFilter{Before: t0.Add(2 * time.Hour), BeforeID: "kn-4", Limit: 10}, "kn-3,kn-2,kn-1,kn-5,kn-6"},
			{"keyset", ports.NoteFilter{Before: t0.Add(2 * time.Hour), Limit: 10}, "kn-2,kn-1,kn-5,kn-6"},
			{"zero limit", ports.NoteFilter{}, ""},
			{"one kind", ports.NoteFilter{Kinds: []domain.NoteKind{domain.NoteFeedItem}, Limit: 10}, "kn-2"},
			{"two kinds", ports.NoteFilter{Kinds: []domain.NoteKind{domain.NoteRelease, domain.NoteFeedItem}, Limit: 10}, "kn-4,kn-3,kn-2"},
			{"three kinds and a share", ports.NoteFilter{Instrument: &inst, Kinds: []domain.NoteKind{domain.NoteRelease, domain.NoteFiling, domain.NoteFeedItem}, Limit: 10}, "kn-2,kn-1,kn-6"},
		} {
			got, err := k.Notes(ctx, c.f)
			if err != nil || ids(got) != c.want {
				t.Errorf("%s: %s %v, want %s", c.name, ids(got), err, c.want)
			}
		}
		// Concurrent adds of one content store it once.
		race := note("kn-race-0", domain.SourceFeeds, domain.NoteFeedItem, 1003, "race", t0)
		var wg sync.WaitGroup
		var mu sync.Mutex
		stored := 0
		for i := range 4 {
			wg.Go(func() {
				n := race
				n.ID = "kn-race-" + strconv.Itoa(i+1)
				if ok, err := k.AddNote(ctx, n); err == nil && ok {
					mu.Lock()
					stored++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		r3 := domain.InstrumentID(1003)
		if got, _ := k.Notes(ctx, ports.NoteFilter{Instrument: &r3, Limit: 10}); stored != 1 || len(got) != 1 {
			t.Fatalf("concurrent adds stored %d (rows %d)", stored, len(got))
		}
		// The AI summary (85.12): stored and replaced; NULL until then; invalid or unknown refused.
		if err := k.SetNoteSummary(ctx, "kn-2", "A feed item about quarterly results.", "model-y"); err != nil {
			t.Fatal(err)
		}
		if err := k.SetNoteSummary(ctx, "kn-2", "A feed item about quarterly results.", "model-y"); err != nil { // unchanged values
			t.Fatal(err)
		}
		if err := k.SetNoteSummary(ctx, "nope", "text", "m"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown note summary = %v", err)
		}
		for _, bad := range []string{"", "two\nlines", strings.Repeat("s", domain.MaxNoteSummary+1)} {
			if err := k.SetNoteSummary(ctx, "kn-2", bad, "m"); !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("summary %q = %v", bad, err)
			}
		}
		if got, _ := k.Notes(ctx, ports.NoteFilter{Instrument: &inst, Limit: 10}); len(got) < 2 ||
			got[0].ID != "kn-2" || got[0].Summary != "A feed item about quarterly results." || got[0].SummaryModel != "model-y" || got[1].Summary != "a summary" {
			t.Fatalf("summaries = %+v", got)
		}
		// Purge: older than 400 days goes.
		n, err := k.PurgeNotes(ctx, t0.Add(-domain.NoteRetention))
		if err != nil || n != 1 {
			t.Fatalf("PurgeNotes = %d %v", n, err)
		}
		if got, _ := k.Notes(ctx, ports.NoteFilter{Instrument: &inst, Limit: 10}); ids(got) != "kn-2,kn-1" {
			t.Fatalf("after the purge: %s", ids(got))
		}
		// R119: every note of one source goes, the others stay.
		fh, err := domain.NewNote("kn-fh", domain.SourceFinnhub, inst, domain.SourceItem{Kind: domain.NoteFeedItem, Title: "Finnhub item", URL: "https://news.example.com/x", PublishedAt: t0}, t0)
		if err != nil {
			t.Fatal(err)
		}
		if added, err := k.AddNote(ctx, fh); err != nil || !added {
			t.Fatalf("finnhub note = %v %v", added, err)
		}
		if n, err := k.DeleteNotesOfSource(ctx, domain.SourceFinnhub); err != nil || n != 1 {
			t.Fatalf("DeleteNotesOfSource = %d %v", n, err)
		}
		if got, _ := k.Notes(ctx, ports.NoteFilter{Instrument: &inst, Limit: 10}); ids(got) != "kn-2,kn-1" {
			t.Fatalf("after deleting Finnhub's notes: %s", ids(got))
		}
	})

	t.Run("knowledge_feeds", func(t *testing.T) {
		f := domain.KnowledgeFeed{ID: "kf-1", Instrument: 1001, URL: "https://ir.example.com/rss", AddedBy: "u1", AddedAt: t0, Enabled: true}
		if err := k.AddFeed(ctx, f); err != nil {
			t.Fatal(err)
		}
		again := f
		again.ID = "kf-2"
		if err := k.AddFeed(ctx, again); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("same address twice = %v", err)
		}
		if err := k.AddFeed(ctx, f); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("same id twice = %v", err)
		}
		bad := f
		bad.ID, bad.URL = "kf-3", "https://10.0.0.1/rss"
		if err := k.AddFeed(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("private address = %v", err)
		}
		other := domain.KnowledgeFeed{ID: "kf-4", Instrument: 1000, URL: "https://ir.example.org/atom", AddedBy: "u1", AddedAt: t0}
		if err := k.AddFeed(ctx, other); err != nil {
			t.Fatal(err)
		}
		got, err := k.Feeds(ctx)
		if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0], other) || !reflect.DeepEqual(got[1], f) {
			t.Fatalf("Feeds = %+v %v", got, err)
		}
		if err := k.FeedFetched(ctx, "kf-1", t0.Add(time.Hour), "HTTP 404 "+strings.Repeat("e", 400)); err != nil {
			t.Fatal(err)
		}
		if err := k.FeedFetched(ctx, "kf-1", t0.Add(time.Hour), "HTTP 404 "+strings.Repeat("e", 400)); err != nil { // unchanged values
			t.Fatal(err)
		}
		got, _ = k.Feeds(ctx)
		if !got[1].LastFetch.Equal(t0.Add(time.Hour)) || len(got[1].LastError) > domain.MaxFeedError || !strings.HasPrefix(got[1].LastError, "HTTP 404") {
			t.Fatalf("after a fetch: %+v", got[1])
		}
		if err := k.FeedFetched(ctx, "nope", t0, ""); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown feed fetched = %v", err)
		}
		if err := k.DeleteFeed(ctx, "kf-4"); err != nil {
			t.Fatal(err)
		}
		if err := k.DeleteFeed(ctx, "kf-4"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("delete twice = %v", err)
		}
		if got, _ := k.Feeds(ctx); len(got) != 1 || got[0].ID != "kf-1" {
			t.Fatalf("after the delete: %+v", got)
		}
	})

	t.Run("knowledge_source_settings", func(t *testing.T) {
		st, err := k.SourceSettings(ctx)
		if err != nil || st.Contact != "" || len(st.On) != 0 || st.Summaries || !st.UpdatedAt.IsZero() {
			t.Fatalf("empty settings = %+v %v", st, err)
		}
		put := domain.SourceSettings{
			On: map[domain.NoteSource]bool{domain.SourceFed: true, domain.SourceFeeds: true, "web": true}, Contact: "ops@example.com",
			Summaries: true, UpdatedAt: t0, UpdatedBy: "u1",
		}
		if err := k.PutSourceSettings(ctx, put); err != nil {
			t.Fatal(err)
		}
		if err := k.PutSourceSettings(ctx, put); err != nil { // unchanged
			t.Fatal(err)
		}
		st, err = k.SourceSettings(ctx)
		if err != nil || st.Contact != "ops@example.com" || !st.Summaries || !st.UpdatedAt.Equal(t0) || st.UpdatedBy != "u1" {
			t.Fatalf("settings = %+v %v", st, err)
		}
		want := map[domain.NoteSource]bool{domain.SourceEDGAR: false, domain.SourceFed: true, domain.SourceBLS: false, domain.SourceFeeds: true, domain.SourceFinnhub: false}
		if !reflect.DeepEqual(st.On, want) {
			t.Fatalf("switches = %v", st.On)
		}
		if err := k.SourceFetched(ctx, domain.SourceFed, t0.Add(time.Hour), "HTTP 503"); err != nil {
			t.Fatal(err)
		}
		if err := k.SourceFetched(ctx, domain.SourceFed, t0.Add(2*time.Hour), ""); err != nil {
			t.Fatal(err)
		}
		if err := k.SourceFetched(ctx, "web", t0, ""); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("unknown source = %v", err)
		}
		st, _ = k.SourceSettings(ctx)
		if !st.LastFetch[domain.SourceFed].Equal(t0.Add(2*time.Hour)) || st.LastError[domain.SourceFed] != "" || !st.UpdatedAt.Equal(t0) {
			t.Fatalf("after a fetch: %+v", st)
		}
		if err := k.PutSourceSettings(ctx, domain.SourceSettings{Contact: "not a contact", UpdatedAt: t0}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("bad contact = %v", err)
		}
		if err := k.PutSourceSettings(ctx, domain.SourceSettings{Contact: "ops@example.com"}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("no time = %v", err)
		}
		off := domain.SourceSettings{On: map[domain.NoteSource]bool{}, Contact: "", UpdatedAt: t0.Add(time.Minute), UpdatedBy: "u2"}
		if err := k.PutSourceSettings(ctx, off); err != nil {
			t.Fatal(err)
		}
		st, _ = k.SourceSettings(ctx)
		if st.Contact != "" || st.On[domain.SourceFed] || st.Summaries || st.UpdatedBy != "u2" {
			t.Fatalf("switched off: %+v", st)
		}
	})
}

// fillNotes writes a note, a feed and a source setting (what a data reset keeps).
func fillNotes(t *testing.T, s ports.Store, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	k := s.Knowledge()
	n, err := domain.NewNote("kn-reset", domain.SourceFed, 0, domain.SourceItem{
		Kind: domain.NoteRelease, Title: "Reset release", URL: "https://www.federalreserve.gov/reset", Codes: []string{domain.CodeMonetary},
	}, t0)
	mustDo(t, "note", err)
	_, err = k.AddNote(ctx, n)
	mustDo(t, "note", err)
	mustDo(t, "feed", k.AddFeed(ctx, domain.KnowledgeFeed{ID: "kf-reset", Instrument: 1001, URL: "https://ir.example.net/rss", AddedAt: t0}))
	mustDo(t, "source settings", k.SourceFetched(ctx, domain.SourceFeeds, t0, ""))
}
