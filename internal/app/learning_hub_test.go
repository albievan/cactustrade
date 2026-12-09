package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestLearningHubUploadAndSync (R109): an upload creates a new file in the hub (records
// without money, the watchlist's shares) and never replaces one; a sync imports the other
// systems' new files, adds their shares to the watchlist through the usual check, skips a bad
// file, and leaves the account's own track records alone (D77).
func TestLearningHubUploadAndSync(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	v, err := e.svc.agentAccount(ctx, e.admin, "", domain.AccessTrade)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UploadLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("without the hub: %v", err)
	}
	hub := &fakes.Hub{}
	e.svc.d.Hub = hub
	if _, err := e.svc.UploadLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("the default repository without a token: %v", err)
	}

	// Settings: admin, web UI; the token is write-only.
	tok := "test-hub-token"
	viewer := e.user(t, "viewer1", domain.RoleViewer)
	if _, err := e.svc.SetLearningHub(ctx, viewer, "owner/hub", "main", &tok); err == nil {
		t.Fatal("a viewer set the hub")
	}
	if _, err := e.svc.SetLearningHub(ctx, apiKey(e.admin), "owner/hub", "main", &tok); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an API key set the hub: %v", err)
	}
	for _, bad := range [][2]string{{"not a repo", "main"}, {"owner/hub", "a/b"}} {
		if _, err := e.svc.SetLearningHub(ctx, e.admin, bad[0], bad[1], nil); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	setup, err := e.svc.SetLearningHub(ctx, e.admin, "owner/hub", "", nil)
	if err != nil || setup.Repo != "owner/hub" || setup.Branch != "main" || setup.TokenSet || !setup.Available {
		t.Fatalf("setup %+v %v", setup, err)
	}
	if _, err := e.svc.UploadLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("no token: %v", err)
	}
	if setup, err = e.svc.SetLearningHub(ctx, e.admin, "owner/hub", "main", &tok); err != nil || !setup.TokenSet {
		t.Fatalf("token: %+v %v", setup, err)
	}

	// Nothing learnt and an empty watchlist: nothing to upload.
	if _, err := e.svc.UploadLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := e.svc.AddToWatchlist(ctx, e.admin, 1); err != nil {
		t.Fatal(err)
	}
	ownRecords := []domain.TrackRecord{
		{Scope: domain.ScopeInstrument, Key: "1", N: 4, Wins: 3, SumRbp: 6_000, SumNet: 98_765},
		{Scope: domain.ScopePlaybookRegime, Key: "trend_breakout/trending", N: 4, Wins: 3, SumRbp: 6_000, SumNet: 98_765},
	}
	ver, err := e.store.Knowledge().CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv1", AccountID: v.ID, CreatedAt: e.clock.Now()}, ownRecords)
	if err != nil {
		t.Fatal(err)
	}
	up, err := e.svc.UploadLearnings(ctx, e.admin, "")
	if err != nil || up.Already || up.Records != 2 || up.Shares != 1 {
		t.Fatalf("upload %+v %v", up, err)
	}
	if hub.Configs[len(hub.Configs)-1].Token != tok {
		t.Fatal("the token was not used")
	}
	setup, _ = e.svc.LearningHub(ctx, e.admin)
	if !strings.HasPrefix(up.Path, "learnings/"+setup.System+"/") || len(setup.System) != 16 {
		t.Fatalf("path %s, system %q", up.Path, setup.System)
	}
	body := string(hub.Files[up.Path])
	if strings.Contains(body, "98765") || strings.Contains(strings.ToLower(body), "sumnet") || strings.Contains(body, v.ID) || strings.Contains(body, v.Name) {
		t.Fatalf("private data in the upload: %s", body)
	}
	if !strings.Contains(body, `"symbol": "AAPL"`) {
		t.Fatalf("no symbol: %s", body)
	}
	// The same upload again (same second, same content): GitHub refuses to replace it.
	again, err := e.svc.UploadLearnings(ctx, e.admin, "")
	if err != nil || !again.Already || again.Path != up.Path || hub.Creates != 1 {
		t.Fatalf("again %+v %v (creates %d)", again, err, hub.Creates)
	}

	// Other systems' files: one good, one not a learning file, one in the wrong folder.
	other := domain.LearningBundle{
		Format: domain.LearningBundleFormat, System: "ffff0000aaaa1111", UploadedAt: e.clock.Now().Add(-time.Hour),
		Platform: domain.PlatformEtoro,
		Records: []domain.SharedRecord{
			{Scope: domain.ScopePlaybookRegime, Key: "mean_reversion/choppy", N: 30, Wins: 18, SumRbp: 12_000},
			{Scope: domain.ScopeInstrument, Key: "2", Symbol: "BARC.L", N: 5, Wins: 1, SumRbp: -3_000},
		},
		Watchlist: []domain.SharedShare{{Instrument: 1, Symbol: "AAPL", Market: "NYSE"}, {Instrument: 2, Symbol: "BARC.L", Market: "LSE"}, {Instrument: 5, Symbol: "CFDONLY", Market: "NYSE"}},
	}
	otherPath, otherData, err := domain.EncodeBundle(other)
	if err != nil {
		t.Fatal(err)
	}
	hub.Put(otherPath, otherData)
	badPath := "learnings/eeee0000bbbb2222/20261201T000000Z-0123456789ab.json"
	hub.Put(badPath, []byte("not json"))
	hub.Put("learnings/README.md", []byte("hello"))

	sync, err := e.svc.SyncLearnings(ctx, e.admin, "")
	if err != nil {
		t.Fatal(err)
	}
	if sync.Files != 1 || sync.Systems != 1 || sync.Records != 2 || len(sync.Skipped) != 1 || sync.Skipped[0].Name != badPath || sync.More {
		t.Fatalf("sync %+v", sync)
	}
	if !slices.Equal(sync.Shares.Added, []string{"BARC.L"}) || len(sync.Shares.Skipped) != 1 || len(sync.Shares.Already) != 0 {
		t.Fatalf("shares %+v", sync.Shares)
	}
	// D77: the account's own records are untouched; the latest version is still its own.
	latest, err := e.store.Knowledge().LatestVersion(ctx, v.ID)
	if err != nil || latest.ID != ver.ID {
		t.Fatalf("latest %+v %v", latest, err)
	}
	recs, _ := e.store.Knowledge().Records(ctx, v.ID, ver.ID)
	if len(recs) != 2 || recs[0].SumNet != 98_765 {
		t.Fatalf("own records changed: %+v", recs)
	}
	// Nothing in the hub was replaced.
	if string(hub.Files[otherPath]) != string(otherData) || hub.Creates != 1 {
		t.Fatal("a file in the hub changed")
	}

	// A second sync finds nothing new (the bad file is reported again).
	sync, err = e.svc.SyncLearnings(ctx, e.admin, "")
	if err != nil || sync.Files != 0 || len(sync.Skipped) != 1 || len(sync.Shares.Added) != 0 {
		t.Fatalf("second sync %+v %v", sync, err)
	}

	view, err := e.svc.LearningHubView(ctx, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Uploads) != 1 || view.Uploads[0].Path != up.Path || len(view.Imported) != 1 || view.Imported[0].Path != otherPath || view.Systems != 1 {
		t.Fatalf("view %+v", view)
	}
	if len(view.Combined) != 2 || view.Combined[0].Key != "mean_reversion/choppy" || view.Combined[1].Symbol != "BARC.L" {
		t.Fatalf("combined %+v", view.Combined)
	}
	if !strings.Contains(view.Summary, "1 new files") && !strings.Contains(view.Summary, "0 new files") {
		t.Fatalf("summary %q", view.Summary)
	}

	// Only a web session with trade access uploads or syncs.
	if _, err := e.svc.SyncLearnings(ctx, apiKey(e.admin), ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an API key synced: %v", err)
	}
	if _, err := e.svc.UploadLearnings(ctx, viewer, ""); err == nil {
		t.Fatal("a viewer uploaded")
	}
	// The hub down: the sync fails and imports nothing.
	hub.Err = domain.ErrUnavailable
	if _, err := e.svc.SyncLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("hub down: %v", err)
	}
	entries, _ := e.store.Audit().List(ctx, 100)
	for _, a := range []string{"learnhub.settings", "learnhub.upload", "learnhub.sync"} {
		if !slices.ContainsFunc(entries, func(x domain.AuditEntry) bool { return x.Action == a }) {
			t.Errorf("%s not audited", a)
		}
	}
	for _, x := range entries {
		if strings.Contains(x.Details, tok) {
			t.Fatal("the token is in the audit log")
		}
	}
	// Removing the token.
	empty := ""
	if setup, err = e.svc.SetLearningHub(ctx, e.admin, "owner/hub", "main", &empty); err != nil || setup.TokenSet {
		t.Fatalf("token removed: %+v %v", setup, err)
	}
}

// TestLearningHubSyncCap: one sync reads at most hubMaxFilesPerSync files and says more wait.
func TestLearningHubSyncCap(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	hub := &fakes.Hub{}
	e.svc.d.Hub = hub
	if _, err := e.svc.SetLearningHub(ctx, e.admin, "owner/hub", "main", nil); err != nil {
		t.Fatal(err)
	}
	t0 := e.clock.Now().Add(-48 * time.Hour)
	for i := range hubMaxFilesPerSync + 3 {
		b := domain.LearningBundle{
			Format: domain.LearningBundleFormat, System: "aaaa0000bbbb1111", UploadedAt: t0.Add(time.Duration(i) * time.Second),
			Records: []domain.SharedRecord{}, Watchlist: []domain.SharedShare{},
		}
		p, d, err := domain.EncodeBundle(b)
		if err != nil {
			t.Fatal(err)
		}
		hub.Put(p, d)
	}
	res, err := e.svc.SyncLearnings(ctx, e.admin, "")
	if err != nil || res.Files != hubMaxFilesPerSync || !res.More || !strings.Contains(res.Summary, "sync again") {
		t.Fatalf("first %d more=%t %v", res.Files, res.More, err)
	}
	res, err = e.svc.SyncLearnings(ctx, e.admin, "")
	if err != nil || res.Files != 3 || res.More {
		t.Fatalf("second %d more=%t %v", res.Files, res.More, err)
	}
}

// TestLearningHubAuto (R110): the switch is the admin's (web session, trade access); on, the
// hourly run uploads the account's learnings only when they changed, syncs other systems' new
// files into its watchlist, records what it did, and waits an hour before the next run. Off,
// nothing runs.
func TestLearningHubAuto(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	v, err := e.svc.agentAccount(ctx, e.admin, "", domain.AccessTrade)
	if err != nil {
		t.Fatal(err)
	}
	hub := &fakes.Hub{}
	e.svc.d.Hub = hub
	tok := "test-hub-token"

	// Nothing set: the default hub (public; sync needs no token). An admin may switch the hub
	// off (repository ""); then it cannot be switched on.
	if setup, err := e.svc.LearningHub(ctx, e.admin); err != nil || setup.Repo != HubDefaultRepo || setup.Branch != "main" || setup.TokenSet {
		t.Fatalf("default: %+v %v", setup, err)
	}
	if _, err := e.svc.SetLearningHub(ctx, e.admin, "", "main", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetLearningHubAuto(ctx, e.admin, v.ID, true); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("no repository: %v", err)
	}
	if _, err := e.svc.SetLearningHub(ctx, e.admin, "owner/hub", "main", &tok); err != nil {
		t.Fatal(err)
	}
	viewer := e.user(t, "viewer1", domain.RoleViewer)
	if _, err := e.svc.SetLearningHubAuto(ctx, viewer, v.ID, true); err == nil {
		t.Fatal("a viewer switched it on")
	}
	if _, err := e.svc.SetLearningHubAuto(ctx, apiKey(e.admin), v.ID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an API key switched it on: %v", err)
	}

	// Off: nothing runs.
	if _, err := e.svc.AddToWatchlist(ctx, e.admin, 1); err != nil {
		t.Fatal(err)
	}
	e.svc.AutoLearningHub(ctx)
	if hub.Creates != 0 {
		t.Fatal("ran while off")
	}

	setup, err := e.svc.SetLearningHubAuto(ctx, e.admin, v.ID, true)
	if err != nil || !setup.Auto || setup.AutoAccount != v.ID || !setup.AutoAt.IsZero() {
		t.Fatalf("on: %+v %v", setup, err)
	}
	// Another system's file waits in the hub.
	other := domain.LearningBundle{
		Format: domain.LearningBundleFormat, System: "ffff0000aaaa1111", UploadedAt: e.clock.Now().Add(-time.Hour),
		Platform: domain.PlatformEtoro, Records: []domain.SharedRecord{{Scope: domain.ScopePlaybookRegime, Key: "mean_reversion/choppy", N: 3, Wins: 2, SumRbp: 1_000}},
		Watchlist: []domain.SharedShare{{Instrument: 2, Symbol: "BARC.L", Market: "LSE"}},
	}
	otherPath, otherData, err := domain.EncodeBundle(other)
	if err != nil {
		t.Fatal(err)
	}
	hub.Put(otherPath, otherData)

	// First run: uploads (the watchlist is new) and imports the other system's file.
	e.svc.AutoLearningHub(ctx)
	if hub.Creates != 1 {
		t.Fatalf("first run creates %d", hub.Creates)
	}
	setup, _ = e.svc.LearningHub(ctx, e.admin)
	if setup.AutoFailed || setup.AutoAt.IsZero() || !strings.Contains(setup.AutoSummary, "uploaded 0 records and 1 shares") || !strings.Contains(setup.AutoSummary, "1 new files from 1 systems") {
		t.Fatalf("first run: %+v", setup)
	}
	onList, _ := e.svc.watchlistIDs(ctx, v.ID)
	if !onList[2] {
		t.Fatal("the other system's share was not added")
	}
	firstAt := setup.AutoAt

	// Within the hour: not due.
	e.clock.Advance(30 * time.Minute)
	e.svc.AutoLearningHub(ctx)
	if setup, _ = e.svc.LearningHub(ctx, e.admin); !setup.AutoAt.Equal(firstAt) {
		t.Fatal("ran again within the hour")
	}

	// An hour later the watchlist has a new share (from the sync): uploaded again, as a new file.
	e.clock.Advance(31 * time.Minute)
	e.svc.AutoLearningHub(ctx)
	if hub.Creates != 2 {
		t.Fatalf("second run creates %d", hub.Creates)
	}
	// Nothing changed since: the next run uploads nothing and replaces nothing.
	e.clock.Advance(HubAutoEvery)
	e.svc.AutoLearningHub(ctx)
	setup, _ = e.svc.LearningHub(ctx, e.admin)
	if hub.Creates != 2 || !strings.Contains(setup.AutoSummary, "nothing new to upload") {
		t.Fatalf("third run: creates %d, %q", hub.Creates, setup.AutoSummary)
	}
	if string(hub.Files[otherPath]) != string(otherData) {
		t.Fatal("another system's file changed")
	}

	// A sync with nothing new is not audited; the switch is.
	entries, _ := e.store.Audit().List(ctx, 200)
	syncs := 0
	for _, x := range entries {
		if x.Action == "learnhub.sync" {
			syncs++
		}
		if strings.Contains(x.Details, tok) {
			t.Fatal("the token is in the audit log")
		}
	}
	if syncs != 1 || !slices.ContainsFunc(entries, func(x domain.AuditEntry) bool { return x.Action == "learnhub.auto" }) {
		t.Fatalf("audit: %d syncs", syncs)
	}

	// The hub down: the run is recorded as failed and nothing breaks.
	hub.Err = domain.ErrUnavailable
	e.clock.Advance(HubAutoEvery)
	e.svc.AutoLearningHub(ctx)
	if setup, _ = e.svc.LearningHub(ctx, e.admin); !setup.AutoFailed || !strings.Contains(setup.AutoSummary, "sync failed") {
		t.Fatalf("hub down: %+v", setup)
	}
	hub.Err = nil

	// Off again: nothing runs.
	if setup, err = e.svc.SetLearningHubAuto(ctx, e.admin, v.ID, false); err != nil || setup.Auto {
		t.Fatalf("off: %+v %v", setup, err)
	}
	e.clock.Advance(HubAutoEvery)
	at := setup.AutoAt
	e.svc.AutoLearningHub(ctx)
	if setup, _ = e.svc.LearningHub(ctx, e.admin); !setup.AutoAt.Equal(at) {
		t.Fatal("ran while off")
	}
	// Clearing the repository switches it off too.
	if _, err := e.svc.SetLearningHubAuto(ctx, e.admin, v.ID, true); err != nil {
		t.Fatal(err)
	}
	if setup, err = e.svc.SetLearningHub(ctx, e.admin, "", "main", nil); err != nil || setup.Auto {
		t.Fatalf("no repository: %+v %v", setup, err)
	}
}

// TestLearningHubDefaultSyncWithoutToken (D103): with nothing set, a system syncs from the
// default public hub without any token; uploading asks for one.
func TestLearningHubDefaultSyncWithoutToken(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	hub := &fakes.Hub{}
	e.svc.d.Hub = hub
	other := domain.LearningBundle{
		Format: domain.LearningBundleFormat, System: "ffff0000aaaa1111", UploadedAt: e.clock.Now().Add(-time.Hour),
		Platform: domain.PlatformEtoro, Records: []domain.SharedRecord{}, Watchlist: []domain.SharedShare{{Instrument: 2, Symbol: "BARC.L", Market: "LSE"}},
	}
	p, d, err := domain.EncodeBundle(other)
	if err != nil {
		t.Fatal(err)
	}
	hub.Put(p, d)
	res, err := e.svc.SyncLearnings(ctx, e.admin, "")
	if err != nil || res.Files != 1 || !slices.Equal(res.Shares.Added, []string{"BARC.L"}) {
		t.Fatalf("sync %+v %v", res, err)
	}
	last := hub.Configs[len(hub.Configs)-1]
	if last.Repo != HubDefaultRepo || last.Token != "" {
		t.Fatalf("config %+v", last)
	}
	if _, err := e.svc.UploadLearnings(ctx, e.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("upload without a token: %v", err)
	}
}
