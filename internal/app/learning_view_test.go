package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// knowledgeEnv is supEnv after NYSE's close (21:30) with NYSE on the watchlist, a viewer, an
// operator who owns a demo and a real account, and the shares the tests need.
type knowledgeEnv struct {
	*execEnv
	viewer, op, stranger Principal
	opDemo, opReal       domain.Account
}

func newKnowledgeEnv(t *testing.T) *knowledgeEnv {
	t.Helper()
	x := supEnv(t, day(23, 21, 30))
	if err := x.store.Watchlist().Add(x.ctx, x.a.ID, instNYSE, "test", x.clock.Now()); err != nil {
		t.Fatal(err)
	}
	k := &knowledgeEnv{execEnv: x}
	k.viewer = x.user(t, "vera", domain.RoleViewer)
	k.op = x.user(t, "otto", domain.RoleOperator)
	k.stranger = x.user(t, "sam", domain.RoleOperator)
	for _, c := range []struct {
		name string
		mode domain.TradingMode
		out  *domain.Account
	}{{"Otto demo", domain.ModeDemo, &k.opDemo}, {"Otto real", domain.ModeReal, &k.opReal}} {
		v, err := x.svc.CreateAccount(x.ctx, k.op, c.name, c.mode)
		if err != nil {
			t.Fatal(err)
		}
		*c.out = v.Account
		for _, u := range []string{"vera", "admin"} {
			if err := x.svc.ShareAccount(x.ctx, k.op, v.ID, u, domain.AccessView); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := x.svc.ShareAccount(x.ctx, x.admin, x.a.ID, "vera", domain.AccessView); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestKnowledgeView(t *testing.T) {
	k := newKnowledgeEnv(t)
	v, err := k.svc.Knowledge(k.ctx, k.admin, k.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Settings.Mode != domain.LearnObserve || v.Version != nil || len(v.Records) != 0 || !v.LastLearnedAt.IsZero() ||
		v.LearnNowWhy != "" || !v.CanSetMode || !v.CanApply || !v.CanReset || v.ResetPhrase != "RESET KNOWLEDGE Demo" {
		t.Fatalf("fresh view %+v", v)
	}
	// 12 losing trades: the instrument record skips; 2 more scopes.
	for i := range 12 {
		k.closedTrade(t, learnTrade{pos: int64(100 + i), net: -30_00, closed: day(23, 15, i)})
	}
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	v, err = k.svc.Knowledge(k.ctx, k.admin, k.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Version == nil || v.Version.Seq != 1 || v.Version.ByName != "admin" || !v.LastLearnedAt.Equal(v.Version.CreatedAt) {
		t.Fatalf("version %+v last %s", v.Version, v.LastLearnedAt)
	}
	i := slices.IndexFunc(v.Records, func(r RecordView) bool { return r.Scope == domain.ScopeInstrument })
	if i < 0 {
		t.Fatalf("records %+v", v.Records)
	}
	r := v.Records[i]
	if r.Label != "AAPL" || r.N != 12 || r.Wins != 0 || r.MeanRbp != -10_000 || r.Action != RecordSkip ||
		r.FactorBp != domain.LearnMinFactorBp || r.Score != domain.BasisPoints(-120_000/32) {
		t.Fatalf("instrument record %+v", r)
	}
	// The viewer sees it but may change nothing.
	vv, err := k.svc.Knowledge(k.ctx, k.viewer, k.a.ID)
	if err != nil || vv.CanSetMode || vv.CanApply || vv.CanReset || vv.LearnNowWhy != msgKnowledgeNotOwner {
		t.Fatalf("viewer view %+v %v", vv, err)
	}
	// Someone without access gets "not found".
	if _, err := k.svc.Knowledge(k.ctx, k.stranger, k.a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	// A reset version: the last learn time stays the learning version's.
	k.clock.Advance(time.Minute)
	v2, err := k.svc.ResetKnowledge(k.ctx, k.admin, k.a.ID, "RESET KNOWLEDGE Demo")
	if err != nil || v2.Version.Seq != 2 || !v2.Version.Reset || len(v2.Records) != 0 || !v2.LastLearnedAt.Equal(v.LastLearnedAt) {
		t.Fatalf("after reset %+v %v", v2, err)
	}
}

// TestKnowledgePermissions: viewing needs access; the mode, learn now and the reset need the
// owner or an admin in a web session; apply and the reset on a real account an admin (D76).
func TestKnowledgePermissions(t *testing.T) {
	type call int
	const (
		view call = iota
		observe
		apply
		learn
		reset
	)
	tests := []struct {
		name string
		who  func(k *knowledgeEnv) Principal
		acct func(k *knowledgeEnv) domain.Account
		call call
		want error // nil = allowed
		why  string
	}{
		{"viewer views", func(k *knowledgeEnv) Principal { return k.viewer }, func(k *knowledgeEnv) domain.Account { return k.a }, view, nil, ""},
		{"viewer may not set the mode", func(k *knowledgeEnv) Principal { return k.viewer }, func(k *knowledgeEnv) domain.Account { return k.a }, observe, domain.ErrForbidden, msgKnowledgeNotOwner},
		{"viewer may not learn now", func(k *knowledgeEnv) Principal { return k.viewer }, func(k *knowledgeEnv) domain.Account { return k.a }, learn, domain.ErrForbidden, msgKnowledgeNotOwner},
		{"viewer may not reset", func(k *knowledgeEnv) Principal { return k.viewer }, func(k *knowledgeEnv) domain.Account { return k.a }, reset, domain.ErrForbidden, msgKnowledgeNotOwner},
		{"stranger: not found", func(k *knowledgeEnv) Principal { return k.stranger }, func(k *knowledgeEnv) domain.Account { return k.a }, view, domain.ErrNotFound, ""},
		{"stranger may not set the mode", func(k *knowledgeEnv) Principal { return k.stranger }, func(k *knowledgeEnv) domain.Account { return k.a }, apply, domain.ErrNotFound, ""},
		{"owner applies on demo", func(k *knowledgeEnv) Principal { return k.op }, func(k *knowledgeEnv) domain.Account { return k.opDemo }, apply, nil, ""},
		{"owner resets demo", func(k *knowledgeEnv) Principal { return k.op }, func(k *knowledgeEnv) domain.Account { return k.opDemo }, reset, nil, ""},
		{"owner may not apply on real", func(k *knowledgeEnv) Principal { return k.op }, func(k *knowledgeEnv) domain.Account { return k.opReal }, apply, domain.ErrForbidden, msgKnowledgeRealApply},
		{"owner may observe on real", func(k *knowledgeEnv) Principal { return k.op }, func(k *knowledgeEnv) domain.Account { return k.opReal }, observe, nil, ""},
		{"owner may not reset real", func(k *knowledgeEnv) Principal { return k.op }, func(k *knowledgeEnv) domain.Account { return k.opReal }, reset, domain.ErrForbidden, msgKnowledgeRealReset},
		{"admin (shared view) applies on real", func(k *knowledgeEnv) Principal { return k.admin }, func(k *knowledgeEnv) domain.Account { return k.opReal }, apply, nil, ""},
		{"admin resets real", func(k *knowledgeEnv) Principal { return k.admin }, func(k *knowledgeEnv) domain.Account { return k.opReal }, reset, nil, ""},
		{
			"admin with an API key may not set the mode",
			func(k *knowledgeEnv) Principal { p := k.admin; p.Via = ViaAPIKey; return p },
			func(k *knowledgeEnv) domain.Account { return k.a }, apply, domain.ErrForbidden, msgKnowledgeNotSession,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := newKnowledgeEnv(t)
			p, a := tt.who(k), tt.acct(k)
			var err error
			switch tt.call {
			case view:
				_, err = k.svc.Knowledge(k.ctx, p, a.ID)
			case observe:
				_, err = k.svc.SetLearnMode(k.ctx, p, a.ID, domain.LearnObserve)
			case apply:
				_, err = k.svc.SetLearnMode(k.ctx, p, a.ID, domain.LearnApply)
			case learn:
				_, err = k.svc.LearnNow(k.ctx, p, a.ID)
			case reset:
				_, err = k.svc.ResetKnowledge(k.ctx, p, a.ID, KnowledgeResetPhrase(a.Name))
			}
			switch {
			case tt.want == nil && err != nil:
				t.Fatalf("refused: %v", err)
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Fatalf("err %v, want %v", err, tt.want)
			case tt.why != "" && !strings.Contains(err.Error(), tt.why):
				t.Fatalf("err %v, want %q", err, tt.why)
			}
			set, serr := k.store.Knowledge().Settings(k.ctx, a.ID)
			if serr != nil {
				t.Fatal(serr)
			}
			if tt.call == apply && (set.Mode == domain.LearnApply) != (tt.want == nil) {
				t.Fatalf("mode %s after %v", set.Mode, err)
			}
			if tt.want != nil {
				if vs, _ := k.store.Knowledge().Versions(k.ctx, a.ID, 0, 10); len(vs) != 0 {
					t.Fatalf("a refusal stored versions %+v", vs)
				}
			}
		})
	}
}

// TestSetLearnModeAudited: a change is audited and announced (a warning for apply); the same
// mode again changes nothing; an unknown mode is invalid.
func TestSetLearnModeAudited(t *testing.T) {
	k := newKnowledgeEnv(t)
	v, err := k.svc.SetLearnMode(k.ctx, k.admin, k.a.ID, domain.LearnApply)
	if err != nil || v.Settings.Mode != domain.LearnApply || v.Settings.UpdatedBy != k.admin.UserID || v.Settings.UpdatedAt.IsZero() {
		t.Fatalf("apply %+v %v", v.Settings, err)
	}
	if _, err := k.svc.SetLearnMode(k.ctx, k.admin, k.a.ID, domain.LearnApply); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.SetLearnMode(k.ctx, k.admin, k.a.ID, "always"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("unknown mode: %v", err)
	}
	as, err := k.store.Audit().List(k.ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range as {
		if e.Action == "knowledge.mode_changed" {
			n++
			if e.Target != k.a.ID || e.Details != "old=observe new=apply" || e.Actor != "admin" {
				t.Fatalf("audit %+v", e)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d mode audits, want 1", n)
	}
	evs, err := k.store.Events().List(k.ctx, []string{k.a.ID}, 100)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(evs, func(e domain.Event) bool { return e.Kind == "knowledge.mode_changed" })
	if i < 0 || evs[i].Severity != domain.SeverityWarning || evs[i].AccountID != k.a.ID {
		t.Fatalf("events %+v", evs)
	}
}

// TestResetKnowledgeConfirmation: the typed phrase is required; a reset writes an empty
// version (history and outcomes kept), is audited and announced, and the next learning
// starts from the empty records.
func TestResetKnowledgeConfirmation(t *testing.T) {
	k := newKnowledgeEnv(t)
	k.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"", "RESET Demo", "reset knowledge Demo", "RESET KNOWLEDGE Other"} {
		if _, err := k.svc.ResetKnowledge(k.ctx, k.admin, k.a.ID, c); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "RESET KNOWLEDGE Demo") {
			t.Fatalf("confirm %q: %v", c, err)
		}
	}
	if vs, _ := k.store.Knowledge().Versions(k.ctx, k.a.ID, 0, 10); len(vs) != 1 {
		t.Fatalf("a refused reset stored a version: %+v", vs)
	}
	k.clock.Advance(time.Minute)
	v, err := k.svc.ResetKnowledge(k.ctx, k.admin, k.a.ID, "  RESET KNOWLEDGE Demo ")
	if err != nil || v.Version == nil || !v.Version.Reset || v.Version.Seq != 2 || len(v.Records) != 0 || v.Version.ByName != "admin" {
		t.Fatalf("reset %+v %v", v, err)
	}
	vs, err := k.store.Knowledge().Versions(k.ctx, k.a.ID, 0, 10)
	if err != nil || len(vs) != 2 {
		t.Fatalf("history %+v %v", vs, err)
	}
	if os, _ := k.store.Knowledge().Outcomes(k.ctx, k.a.ID, time.Time{}, 0, 10); len(os) != 1 {
		t.Fatalf("outcomes %+v", os)
	}
	as, _ := k.store.Audit().List(k.ctx, 100)
	if !slices.ContainsFunc(as, func(e domain.AuditEntry) bool { return e.Action == "knowledge.reset" && e.Target == k.a.ID }) {
		t.Fatalf("no reset audit: %+v", as)
	}
	// A new trade after the reset: the records hold only it.
	k.closedTrade(t, learnTrade{pos: 2, net: -30_00, closed: day(23, 21, 31)})
	k.clock.Advance(time.Minute)
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	after, err := k.svc.Knowledge(k.ctx, k.admin, k.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(after.Records, func(r RecordView) bool { return r.Scope == domain.ScopeInstrument })
	if i < 0 || after.Records[i].N != 1 || after.Records[i].Wins != 0 {
		t.Fatalf("records after the reset %+v", after.Records)
	}
	noBrokerOrders(t, k.b)
}

// TestLearnNowRefusals: learn now is refused (409) while NYSE is open, with a position of
// ours open, with learning off, while learning runs and during a data reset; it runs again
// after the account has learnt since the close. (Trading 212: TestT212LearnAllAndNow.)
func TestLearnNowRefusals(t *testing.T) {
	tests := []struct {
		name  string
		at    time.Time
		setup func(t *testing.T, k *knowledgeEnv)
		why   string
	}{
		{name: "NYSE in session", at: day(23, 15, 0), why: "NYSE has not closed"},
		{name: "learning is off", at: day(23, 21, 30), setup: func(t *testing.T, k *knowledgeEnv) { k.setLearnMode(t, domain.LearnOff) }, why: "learning is off"},
		{
			name: "a position of ours is open", at: day(23, 21, 30),
			setup: func(t *testing.T, k *knowledgeEnv) {
				ap := domain.AgentPosition{AccountID: k.a.ID, PositionID: 555, OpenRequestID: "r-555", Instrument: instNYSE, Direction: domain.Short, OpenedAt: day(23, 16, 0)}
				if err := k.store.AgentPositions().Add(k.ctx, ap); err != nil {
					t.Fatal(err)
				}
			},
			why: "position(s) of ours are open",
		},
		{
			name: "learning runs", at: day(23, 21, 30),
			setup: func(t *testing.T, k *knowledgeEnv) {
				if why := k.svc.rt.claimLearn(k.a.ID); why != "" {
					t.Fatal("claim")
				}
			},
			why: "already running",
		},
		{name: "a data reset runs", at: day(23, 21, 30), setup: func(t *testing.T, k *knowledgeEnv) { k.svc.rt.resetting.Store(true) }, why: msgResetting},
		{
			name: "already learnt after the close: runs again", at: day(23, 21, 45),
			setup: func(t *testing.T, k *knowledgeEnv) {
				if _, err := k.svc.Learn(k.ctx, k.a.ID); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := newKnowledgeEnv(t)
			k.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
			k.clock.Advance(tt.at.Sub(k.clock.Now()))
			if tt.setup != nil {
				tt.setup(t, k)
			}
			before, _ := k.store.Knowledge().Versions(k.ctx, k.a.ID, 0, 10)
			v, verr := k.svc.Knowledge(k.ctx, k.admin, k.a.ID)
			if verr != nil {
				t.Fatal(verr)
			}
			run, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID)
			if tt.why == "" {
				if err != nil || !run.Learned() || run.Version.By != k.admin.UserID {
					t.Fatalf("run %+v %v", run, err)
				}
				return
			}
			if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), tt.why) {
				t.Fatalf("err %v, want %q", err, tt.why)
			}
			if tt.name != "learning runs" && !strings.Contains(v.LearnNowWhy, tt.why) {
				t.Fatalf("view says %q, want %q", v.LearnNowWhy, tt.why)
			}
			if after, _ := k.store.Knowledge().Versions(k.ctx, k.a.ID, 0, 10); len(after) != len(before) {
				t.Fatalf("a refused learn stored a version")
			}
			noBrokerOrders(t, k.b)
		})
	}
}

// TestLearnNowAudited: learn now is audited with the user as the actor and announced.
func TestLearnNowAudited(t *testing.T) {
	k := newKnowledgeEnv(t)
	k.closedTrade(t, learnTrade{pos: 7, net: 15_00, closed: day(23, 16, 0)})
	run, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID)
	if err != nil || !slices.Equal(run.Positions, []int64{7}) {
		t.Fatalf("run %+v %v", run, err)
	}
	as, _ := k.store.Audit().List(k.ctx, 100)
	i := slices.IndexFunc(as, func(e domain.AuditEntry) bool { return e.Action == "knowledge.learn" })
	if i < 0 || as[i].Actor != "admin" || as[i].ActorID != k.admin.UserID {
		t.Fatalf("audit %+v", as)
	}
	evs, _ := k.store.Events().List(k.ctx, []string{k.a.ID}, 100)
	j := slices.IndexFunc(evs, func(e domain.Event) bool { return e.Kind == "knowledge.learned" })
	if j < 0 || evs[j].Actor != "admin" {
		t.Fatalf("events %+v", evs)
	}
}

// TestKnowledgeLists: paging and limits of the versions and the outcomes.
func TestKnowledgeLists(t *testing.T) {
	k := newKnowledgeEnv(t)
	for i := range 3 {
		k.closedTrade(t, learnTrade{pos: int64(10 + i), net: 15_00, closed: day(23, 16, i)})
	}
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		k.clock.Advance(time.Minute)
		if _, err := k.svc.ResetKnowledge(k.ctx, k.admin, k.a.ID, "RESET KNOWLEDGE Demo"); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := k.svc.KnowledgeVersions(k.ctx, k.viewer, k.a.ID, 0, 2)
	if err != nil || len(vs) != 2 || vs[0].Seq != 3 || vs[1].Seq != 2 || vs[0].ByName != "admin" {
		t.Fatalf("page 1 %+v %v", vs, err)
	}
	vs, err = k.svc.KnowledgeVersions(k.ctx, k.viewer, k.a.ID, vs[1].Seq, 0)
	if err != nil || len(vs) != 1 || vs[0].Seq != 1 {
		t.Fatalf("page 2 %+v %v", vs, err)
	}
	os, err := k.svc.KnowledgeOutcomes(k.ctx, k.viewer, k.a.ID, time.Time{}, 0, 2)
	if err != nil || len(os) != 2 || os[0].PositionID != 12 {
		t.Fatalf("outcomes %+v %v", os, err)
	}
	os, err = k.svc.KnowledgeOutcomes(k.ctx, k.viewer, k.a.ID, os[1].ClosedAt, os[1].PositionID, 0)
	if err != nil || len(os) != 1 || os[0].PositionID != 10 {
		t.Fatalf("outcomes page 2 %+v %v", os, err)
	}
	for _, c := range []struct {
		limit  int
		before int64
	}{{-1, 0}, {201, 0}, {10, -1}} {
		if _, err := k.svc.KnowledgeVersions(k.ctx, k.admin, k.a.ID, c.before, c.limit); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("versions %+v: %v", c, err)
		}
	}
	for _, l := range []int{-1, 501} {
		if _, err := k.svc.KnowledgeOutcomes(k.ctx, k.admin, k.a.ID, time.Time{}, 0, l); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("outcomes limit %d: %v", l, err)
		}
	}
	if _, err := k.svc.KnowledgeOutcomes(k.ctx, k.admin, k.a.ID, time.Time{}, 5, 0); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a position without a time: %v", err)
	}
	if _, err := k.svc.KnowledgeVersions(k.ctx, k.stranger, k.a.ID, 0, 0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	if _, err := k.svc.Knowledge(k.ctx, k.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("no account id: %v", err)
	}
}

// TestRecordView: the action follows domain.RecordAction.
func TestRecordView(t *testing.T) {
	tests := []struct {
		name string
		r    domain.TrackRecord
		want RecordActionKind
	}{
		{"no trades", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1"}, RecordNone},
		{"too few trades", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1", N: 5, SumRbp: -50_000}, RecordNone},
		{"skip", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1", N: 10, SumRbp: -100_000}, RecordSkip},
		{"shrink", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1", N: 10, SumRbp: -30_000}, RecordShrink},
		{"enlarge", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1", N: 30, Wins: 20, SumRbp: 300_000}, RecordEnlarge},
		{"neutral band", domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "1", N: 30, SumRbp: 50_000}, RecordNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := recordView(tt.r, "")
			if v.Action != tt.want || v.Label != "1" {
				t.Fatalf("view %+v, want %s", v, tt.want)
			}
		})
	}
}

// TestKnowledgeViewFOMCDates (D82): the status names the FOMC table's last date and says
// "FOMC dates need updating" once it is no more than 60 days ahead.
func TestKnowledgeViewFOMCDates(t *testing.T) {
	k := newKnowledgeEnv(t)
	v, err := k.svc.Knowledge(k.ctx, k.admin, k.a.ID)
	if err != nil || !v.FOMCDatesUntil.Equal(domain.FOMCDatesUntil()) || v.FOMCNeedsUpdate {
		t.Fatalf("now: %v %v %v", v.FOMCDatesUntil, v.FOMCNeedsUpdate, err)
	}
	k.clock.Advance(domain.FOMCDatesUntil().Add(-domain.FOMCUpdateHorizon).Sub(k.clock.Now()))
	if v, err = k.svc.Knowledge(k.ctx, k.admin, k.a.ID); err != nil || !v.FOMCNeedsUpdate {
		t.Fatalf("60 days before the last date: %v %v", v.FOMCNeedsUpdate, err)
	}
}
