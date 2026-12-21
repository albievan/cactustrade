package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

func TestKnowledgeNotesView(t *testing.T) {
	f := newFetchEnv(t)
	f.note(t, "n1", domain.SourceEDGAR, domain.NoteFiling, instNYSE, day(23, 12, 0), domain.Form8K)
	f.note(t, "n2", domain.SourceFed, domain.NoteRelease, 0, day(23, 13, 0), domain.CodeFOMC)
	f.note(t, "n3", domain.SourceEDGAR, domain.NoteFiling, instLSE, day(23, 14, 0), "10-Q")
	all, err := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, nil, time.Time{}, "", 0)
	if err != nil || len(all) != 3 || all[0].ID != "n3" || all[0].Symbol != "BARC.L" || all[0].Host != "www.sec.gov" || all[1].Symbol != "" {
		t.Fatalf("all = %+v %v", all, err)
	}
	zero, aapl := domain.InstrumentID(0), instNYSE
	if got, _ := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, &zero, time.Time{}, "", 0); len(got) != 1 || got[0].ID != "n2" {
		t.Fatalf("market-wide = %+v", got)
	}
	if got, _ := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, &aapl, time.Time{}, "", 0); len(got) != 1 || got[0].Symbol != "AAPL" {
		t.Fatalf("AAPL = %+v", got)
	}
	if got, _ := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, nil, all[0].PublishedAt, all[0].ID, 1); len(got) != 1 || got[0].ID != "n2" {
		t.Fatalf("next page = %+v", got)
	}
	neg := domain.InstrumentID(-1)
	for name, call := range map[string]func() error{
		"limit": func() error {
			_, err := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, nil, time.Time{}, "", 201)
			return err
		},
		"beforeId": func() error {
			_, err := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, nil, time.Time{}, "x", 0)
			return err
		},
		"negative": func() error {
			_, err := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, &neg, time.Time{}, "", 0)
			return err
		},
		"no access": func() error {
			_, err := f.svc.KnowledgeNotes(f.ctx, f.user(t, "stranger", domain.RoleViewer), f.a.ID, nil, time.Time{}, "", 0)
			return err
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	f.store.NotesErr = errors.New("disk failed")
	if _, err := f.svc.KnowledgeNotes(f.ctx, f.admin, f.a.ID, nil, time.Time{}, "", 0); err == nil {
		t.Fatal("a failing store listed")
	}
}

func TestKnowledgeSourcesAdmin(t *testing.T) {
	f := newFetchEnv(t)
	f.svc.termsVerified = domain.SourceTermsVerified // the real verification state
	v, err := f.svc.KnowledgeSources(f.ctx, f.admin)
	if err != nil || len(v.Sources) != len(domain.NoteSources) || v.UserAgent != "cactusTrade/0.1.0" {
		t.Fatalf("view %+v %v", v, err)
	}
	for _, s := range v.Sources {
		_, ok := domain.SourceTermsVerified(s.Source)
		ok = ok && s.Source != domain.SourceFinnhub // R119: not without its API key
		if s.CanEnable != ok || s.On != domain.DefaultSourceOn(s.Source) || s.Label == "" || (s.Source != domain.SourceFeeds && len(s.Hosts) == 0) {
			t.Fatalf("source %+v", s)
		}
	}
	// An unverified source cannot be switched on (D80).
	for _, src := range []domain.NoteSource{domain.SourceEDGAR, domain.SourceBLS, domain.SourceFinnhub} {
		if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{src: true}, "ops@example.com", nil); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%s switched on: %v", src, err)
		}
	}
	for name, tc := range map[string]struct {
		on      map[domain.NoteSource]bool
		contact string
	}{
		"unknown source": {map[domain.NoteSource]bool{"web": true}, ""},
		"bad contact":    {nil, "ops@example.com (me)"},
		"no contact":     {nil, "not an address"},
	} {
		if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, tc.on, tc.contact, nil); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	v, err = f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceFed: true, domain.SourceFeeds: true, domain.SourceBLS: false}, " ops@example.com ", nil)
	if err != nil || v.Contact != "ops@example.com" || v.UserAgent != "cactusTrade/0.1.0 (ops@example.com)" || v.UpdatedBy != "admin" {
		t.Fatalf("set = %+v %v", v, err)
	}
	if i := slices.IndexFunc(v.Sources, func(s SourceView) bool { return s.Source == domain.SourceFed }); !v.Sources[i].On {
		t.Fatalf("fed off: %+v", v.Sources)
	}
	// The same again is not audited; the audit names the change, never the contact.
	n := len(f.store.AuditEntries())
	if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceFed: true, domain.SourceFeeds: true}, "ops@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.store.AuditEntries()) != n {
		t.Fatal("an unchanged setting was audited")
	}
	for _, c := range []struct{ contact, want string }{{"ops2@example.com", "contact changed"}, {"", "contact cleared"}, {"ops@example.com", "contact set"}} {
		if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceFed: true}, c.contact, nil); err != nil {
			t.Fatal(err)
		}
		es := f.store.AuditEntries()
		last := es[len(es)-1]
		if last.Action != "knowledge.sources_changed" || !strings.Contains(last.Details, c.want) || strings.Contains(last.Details, "@") {
			t.Fatalf("audit %+v", last)
		}
	}
	// EDGAR needs a contact (with its terms verified).
	f.svc.termsVerified = func(domain.NoteSource) (string, bool) { return "test", true }
	if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, map[domain.NoteSource]bool{domain.SourceEDGAR: true}, "", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("EDGAR without a contact: %v", err)
	}
	// Who may.
	op := f.user(t, "operator", domain.RoleOperator)
	if _, err := f.svc.KnowledgeSources(f.ctx, op); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator view: %v", err)
	}
	key := f.admin
	key.Via = ViaAPIKey
	if _, err := f.svc.KnowledgeSources(f.ctx, key); err != nil {
		t.Fatalf("admin key view: %v", err)
	}
	if _, err := f.svc.SetKnowledgeSources(f.ctx, key, nil, "", nil); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("admin key change: %v", err)
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, key, instNYSE, "https://ir.example.com/rss"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("admin key feed: %v", err)
	}
	f.store.NotesErr = errors.New("disk failed")
	if _, err := f.svc.KnowledgeSources(f.ctx, f.admin); err == nil {
		t.Fatal("a failing store read")
	}
	if _, err := f.svc.SetKnowledgeSources(f.ctx, f.admin, nil, "", nil); err == nil {
		t.Fatal("a failing store wrote")
	}
}

func TestKnowledgeFeedsAdmin(t *testing.T) {
	f := newFetchEnv(t)
	fv, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, " https://IR.example.com/rss ")
	if err != nil || fv.URL != "https://ir.example.com/rss" || fv.Symbol != "AAPL" || !fv.Enabled || fv.AddedByName != "admin" {
		t.Fatalf("add = %+v %v", fv, err)
	}
	for name, tc := range map[string]struct {
		inst domain.InstrumentID
		url  string
		want error
	}{
		"http":         {instNYSE, "http://ir.example.com/rss", domain.ErrInvalid},
		"private":      {instNYSE, "https://192.168.1.10/rss", domain.ErrInvalid},
		"metadata":     {instNYSE, "https://169.254.169.254/latest", domain.ErrInvalid},
		"loopback":     {instNYSE, "https://localhost/rss", domain.ErrInvalid},
		"negative":     {-1, "https://ir.example.com/x", domain.ErrInvalid},
		"unknown":      {9_999, "https://ir.example.com/x", domain.ErrInvalid},
		"twice":        {instNYSE, "https://ir.example.com/rss", domain.ErrConflict},
		"javascript":   {instNYSE, "javascript:alert(1)", domain.ErrInvalid},
		"fixed host":   {instNYSE, "https://www.sec.gov/cgi-bin/browse-edgar?action=getcurrent&output=atom", domain.ErrInvalid},
		"fixed host 2": {instNYSE, "https://WWW.BLS.GOV/feed/bls_latest.rss", domain.ErrInvalid},
		"fixed domain": {instNYSE, "https://efts.sec.gov/LATEST/search-index?q=x", domain.ErrInvalid},
		"apex domain":  {instNYSE, "https://federalreserve.gov/feeds/press_all.xml", domain.ErrInvalid},
		"bls sub":      {instNYSE, "https://data.bls.gov/feed.xml", domain.ErrInvalid},
	} {
		if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, tc.inst, tc.url); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := range domain.MaxFeedsPerInstrument - 1 {
		if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/one-too-many"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a sixth feed: %v", err)
	}
	fs, err := f.svc.KnowledgeFeeds(f.ctx, f.admin)
	if err != nil || len(fs) != domain.MaxFeedsPerInstrument || fs[0].Symbol != "AAPL" {
		t.Fatalf("feeds %+v %v", fs, err)
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, f.admin, fv.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, f.admin, fv.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, f.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("delete no id: %v", err)
	}
	var added, removed bool
	for _, e := range f.store.AuditEntries() {
		added = added || (e.Action == "knowledge.feed_added" && e.Details == "AAPL: https://ir.example.com/rss")
		removed = removed || (e.Action == "knowledge.feed_removed" && e.Target == fv.ID)
	}
	if !added || !removed {
		t.Fatalf("audit %+v", f.store.AuditEntries())
	}
	op := f.user(t, "op2", domain.RoleOperator)
	if _, err := f.svc.KnowledgeFeeds(f.ctx, op); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator: %v", err)
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, op, "x"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator delete: %v", err)
	}
	f.store.NotesErr = errors.New("disk failed")
	if _, err := f.svc.KnowledgeFeeds(f.ctx, f.admin); err == nil {
		t.Fatal("a failing store listed")
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/z"); err == nil {
		t.Fatal("a failing store added")
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, f.admin, "x"); err == nil {
		t.Fatal("a failing store deleted")
	}
}

// TestKnowledgeFeedsForAllShares (R117): instrument 0 is a news feed for every share, with
// its own bound (domain.MaxMarketFeeds), no symbol, and "all shares" in the audit and events.
func TestKnowledgeFeedsForAllShares(t *testing.T) {
	f := newFetchEnv(t)
	fv, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, "https://news.example.com/rss")
	if err != nil || fv.Instrument != 0 || fv.Symbol != "" || fv.URL != "https://news.example.com/rss" {
		t.Fatalf("add = %+v %v", fv, err)
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, "https://news.example.com/rss"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("twice: %v", err)
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, "https://www.federalreserve.gov/feeds/press_all.xml"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a fixed source's host: %v", err)
	}
	// a share's own feeds do not count against the feeds for all shares, nor the other way
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, instNYSE, "https://ir.example.com/rss"); err != nil {
		t.Fatal(err)
	}
	for i := range domain.MaxMarketFeeds - 1 {
		if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, fmt.Sprintf("https://news.example.com/rss%d", i)); err != nil {
			t.Fatalf("feed %d: %v", i, err)
		}
	}
	if _, err := f.svc.AddKnowledgeFeed(f.ctx, f.admin, 0, "https://news.example.com/one-too-many"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("one too many: %v", err)
	}
	fs, err := f.svc.KnowledgeFeeds(f.ctx, f.admin)
	if err != nil || len(fs) != domain.MaxMarketFeeds+1 {
		t.Fatalf("feeds %d %v", len(fs), err)
	}
	for _, x := range fs {
		if (x.Instrument == 0) != (x.Symbol == "") {
			t.Fatalf("feed %+v", x)
		}
	}
	if err := f.svc.DeleteKnowledgeFeed(f.ctx, f.admin, fv.ID); err != nil {
		t.Fatal(err)
	}
	var added, removed bool
	for _, e := range f.store.AuditEntries() {
		added = added || (e.Action == "knowledge.feed_added" && e.Details == "all shares: https://news.example.com/rss")
		removed = removed || (e.Action == "knowledge.feed_removed" && e.Details == "all shares: https://news.example.com/rss")
	}
	if !added || !removed {
		t.Fatalf("audit added %v removed %v", added, removed)
	}
}
