package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// note stores a public note published at at.
func (x *execEnv) note(t *testing.T, id string, src domain.NoteSource, kind domain.NoteKind, inst domain.InstrumentID, at time.Time, codes ...string) {
	t.Helper()
	n, err := domain.NewNote(id, src, inst, domain.SourceItem{Kind: kind, Title: "note " + id, URL: "https://www.sec.gov/" + id, Codes: codes, PublishedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.store.Knowledge().AddNote(x.ctx, n); err != nil {
		t.Fatal(err)
	}
}

// TestLearningEventDays (D82): in apply mode a market-wide release (FOMC, CPI, jobs) or an 8-K
// of the share within the session (24 hours before its close up to the close) shrinks the
// entry to 75 % / 50 %; an event never enlarges and cancels an enlargement; anything else
// changes nothing.
func TestLearningEventDays(t *testing.T) {
	// The tick is at 15:00 on 23 November; NYSE closes at 21:00: the window is
	// (22 Nov 21:00, 23 Nov 21:00].
	tests := []struct {
		name  string
		rec   domain.TrackRecord
		notes func(t *testing.T, ae *agentEnv)
		want  domain.Cents
		why   string
	}{
		{name: "no note", want: 2_000_00},
		{name: "CPI this morning", notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "cpi", domain.SourceBLS, domain.NoteRelease, 0, day(23, 13, 30), domain.CodeCPI)
		}, want: 1_500_00, why: "a market-wide release"},
		{name: "FOMC later today (scheduled)", notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "fomc", domain.SourceFed, domain.NoteRelease, 0, day(23, 19, 0), domain.CodeFOMC)
		}, want: 1_500_00, why: "a market-wide release"},
		{name: "an 8-K of the share after yesterday's close", notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "8k", domain.SourceEDGAR, domain.NoteFiling, instNYSE, day(22, 21, 30), domain.Form8K, "2.02")
		}, want: 1_000_00, why: "an 8-K of AAPL"},
		{name: "both", notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "cpi", domain.SourceBLS, domain.NoteRelease, 0, day(23, 13, 30), domain.CodeCPI)
			ae.note(t, "8k", domain.SourceEDGAR, domain.NoteFiling, instNYSE, day(23, 12, 0), domain.Form8K)
		}, want: 1_000_00, why: "a market-wide release (FOMC, CPI or jobs) and an 8-K of AAPL"},
		{name: "an event cancels an enlargement", rec: recEnlarge, notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "jobs", domain.SourceBLS, domain.NoteRelease, 0, day(23, 13, 30), domain.CodeJobs)
		}, want: 1_500_00, why: "a market-wide release"},
		{name: "an event and a shrinking record: the smaller", rec: recShrink, notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "8k", domain.SourceEDGAR, domain.NoteFiling, instNYSE, day(23, 12, 0), domain.Form8K)
		}, want: 1_000_00, why: "an 8-K"},
		{name: "not events", notes: func(t *testing.T, ae *agentEnv) {
			ae.note(t, "old", domain.SourceBLS, domain.NoteRelease, 0, day(22, 21, 0), domain.CodeCPI)           // before the window
			ae.note(t, "next", domain.SourceBLS, domain.NoteRelease, 0, day(24, 13, 30), domain.CodeCPI)         // tomorrow
			ae.note(t, "minutes", domain.SourceFed, domain.NoteRelease, 0, day(23, 13, 0), domain.CodeMonetary)  // not FOMC/CPI/jobs
			ae.note(t, "other", domain.SourceEDGAR, domain.NoteFiling, instMSFT, day(23, 12, 0), domain.Form8K)  // another share
			ae.note(t, "10q", domain.SourceEDGAR, domain.NoteFiling, instNYSE, day(23, 12, 0), "10-Q")           // not an 8-K
			ae.note(t, "feed", domain.SourceFeeds, domain.NoteFeedItem, instNYSE, day(23, 12, 0), domain.Form8K) // a feed item
		}, want: 2_000_00},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var recs []domain.TrackRecord
			if tt.rec.Key != "" {
				recs = append(recs, tt.rec)
			}
			ae := learnAgent(t, domain.LearnApply, recs...)
			if tt.notes != nil {
				tt.notes(t, ae)
			}
			tr := ae.tick(t)
			if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != tt.want {
				t.Fatalf("intents %+v, want $%s (trace %+v)", ae.b.Intents, tt.want, tr)
			}
			c, ok := stepOf(tr.Instruments[0], StepRecord)
			if !ok || !c.Pass || (tt.why != "") != strings.Contains(c.Detail, "event day: ") || !strings.Contains(c.Detail, tt.why) {
				t.Fatalf("record step %+v", c)
			}
			ae.checkIntents(t)
		})
	}
}

// TestLearningEventDayObserve: observe only says what the event day would do.
func TestLearningEventDayObserve(t *testing.T) {
	ae := learnAgent(t, domain.LearnObserve)
	ae.note(t, "fomc", domain.SourceFed, domain.NoteRelease, 0, day(23, 14, 0), domain.CodeFOMC)
	tr := ae.tick(t)
	if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != 2_000_00 {
		t.Fatalf("intents %+v", ae.b.Intents)
	}
	c, _ := stepOf(tr.Instruments[0], StepRecord)
	if !strings.Contains(c.Detail, "observe: would shrink $2000.00 to $1500.00") || !strings.Contains(c.Detail, "event day: a market-wide release") {
		t.Fatalf("record step %+v", c)
	}
}

// TestLearningNotesUnreadable (D78): unreadable notes in apply mode mean no entry this tick;
// observe enters unchanged; off reads no note.
func TestLearningNotesUnreadable(t *testing.T) {
	for _, tt := range []struct {
		mode   domain.LearnMode
		enters bool
	}{{domain.LearnApply, false}, {domain.LearnObserve, true}, {domain.LearnOff, true}} {
		t.Run(string(tt.mode), func(t *testing.T) {
			ae := learnAgent(t, tt.mode, recEnlarge)
			ae.store.NotesErr = errors.New("disk failed")
			tr := ae.tick(t)
			if tt.enters {
				if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != 2_000_00 {
					t.Fatalf("intents %+v trace %+v", ae.b.Intents, tr)
				}
				return
			}
			if ae.b.Opens != 0 || !strings.Contains(tr.Skipped, "notes") {
				t.Fatalf("trace %+v opens %d", tr, ae.b.Opens)
			}
		})
	}
}

// TestEventWindowIgnoresFeedItems (review of R85): 6 000 feed items in the window are not
// read for the event day, so they neither fill it nor block entries; a release still counts.
func TestEventWindowIgnoresFeedItems(t *testing.T) {
	ae := learnAgent(t, domain.LearnApply)
	for i := range 6_000 {
		n, err := domain.NewNote(fmt.Sprintf("feed-%d", i), domain.SourceFeeds, instNYSE, domain.SourceItem{
			Kind: domain.NoteFeedItem, Title: fmt.Sprintf("item %d", i), URL: "https://ir.example.com/" + strconv.Itoa(i), PublishedAt: day(23, 12, 0),
		}, day(23, 12, 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ae.store.Knowledge().AddNote(ae.ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	ae.note(t, "cpi", domain.SourceBLS, domain.NoteRelease, 0, day(23, 13, 30), domain.CodeCPI)
	tr := ae.tick(t)
	if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != 1_500_00 {
		t.Fatalf("intents %+v trace %+v", ae.b.Intents, tr)
	}
}

// TestEventWindowWithoutCalendar: without a calendar the window is the last 24 hours.
func TestEventWindowWithoutCalendar(t *testing.T) {
	x := newExecEnv(t)
	x.svc.d.Calendar = failingCalendar{}
	x.note(t, "cpi", domain.SourceBLS, domain.NoteRelease, 0, x.clock.Now().Add(-time.Hour), domain.CodeCPI)
	ns, wins, err := x.svc.readEventNotes(x.ctx)
	if err != nil || len(ns) != 1 {
		t.Fatalf("notes %+v %v", ns, err)
	}
	w := wins[domain.MarketNYSE]
	if !w.to.Equal(x.clock.Now()) || !w.from.Equal(x.clock.Now().Add(-24*time.Hour)) {
		t.Fatalf("window %+v", w)
	}
}

// TestEventDayFOMCTable (D82): the scheduled FOMC decision in the session's window makes an
// event day from the dated table, without any note; with a release note too, both are named.
func TestEventDayFOMCTable(t *testing.T) {
	in := domain.Instrument{ID: instNYSE, Symbol: "AAPL", Market: domain.MarketNYSE}
	close9 := time.Date(2026, 12, 9, 21, 0, 0, 0, time.UTC)
	cpi, err := domain.NewNote("cpi", domain.SourceBLS, 0, domain.SourceItem{Kind: domain.NoteRelease, Title: "CPI", URL: "https://www.bls.gov/x", Codes: []string{domain.CodeCPI}, PublishedAt: close9.Add(-7 * time.Hour)}, close9)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		window eventWindow
		notes  []domain.KnowledgeNote
		want   domain.BasisPoints
		why    string
	}{
		{"the decision day", eventWindow{close9.Add(-24 * time.Hour), close9}, nil, domain.EventReleaseFactorBp, "a scheduled FOMC decision"},
		{"the decision day and CPI", eventWindow{close9.Add(-24 * time.Hour), close9}, []domain.KnowledgeNote{cpi}, domain.EventReleaseFactorBp, "a scheduled FOMC decision and a market-wide release"},
		{"the day after", eventWindow{close9, close9.Add(24 * time.Hour)}, nil, domain.FullSize, ""},
	}
	for _, tt := range tests {
		lt := learnTick{notes: tt.notes, windows: map[domain.Market]eventWindow{domain.MarketNYSE: tt.window}}
		f, why := lt.eventDay(in)
		if f != tt.want || why != tt.why {
			t.Errorf("%s: %d %q, want %d %q", tt.name, f, why, tt.want, tt.why)
		}
	}
}
