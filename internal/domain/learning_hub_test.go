package domain

import (
	"strings"
	"testing"
	"time"
)

func hubBundle(system string, at time.Time, recs ...SharedRecord) LearningBundle {
	if recs == nil {
		recs = []SharedRecord{}
	}
	return LearningBundle{
		Format: LearningBundleFormat, System: system, UploadedAt: at, AppVersion: "0.30.0", Platform: PlatformEtoro,
		Records: recs, Watchlist: []SharedShare{{Instrument: 1001, Symbol: "AAPL", Market: "NASDAQ"}},
	}
}

func TestBundleOfDropsMoney(t *testing.T) {
	at := time.Date(2026, 12, 8, 22, 30, 15, 500, time.UTC)
	recs := []TrackRecord{
		{Scope: ScopePlaybookRegime, Key: "trend_breakout/trending", N: 12, Wins: 7, SumRbp: 9_000, SumNet: 123_45},
		{Scope: ScopeInstrument, Key: "1001", N: 3, Wins: 1, SumRbp: -2_000, SumNet: -50_00},
	}
	b := BundleOf("abcd1234ef", "0.30.0", PlatformEtoro, at, recs, map[InstrumentID]string{1001: "AAPL"}, nil)
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	if b.UploadedAt != at.Truncate(time.Second) || len(b.Records) != 2 || b.Records[0].Scope != ScopeInstrument || b.Records[0].Symbol != "AAPL" {
		t.Fatalf("bundle = %+v", b)
	}
	path, data, err := EncodeBundle(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "12345") || strings.Contains(strings.ToLower(string(data)), "sumnet") {
		t.Fatalf("money in the file: %s", data)
	}
	if !strings.HasPrefix(path, "learnings/abcd1234ef/20261208T223015Z-") || !strings.HasSuffix(path, ".json") {
		t.Fatalf("path = %s", path)
	}
	got, err := DecodeBundle(path, data)
	if err != nil || len(got.Records) != 2 || got.Records[1].SumRbp != 9_000 || len(got.Watchlist) != 0 {
		t.Fatalf("decode = %+v, %v", got, err)
	}
	// Another content gives another path: two uploads never share a file.
	b.Records = b.Records[:1]
	path2, _, err := EncodeBundle(b)
	if err != nil || path2 == path {
		t.Fatalf("path2 = %s (%v)", path2, err)
	}
}

func TestDecodeBundleRefuses(t *testing.T) {
	at := time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC)
	path, data, err := EncodeBundle(hubBundle("abcd1234ef", at))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		path string
		data string
	}{
		"other folder":  {strings.Replace(path, "abcd1234ef", "ffff0000aa", 1), string(data)},
		"not a file":    {"README.md", string(data)},
		"traversal":     {"learnings/../x.json", string(data)},
		"not json":      {path, "{"},
		"other format":  {path, strings.Replace(string(data), LearningBundleFormat, "other/2", 1)},
		"too large":     {path, string(data) + strings.Repeat(" ", MaxBundleBytes)},
		"bad record":    {path, strings.Replace(string(data), `"records": []`, `"records": [{"scope":"x","key":"k","n":1}]`, 1)},
		"wins above n":  {path, strings.Replace(string(data), `"records": []`, `"records": [{"scope":"instrument","key":"1","n":1,"wins":2}]`, 1)},
		"r out of band": {path, strings.Replace(string(data), `"records": []`, `"records": [{"scope":"instrument","key":"1","n":1,"sumRbp":100000000}]`, 1)},
		"bad share":     {path, strings.Replace(string(data), `"instrumentId": 1001`, `"instrumentId": -1`, 1)},
	}
	for name, c := range cases {
		if _, err := DecodeBundle(c.path, []byte(c.data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestHubNames(t *testing.T) {
	for _, r := range []string{"albievan/cactustrade-learnings", "a/b", "Org-1/x.y_z"} {
		if !ValidHubRepo(r) {
			t.Errorf("repo %q refused", r)
		}
	}
	for _, r := range []string{"", "a", "a/b/c", "-a/b", "a/b?x", "../b", "a/"} {
		if ValidHubRepo(r) {
			t.Errorf("repo %q accepted", r)
		}
	}
	for _, b := range []string{"main", "learn-v1"} {
		if !ValidHubBranch(b) {
			t.Errorf("branch %q refused", b)
		}
	}
	for _, b := range []string{"", "a..b", "/main", "main/", "ma in", "learn/v1", ".x", "a.lock"} {
		if ValidHubBranch(b) {
			t.Errorf("branch %q accepted", b)
		}
	}
	if ValidHubSystem("short") || ValidHubSystem("UPPERCASE1") || !ValidHubSystem("abcd1234") {
		t.Error("system names")
	}
	if _, ok := ParseHubPath("learnings/abcd1234/20261340T000000Z-0123456789ab.json"); ok {
		t.Error("a bad date accepted")
	}
}

func TestCombineSharedLatestPerSystem(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC)
	rec := func(key string, n, wins, r int64) SharedRecord {
		return SharedRecord{Scope: ScopePlaybookRegime, Key: key, N: n, Wins: wins, SumRbp: r}
	}
	got := CombineShared([]LearningBundle{
		hubBundle("aaaa1111", t0, rec("trend_breakout/trending", 10, 5, 1_000)),
		hubBundle("aaaa1111", t0.Add(24*time.Hour), rec("trend_breakout/trending", 12, 6, 2_000)), // cumulative: replaces
		hubBundle("bbbb2222", t0, rec("trend_breakout/trending", 5, 1, -500), rec("mean_reversion/choppy", 30, 20, 9_000)),
		hubBundle("mine0000", t0, rec("trend_breakout/trending", 99, 99, 99_000)), // own: left out
	}, "mine0000")
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Key != "mean_reversion/choppy" || got[0].Systems != 1 {
		t.Errorf("first = %+v", got[0])
	}
	if c := got[1]; c.N != 17 || c.Wins != 7 || c.SumRbp != 1_500 || c.Systems != 2 {
		t.Errorf("trend = %+v", c)
	}
	if got[1].Score() != BasisPoints(1_500/(17+LearnPriorK)) {
		t.Errorf("score = %d", got[1].Score())
	}
}

func TestSharedLearningValidate(t *testing.T) {
	ok := SharedLearning{
		ID: "x", Path: "learnings/abcd1234/20261208T220000Z-0123456789ab.json", System: "abcd1234",
		UploadedAt: time.Unix(1, 0), ImportedAt: time.Unix(2, 0), Body: []byte("{}"),
	}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := ok
	bad.System = "other1234"
	if bad.Validate() == nil {
		t.Error("another system's path accepted")
	}
	bad = ok
	bad.Body = nil
	if bad.Validate() == nil {
		t.Error("empty body accepted")
	}
}

// TestBundleFingerprint (R110): the fingerprint ignores the system, time, app version and
// order, and changes with any record, share or the platform.
func TestBundleFingerprint(t *testing.T) {
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	r1 := SharedRecord{Scope: ScopeInstrument, Key: "1001", Symbol: "AAPL", N: 3, Wins: 2, SumRbp: 4_000}
	r2 := SharedRecord{Scope: ScopePlaybookRegime, Key: "trend_breakout/trending", N: 5, Wins: 3, SumRbp: 1_000}
	a := hubBundle("aaaa0000bbbb1111", at, r1, r2)
	b := hubBundle("cccc0000dddd2222", at.Add(time.Hour), r2, r1)
	b.AppVersion = "0.31.0"
	fp := a.Fingerprint()
	if len(fp) != 64 || fp != b.Fingerprint() {
		t.Fatalf("same learnings, different fingerprints: %s %s", fp, b.Fingerprint())
	}
	c := hubBundle("aaaa0000bbbb1111", at, r1)
	d := hubBundle("aaaa0000bbbb1111", at, r1, r2)
	d.Watchlist = append(d.Watchlist, SharedShare{Instrument: 2002, Symbol: "BARC.L", Market: "LSE"})
	e := hubBundle("aaaa0000bbbb1111", at, r1, r2)
	e.Platform = PlatformTrading212
	r3 := r2
	r3.Wins++
	f := hubBundle("aaaa0000bbbb1111", at, r1, r3)
	for i, x := range []LearningBundle{c, d, e, f} {
		if x.Fingerprint() == fp {
			t.Errorf("case %d: other learnings, same fingerprint", i)
		}
	}
}
