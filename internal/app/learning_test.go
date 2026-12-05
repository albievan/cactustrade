package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// knowledgeFaults is a store whose knowledge calls fail as set (nil = pass through).
type knowledgeFaults struct {
	ports.Store
	settings, latest, records, upsert, create error
	// reviewNotes fails the notes reads of one share (the reviewer's context), not the
	// event-day read of every note.
	reviewNotes error
}

func (r knowledgeFaultRepo) Notes(ctx context.Context, f ports.NoteFilter) ([]domain.KnowledgeNote, error) {
	if r.f.reviewNotes != nil && f.Instrument != nil {
		return nil, r.f.reviewNotes
	}
	return r.KnowledgeRepo.Notes(ctx, f)
}

func (s *knowledgeFaults) Knowledge() ports.KnowledgeRepo {
	return knowledgeFaultRepo{KnowledgeRepo: s.Store.Knowledge(), f: s}
}

type knowledgeFaultRepo struct {
	ports.KnowledgeRepo
	f *knowledgeFaults
}

func (r knowledgeFaultRepo) Settings(ctx context.Context, id string) (domain.KnowledgeSettings, error) {
	if r.f.settings != nil {
		return domain.KnowledgeSettings{}, r.f.settings
	}
	return r.KnowledgeRepo.Settings(ctx, id)
}

func (r knowledgeFaultRepo) LatestVersion(ctx context.Context, id string) (domain.KnowledgeVersion, error) {
	if r.f.latest != nil {
		return domain.KnowledgeVersion{}, r.f.latest
	}
	return r.KnowledgeRepo.LatestVersion(ctx, id)
}

func (r knowledgeFaultRepo) Records(ctx context.Context, id, v string) ([]domain.TrackRecord, error) {
	if r.f.records != nil {
		return nil, r.f.records
	}
	return r.KnowledgeRepo.Records(ctx, id, v)
}

func (r knowledgeFaultRepo) UpsertOutcome(ctx context.Context, o domain.TradeOutcome) error {
	if r.f.upsert != nil {
		return r.f.upsert
	}
	return r.KnowledgeRepo.UpsertOutcome(ctx, o)
}

func (r knowledgeFaultRepo) CreateVersion(ctx context.Context, v domain.KnowledgeVersion, recs []domain.TrackRecord) (domain.KnowledgeVersion, error) {
	if r.f.create != nil {
		return domain.KnowledgeVersion{}, r.f.create
	}
	return r.KnowledgeRepo.CreateVersion(ctx, v, recs)
}

// faults wraps the service's store with knowledgeFaults.
func (x *execEnv) faults() *knowledgeFaults {
	f := &knowledgeFaults{Store: x.svc.d.Store}
	x.svc.d.Store = f
	return f
}

// holidayCalendar is testCalendar with NYSE closed on day (Thanksgiving).
type holidayCalendar struct{ day time.Time }

func (h holidayCalendar) Session(m domain.Market, at time.Time) (time.Time, time.Time, bool, error) {
	open, closeAt, trading, err := testCalendar{}.Session(m, at)
	if m == domain.MarketNYSE && open.Truncate(24*time.Hour).Equal(h.day) {
		return open, closeAt, false, err
	}
	return open, closeAt, trading, err
}

// thanksgiving is the NYSE holiday of holidayCalendar.
var thanksgiving = time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)

// learnTrade is a closed eToro trade for the learning tests.
type learnTrade struct {
	pos        int64
	inst       domain.InstrumentID
	dir        domain.Direction
	net        domain.Cents
	closed     time.Time
	noDecision bool // ours, but no decision was logged for it
	foreign    bool // not ours
}

// closedTrade records a closed position of ours (with its decision) and puts the trade in
// eToro's history: $1 000 invested at 100, the stop 3 % away (risk $30), net tr.net.
func (x *execEnv) closedTrade(t *testing.T, tr learnTrade) {
	t.Helper()
	if tr.dir == "" {
		tr.dir = domain.Long
	}
	if tr.inst == 0 {
		tr.inst = instNYSE
	}
	stop := domain.Micros(97_000_000)
	if tr.dir == domain.Short {
		stop = 103_000_000
	}
	req := fmt.Sprintf("req-%d", tr.pos)
	opened := tr.closed.Add(-time.Hour)
	if !tr.foreign {
		ap := domain.AgentPosition{AccountID: x.a.ID, PositionID: tr.pos, OpenRequestID: req, Instrument: tr.inst, Direction: tr.dir, OpenedAt: opened, ClosedAt: tr.closed}
		if err := x.store.AgentPositions().Add(x.ctx, ap); err != nil {
			t.Fatal(err)
		}
	}
	if !tr.foreign && !tr.noDecision {
		d := domain.Decision{
			ID: fmt.Sprintf("dec-%d", tr.pos), AccountID: x.a.ID, At: opened,
			Signal: domain.DecisionSignal{
				Instrument: tr.inst, Symbol: "AAPL", Direction: tr.dir, Playbook: "trend_breakout", Entry: 100_000_000, StopLoss: stop,
				TakeProfit: 106_000_000, SuggestedSize: 1_000_00, RegimeProbs: map[domain.Regime]float64{domain.RegimeTrending: 0.7, domain.RegimeChoppy: 0.3},
			},
			Risk: domain.DecisionRisk{Allowed: true, Size: 1_000_00}, Outcome: domain.DecisionOrdered, OrderRequestID: req,
		}
		if tr.dir == domain.Short {
			d.Signal.TakeProfit = 94_000_000
		}
		if err := x.store.Decisions().Add(x.ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	x.b.History = append(x.b.History, domain.ClosedTrade{
		PositionID: tr.pos, Instrument: tr.inst, OpenedAt: opened, ClosedAt: tr.closed, OpenRate: 100_000_000,
		CloseRate: 100_000_000 + domain.Micros(tr.net)*10_000, NetProfit: tr.net, Long: tr.dir == domain.Long, Leverage: 1, Investment: 1_000_00,
	})
}

func (x *execEnv) setLearnMode(t *testing.T, m domain.LearnMode) {
	t.Helper()
	if err := x.store.Knowledge().PutSettings(x.ctx, domain.KnowledgeSettings{AccountID: x.a.ID, Mode: m, UpdatedAt: x.clock.Now(), UpdatedBy: x.admin.UserID}); err != nil {
		t.Fatal(err)
	}
}

func (x *execEnv) learn(t *testing.T) LearnRun {
	t.Helper()
	r, err := x.svc.Learn(x.ctx, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// noBrokerOrders asserts learning sent nothing to eToro.
func noBrokerOrders(t *testing.T, b *fakes.SimBroker) {
	t.Helper()
	if b.Opens != 0 || b.Closes != 0 || b.Cancels != 0 || len(b.Violations) != 0 {
		t.Fatalf("learning traded: opens %d closes %d cancels %d violations %v", b.Opens, b.Closes, b.Cancels, b.Violations)
	}
}

func day(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, time.UTC) }

func TestLearnDue(t *testing.T) {
	tests := []struct {
		name  string
		at    time.Time
		setup func(t *testing.T, ae *agentEnv)
		why   string // "" = it learns
	}{
		{name: "NYSE in session", at: day(23, 15, 0), why: "NYSE has not closed"},
		{name: "NYSE closed 10 minutes ago", at: day(23, 21, 10), why: "NYSE has not closed"},
		{name: "30 minutes after the close", at: day(23, 21, 30)},
		{name: "half day: 30 minutes after the early close", at: day(27, 18, 30)},
		{name: "half day: closed 20 minutes ago", at: day(27, 18, 20), why: "NYSE has not closed"},
		{name: "before the next open: the previous close", at: day(24, 3, 0)},
		{
			name: "holiday: NYSE does not trade today", at: day(26, 15, 0),
			setup: func(t *testing.T, ae *agentEnv) { ae.svc.d.Calendar = holidayCalendar{day: thanksgiving} },
		},
		{
			name: "LSE and ASX too: ASX opens again at 23:00", at: day(23, 23, 30),
			setup: func(t *testing.T, ae *agentEnv) {
				for _, id := range []domain.InstrumentID{instLSE, instASX} {
					if err := ae.store.Watchlist().Add(ae.ctx, ae.a.ID, id, "test", ae.clock.Now()); err != nil {
						t.Fatal(err)
					}
				}
			},
			why: "ASX has not closed",
		},
		{
			name: "a short of ours is open", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) {
				ap := domain.AgentPosition{AccountID: ae.a.ID, PositionID: 555, OpenRequestID: "r-555", Instrument: instNYSE, Direction: domain.Short, OpenedAt: day(23, 16, 0)}
				if err := ae.store.AgentPositions().Add(ae.ctx, ap); err != nil {
					t.Fatal(err)
				}
			},
			why: "position(s) of ours are open",
		},
		{
			name: "a long held at a loss past the close (D84) does not hold learning up", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) {
				ap := domain.AgentPosition{AccountID: ae.a.ID, PositionID: 556, OpenRequestID: "r-556", Instrument: instNYSE, Direction: domain.Long, OpenedAt: day(23, 16, 0)}
				if err := ae.store.AgentPositions().Add(ae.ctx, ap); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "a long on an account that closes longs at a loss (D85) holds learning up", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) {
				if _, err := ae.svc.SetLongExits(ae.ctx, ae.admin, true); err != nil {
					t.Fatal(err)
				}
				ap := domain.AgentPosition{AccountID: ae.a.ID, PositionID: 557, OpenRequestID: "r-557", Instrument: instNYSE, Direction: domain.Long, OpenedAt: day(23, 16, 0)}
				if err := ae.store.AgentPositions().Add(ae.ctx, ap); err != nil {
					t.Fatal(err)
				}
			},
			why: "position(s) of ours are open",
		},
		{
			name: "an order of ours is not final", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) { ae.storedOrder(t, instNYSE, domain.Long, 100_00, domain.OrderSent) },
			why:   "order(s) of ours are not final",
		},
		{
			name: "learning is off", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) { ae.setLearnMode(t, domain.LearnOff) },
			why:   "learning is off",
		},
		{
			name: "no market calendar", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) { ae.svc.d.Calendar = nil },
			why:   "no market calendar",
		},
		{
			name: "a data reset runs", at: day(23, 21, 30),
			setup: func(t *testing.T, ae *agentEnv) { ae.svc.rt.resetting.Store(true) },
			why:   msgResetting,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := newAgentEnv(t)
			ae.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
			if tt.setup != nil {
				tt.setup(t, ae)
			}
			ae.clock.Advance(tt.at.Sub(ae.clock.Now()))
			r := ae.learn(t)
			switch {
			case tt.why == "" && !r.Learned():
				t.Fatalf("not learnt: %+v", r)
			case tt.why != "" && (r.Learned() || !strings.Contains(r.Why, tt.why)):
				t.Fatalf("run %+v, want why %q", r, tt.why)
			case tt.why == "" && (r.Version.Seq != 1 || !slices.Equal(r.Positions, []int64{1}) || r.Mode != domain.LearnObserve):
				t.Fatalf("run %+v", r)
			}
			noBrokerOrders(t, ae.b)
		})
	}
}

// TestLearnOncePerClose: learnt after the close, not again until the next close.
func TestLearnOncePerClose(t *testing.T) {
	ae := newAgentEnv(t)
	ae.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
	ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
	if r := ae.learn(t); !r.Learned() {
		t.Fatalf("first run %+v", r)
	}
	for _, at := range []time.Time{day(23, 21, 50), day(23, 23, 0), day(24, 9, 0), day(24, 21, 20)} {
		ae.clock.Advance(at.Sub(ae.clock.Now()))
		if r := ae.learn(t); r.Learned() || !strings.Contains(r.Why, "already learnt") && !strings.Contains(r.Why, "not closed") {
			t.Fatalf("at %s: %+v", at, r)
		}
	}
	ae.closedTrade(t, learnTrade{pos: 2, net: -30_00, closed: day(24, 17, 0)})
	ae.clock.Advance(day(24, 21, 30).Sub(ae.clock.Now()))
	r := ae.learn(t)
	if !r.Learned() || r.Version.Seq != 2 || !slices.Equal(r.Positions, []int64{2}) {
		t.Fatalf("next day %+v", r)
	}
	noBrokerOrders(t, ae.b)
}

// TestLearnAuditable: a version lists the positions it used (its note, the audit row and the
// outcomes it stored), skips what it cannot learn from, folds onto the previous records, and
// emits an event; broker orders: none.
func TestLearnAuditable(t *testing.T) {
	ae := newAgentEnv(t)
	ae.closedTrade(t, learnTrade{pos: 11, net: 15_00, closed: day(23, 15, 0)})                   // +0.5 R
	ae.closedTrade(t, learnTrade{pos: 12, net: -30_00, closed: day(23, 16, 0)})                  // −1 R
	ae.closedTrade(t, learnTrade{pos: 13, net: 9_00, closed: day(23, 17, 0), noDecision: true})  // skipped
	ae.closedTrade(t, learnTrade{pos: 14, net: 99_00, closed: day(23, 18, 0), foreign: true})    // not ours
	ae.closedTrade(t, learnTrade{pos: 15, dir: domain.Short, net: 6_00, closed: day(23, 19, 0)}) // +0.2 R
	ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
	r := ae.learn(t)
	if !r.Learned() || !slices.Equal(r.Positions, []int64{11, 12, 15}) || r.Skipped[domain.SkipNoDecision] != 1 || len(r.Skipped) != 1 {
		t.Fatalf("run %+v", r)
	}
	if r.Sync.Stored != 5 || r.Sync.Ours != 4 {
		t.Fatalf("sync %+v", r.Sync)
	}
	v := r.Version
	if v.Seq != 1 || v.Outcomes != 3 || v.Note != "positions 11, 12, 15" || !v.CreatedAt.Equal(ae.clock.Now().Truncate(time.Microsecond)) || v.By != "" {
		t.Fatalf("version %+v", v)
	}
	os, err := ae.store.Knowledge().Outcomes(ae.ctx, ae.a.ID, time.Time{}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, o := range os {
		if !o.LearnedAt.Equal(v.CreatedAt) {
			t.Fatalf("outcome %d learnt at %s, version at %s", o.PositionID, o.LearnedAt, v.CreatedAt)
		}
		got = append(got, o.PositionID)
	}
	if !slices.Equal(got, []int64{15, 12, 11}) {
		t.Fatalf("outcomes %v", got)
	}
	recs, err := ae.store.Knowledge().Records(ae.ctx, ae.a.ID, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	inst := recordOf(recs, domain.ScopeInstrument, "101")
	if inst.N != 3 || inst.Wins != 2 || inst.SumRbp != 5_000-10_000+2_000 || inst.SumNet != 15_00-30_00+6_00 {
		t.Fatalf("instrument record %+v", inst)
	}
	if r := recordOf(recs, domain.ScopeDirectionMarket, "short/NYSE"); r.N != 1 {
		t.Fatalf("short record %+v (all %+v)", r, recs)
	}
	if r := recordOf(recs, domain.ScopePlaybookRegime, "trend_breakout/trending"); r.N != 3 {
		t.Fatalf("playbook record %+v", r)
	}
	as, err := ae.store.Audit().List(ae.ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(as, func(e domain.AuditEntry) bool { return e.Action == "knowledge.learn" })
	if i < 0 || as[i].Target != ae.a.ID || !strings.Contains(as[i].Details, "positions 11, 12, 15") || !strings.Contains(as[i].Details, "no_decision 1") || as[i].Actor != "system" {
		t.Fatalf("audit %+v", as)
	}
	if !slices.Contains(ae.eventKinds(t), "knowledge.learned") {
		t.Fatalf("events %v", ae.eventKinds(t))
	}
	// The next day: one more trade, folded onto version 1's records.
	ae.closedTrade(t, learnTrade{pos: 21, net: 30_00, closed: day(24, 16, 0)})
	ae.clock.Advance(day(24, 21, 30).Sub(ae.clock.Now()))
	r = ae.learn(t)
	if !r.Learned() || r.Version.Seq != 2 || r.Version.Note != "positions 21" || r.Skipped[domain.SkipNoDecision] != 1 {
		t.Fatalf("second run %+v", r)
	}
	recs, err = ae.store.Knowledge().Records(ae.ctx, ae.a.ID, r.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inst := recordOf(recs, domain.ScopeInstrument, "101"); inst.N != 4 || inst.SumRbp != 7_000 {
		t.Fatalf("instrument record after day 2 %+v", inst)
	}
	noBrokerOrders(t, ae.b)
}

func recordOf(recs []domain.TrackRecord, s domain.RecordScope, key string) domain.TrackRecord {
	for _, r := range recs {
		if r.Scope == s && r.Key == key {
			return r
		}
	}
	return domain.TrackRecord{}
}

// TestLearnFailureKeepsVersion: a failure stores no version (the previous one stays), and the
// next run folds every outcome exactly once.
func TestLearnFailureKeepsVersion(t *testing.T) {
	tests := []struct {
		name string
		set  func(f *knowledgeFaults, b *fakes.SimBroker)
	}{
		{"the trade sync fails", func(_ *knowledgeFaults, b *fakes.SimBroker) { b.ReadErr = domain.ErrUnavailable }},
		{"an outcome cannot be stored", func(f *knowledgeFaults, _ *fakes.SimBroker) { f.upsert = errors.New("disk full") }},
		{"the version cannot be stored", func(f *knowledgeFaults, _ *fakes.SimBroker) { f.create = errors.New("disk full") }},
		{"the previous records cannot be read", func(f *knowledgeFaults, _ *fakes.SimBroker) { f.records = errors.New("disk full") }},
		{"the latest version cannot be read", func(f *knowledgeFaults, _ *fakes.SimBroker) { f.latest = errors.New("disk full") }},
		{"the setting cannot be read", func(f *knowledgeFaults, _ *fakes.SimBroker) { f.settings = errors.New("disk full") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := newAgentEnv(t)
			f := ae.faults()
			ae.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
			ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
			if r := ae.learn(t); !r.Learned() {
				t.Fatalf("day 1: %+v", r)
			}
			ae.closedTrade(t, learnTrade{pos: 2, net: 30_00, closed: day(24, 16, 0)})
			ae.clock.Advance(day(24, 21, 30).Sub(ae.clock.Now()))
			tt.set(f, ae.b)
			if r, err := ae.svc.Learn(ae.ctx, ae.a.ID); err == nil || r.Learned() {
				t.Fatalf("failing run: %+v %v", r, err)
			}
			if v, err := ae.store.Knowledge().LatestVersion(ae.ctx, ae.a.ID); err != nil || v.Seq != 1 {
				t.Fatalf("latest %+v %v", v, err)
			}
			*f = knowledgeFaults{Store: f.Store}
			ae.b.ReadErr = nil
			ae.clock.Advance(10 * time.Minute)
			r := ae.learn(t)
			if !r.Learned() || r.Version.Seq != 2 || !slices.Equal(r.Positions, []int64{2}) {
				t.Fatalf("retry %+v", r)
			}
			recs, err := ae.store.Knowledge().Records(ae.ctx, ae.a.ID, r.Version.ID)
			if err != nil {
				t.Fatal(err)
			}
			if inst := recordOf(recs, domain.ScopeInstrument, "101"); inst.N != 2 || inst.SumRbp != 15_000 {
				t.Fatalf("folded twice or lost: %+v", inst)
			}
			noBrokerOrders(t, ae.b)
		})
	}
}

// TestLearnAll learns for every due eToro account with keys and reports a failing one.
func TestLearnAll(t *testing.T) {
	ae := newAgentEnv(t)
	other := ae.account(t, "Second", domain.ModeDemo)
	ae.closedTrade(t, learnTrade{pos: 1, net: 15_00, closed: day(23, 16, 0)})
	if err := ae.store.Knowledge().PutSettings(ae.ctx, domain.KnowledgeSettings{AccountID: other.ID, Mode: domain.LearnOff, UpdatedAt: ae.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
	rs, err := ae.svc.LearnAll(ae.ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]LearnRun{}
	for _, r := range rs {
		byID[r.AccountID] = r
	}
	if r := byID[ae.a.ID]; !r.Learned() {
		t.Fatalf("first account %+v", r)
	}
	if r := byID[other.ID]; r.Learned() || r.Why != "learning is off" {
		t.Fatalf("second account %+v", r)
	}
	// A failing account is reported, not fatal.
	ae.clock.Advance(24 * time.Hour)
	ae.b.ReadErr = domain.ErrUnavailable
	rs, err = ae.svc.LearnAll(ae.ctx)
	if err != nil || len(rs) == 0 {
		t.Fatalf("%+v %v", rs, err)
	}
	if r := rs[slices.IndexFunc(rs, func(r LearnRun) bool { return r.AccountID == ae.a.ID })]; r.Err == nil {
		t.Fatalf("failing account %+v", r)
	}
	ae.b.ReadErr = nil
	noBrokerOrders(t, ae.b)
	cctx, cancel := context.WithCancel(ae.ctx)
	cancel()
	if _, err := ae.svc.LearnAll(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestLearnNote(t *testing.T) {
	tests := []struct {
		ps    []int64
		limit int
		want  string
	}{
		{nil, 100, "no new closed trade of ours"},
		{[]int64{1}, 100, "positions 1"},
		{[]int64{1, 22, 333}, 100, "positions 1, 22, 333"},
		{[]int64{1, 22, 333, 4444}, 30, "positions 1, 22 … and 2 more"},
		{[]int64{123456789}, 12, " … and 1 more"},
	}
	for _, tt := range tests {
		got := learnNote(tt.ps, tt.limit)
		if !strings.HasSuffix(got, tt.want) || len(got) > max(tt.limit, len("positions  … and 1 more")) {
			t.Errorf("learnNote(%v, %d) = %q, want %q", tt.ps, tt.limit, got, tt.want)
		}
	}
	many := make([]int64, 500)
	for i := range many {
		many[i] = int64(1_000_000 + i)
	}
	if got := learnNote(many, domain.MaxKnowledgeNote); len(got) > domain.MaxKnowledgeNote || !strings.Contains(got, "more") {
		t.Fatalf("long note %d bytes: %q", len(got), got)
	}
}

// ---------------------------------------------------------------------------------------
// Decision time (85.6).
// ---------------------------------------------------------------------------------------

// Track records of the instrument scope of instNYSE (other scopes have none: neutral).
var (
	recEnlarge = domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "101", N: 40, Wins: 30, SumRbp: 600_000} // score 10 000: 150 %
	recShrink  = domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "101", N: 20, Wins: 8, SumRbp: -50_000}  // score −1 250: 75 %
	recSkip    = domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "101", N: 20, Wins: 4, SumRbp: -120_000} // score −3 000: skip
	recThin    = domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "101", N: 9, Wins: 9, SumRbp: 900_000}   // too few trades
	recLSE     = domain.TrackRecord{Scope: domain.ScopeInstrument, Key: "102", N: 40, Wins: 30, SumRbp: 120_000} // score 2 000: ranks first
)

// knows stores a knowledge version with records for the account.
func (x *execEnv) knows(t *testing.T, recs ...domain.TrackRecord) domain.KnowledgeVersion {
	t.Helper()
	v, err := x.store.Knowledge().CreateVersion(x.ctx, domain.KnowledgeVersion{ID: x.svc.d.Random.ID(), AccountID: x.a.ID, CreatedAt: x.clock.Now()}, recs)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// learnAgent is an agent env in learning mode with the records stored, and a max position of
// 50 % of the equity.
func learnAgent(t *testing.T, mode domain.LearnMode, recs ...domain.TrackRecord) *agentEnv {
	t.Helper()
	ae := newAgentEnv(t)
	if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	ae.limits(t, func(l *domain.RiskLimits) { l.MaxPosition = 5_000 })
	if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	ae.setLearnMode(t, mode)
	if len(recs) > 0 {
		ae.knows(t, recs...)
	}
	// High aggressiveness: the playbooks' own position cap is 30 % of the $10 000 sizing, so a
	// $2 000 candidate may be enlarged to $3 000 (domain.CapEnlargement).
	highAggressiveness(t, ae.svc, ae.a.ID)
	return ae
}

// highAggressiveness sets the account's aggressiveness to high (MaxPosition 30 %).
func highAggressiveness(t *testing.T, svc *Service, accountID string) {
	t.Helper()
	if err := svc.d.Store.Settings().Set(context.Background(), aggressivenessKey(accountID), string(domain.AggressivenessHigh), svc.d.Clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func stepOf(it InstrumentTrace, s TraceStep) (TraceCheck, bool) {
	i := slices.IndexFunc(it.Checks, func(c TraceCheck) bool { return c.Step == s })
	if i < 0 {
		return TraceCheck{}, false
	}
	return it.Checks[i], true
}

func (ae *agentEnv) onlyDecision(t *testing.T) domain.Decision {
	t.Helper()
	ds, err := ae.store.Decisions().List(ae.ctx, ae.a.ID, time.Time{}, "", 10)
	if err != nil || len(ds) != 1 {
		t.Fatalf("decisions %+v %v", ds, err)
	}
	return ds[0]
}

// TestLearningObserveChangesNothing: whatever the record, observe (and off) send exactly the
// order learning off sends; observe writes what it would have done into the trace and the
// decision log. The LLM reviewer's input in observe equals its input with learning off (D76:
// the record and the notes are not sent; the trace only says what would have been shown).
func TestLearningObserveChangesNothing(t *testing.T) {
	tests := []struct {
		name  string
		rec   domain.TrackRecord
		would string
	}{
		{"enlarge", recEnlarge, "would enlarge $2000.00 to $3000.00 (150 %"},
		{"shrink", recShrink, "would shrink $2000.00 to $1500.00 (75 %"},
		{"skip", recSkip, "would skip it"},
		{"too few trades", recThin, "would keep $2000.00 (record score"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var amounts []domain.Cents
			var inputs []ports.ReviewInput
			for _, mode := range []domain.LearnMode{domain.LearnOff, domain.LearnObserve} {
				ae := learnAgent(t, mode, tt.rec)
				ae.noteWith(t, "n-share", domain.NoteFeedItem, instNYSE, ae.clock.Now().Add(-time.Hour), "Results", "A summary.")
				ae.noteWith(t, "n-market", domain.NoteRelease, 0, ae.clock.Now().Add(-2*time.Hour), "Statement", "", domain.CodeMonetary)
				r := ae.reviewing(t, verdict(domain.Verdict{Kind: domain.VerdictApprove, SizeBp: domain.FullSize}, nil))
				tr := ae.tick(t)
				if len(r.seen) != 1 {
					t.Fatalf("%s: the reviewer was asked %d times", mode, len(r.seen))
				}
				inputs = append(inputs, r.seen[0])
				rv, _ := stepOf(tr.Instruments[0], StepReview)
				if want := mode == domain.LearnObserve; strings.Contains(rv.Detail, "observe: would have shown the reviewer") != want {
					t.Fatalf("%s: review step %+v", mode, rv)
				}
				if tr.Entries != 1 || len(ae.b.Intents) != 1 {
					t.Fatalf("%s: trace %+v", mode, tr)
				}
				amounts = append(amounts, ae.b.Intents[0].Amount)
				c, ok := stepOf(tr.Instruments[0], StepRecord)
				d := ae.onlyDecision(t)
				switch mode {
				case domain.LearnOff:
					if ok || strings.Contains(d.Risk.Reason, "record:") {
						t.Fatalf("off: a record step %+v / %q", c, d.Risk.Reason)
					}
				case domain.LearnObserve:
					if !ok || !c.Pass || !strings.Contains(c.Detail, tt.would) || !strings.HasPrefix(d.Risk.Reason, "allowed ") ||
						!strings.Contains(d.Risk.Reason, "; record: observe: "+tt.would) {
						t.Fatalf("observe: step %+v, decision reason %q", c, d.Risk.Reason)
					}
				}
				ae.checkIntents(t)
			}
			if amounts[0] != 2_000_00 || amounts[1] != amounts[0] {
				t.Fatalf("amounts off/observe = %v", amounts)
			}
			if !reflect.DeepEqual(inputs[0], inputs[1]) || !inputs[1].Context.Empty() {
				t.Fatalf("the reviewer's input differs:\noff     %+v\nobserve %+v", inputs[0], inputs[1])
			}
		})
	}
}

// TestLearningSkip: in apply mode a poor record skips the candidate (rejected_record), before
// the costs and the reviewer are asked.
func TestLearningSkip(t *testing.T) {
	ae := learnAgent(t, domain.LearnApply, recSkip)
	r := ae.reviewing(t, verdict(domain.Verdict{Kind: domain.VerdictApprove}, nil))
	tr := ae.tick(t)
	if tr.Entries != 0 || ae.b.Opens != 0 || r.calls != 0 {
		t.Fatalf("trace %+v opens %d reviews %d", tr, ae.b.Opens, r.calls)
	}
	last := lastCheck(tr.Instruments[0])
	if last.Step != StepRecord || last.Pass || !strings.Contains(last.Detail, "skips it") {
		t.Fatalf("last check %+v", last)
	}
	d := ae.onlyDecision(t)
	if d.Outcome != domain.DecisionRejectedRecord || !strings.Contains(d.Risk.Reason, "record: apply: skip it") || d.Risk.Allowed {
		t.Fatalf("decision %+v", d)
	}
}

// TestLearningShrinkAndEnlarge: in apply mode the record scales the size before the cost
// gate, the reviewer (still shrink-only) and the risk engine (still every limit).
func TestLearningShrinkAndEnlarge(t *testing.T) {
	tests := []struct {
		name   string
		rec    domain.TrackRecord
		review func(context.Context, ports.ReviewInput) (domain.Verdict, error)
		edit   func(t *testing.T, ae *agentEnv)
		want   domain.Cents // 0 = no order
		seen   domain.Cents // the size the reviewer was shown (0 = not asked)
	}{
		{name: "neutral: no record", want: 2_000_00},
		{name: "too few trades: unchanged", rec: recThin, want: 2_000_00},
		{name: "shrink to 75 %", rec: recShrink, want: 1_500_00},
		{name: "enlarge to 150 %", rec: recEnlarge, want: 3_000_00},
		{name: "enlarged, the reviewer halves it", rec: recEnlarge, review: verdict(domain.Verdict{Kind: domain.VerdictReduce, SizeBp: 5_000}, nil), want: 1_500_00, seen: 3_000_00},
		{name: "enlarged, the reviewer's 300 % is clamped", rec: recEnlarge, review: verdict(domain.Verdict{Kind: domain.VerdictApprove, SizeBp: 30_000}, nil), want: 3_000_00, seen: 3_000_00},
		{name: "enlarged, the reviewer's increase is a reject", rec: recEnlarge, review: verdict(domain.Verdict{Kind: "increase", SizeBp: 20_000}, nil), seen: 3_000_00},
		{name: "enlarged, the reviewer rejects", rec: recEnlarge, review: verdict(domain.Verdict{Kind: domain.VerdictReject}, nil), seen: 3_000_00},
		// max position 50 % of a $4 000 equity
		{name: "enlarged, the max position caps it", rec: recEnlarge, edit: func(_ *testing.T, ae *agentEnv) { ae.b.Cash = 4_000_00 }, want: 2_000_00},
		// a $2 500 account: the loss at the stop must fit the 2 % daily loss ($50 / 3 %)
		{name: "enlarged, a small account's daily loss caps it", rec: recEnlarge, edit: func(t *testing.T, ae *agentEnv) {
			if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
				t.Fatal(err)
			}
			ae.limits(t, func(l *domain.RiskLimits) { l.MaxPosition = 10_000 })
			if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
				t.Fatal(err)
			}
			ae.b.Cash = 2_500_00
		}, want: 1_666_66},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var recs []domain.TrackRecord
			if tt.rec.Key != "" {
				recs = append(recs, tt.rec)
			}
			ae := learnAgent(t, domain.LearnApply, recs...)
			var r *agentReviewer
			if tt.review != nil {
				r = ae.reviewing(t, tt.review)
			}
			if tt.edit != nil {
				tt.edit(t, ae)
			}
			tr := ae.tick(t)
			if tt.want == 0 {
				if ae.b.Opens != 0 {
					t.Fatalf("opened %+v", ae.b.Intents)
				}
			} else if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != tt.want {
				t.Fatalf("intents %+v, want $%s (trace %+v)", ae.b.Intents, tt.want, tr)
			}
			if r != nil && (len(r.seen) != 1 || r.seen[0].Candidate.SuggestedSize != tt.seen) {
				t.Fatalf("the reviewer saw %+v, want $%s", r.seen, tt.seen)
			}
			if c, ok := stepOf(tr.Instruments[0], StepRecord); !ok || !c.Pass {
				t.Fatalf("record step %+v", c)
			}
			ae.checkIntents(t)
		})
	}
}

// TestLearningFailClosed (D78): unreadable knowledge in apply mode (or an unreadable mode)
// means no entry this tick; observe still enters unchanged; exits still work.
func TestLearningFailClosed(t *testing.T) {
	disk := errors.New("disk failed")
	tests := []struct {
		name   string
		mode   domain.LearnMode
		set    func(f *knowledgeFaults)
		enters bool
	}{
		{"apply: the latest version cannot be read", domain.LearnApply, func(f *knowledgeFaults) { f.latest = disk }, false},
		{"apply: the records cannot be read", domain.LearnApply, func(f *knowledgeFaults) { f.records = disk }, false},
		{"the mode cannot be read", domain.LearnApply, func(f *knowledgeFaults) { f.settings = disk }, false},
		{"observe: the records cannot be read", domain.LearnObserve, func(f *knowledgeFaults) { f.records = disk }, true},
		{"off: nothing is read but the mode", domain.LearnOff, func(f *knowledgeFaults) { f.latest, f.records = disk, disk }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := learnAgent(t, tt.mode, recEnlarge)
			// a position of ours that the supervisor must still flatten before the close
			ap := ae.openPosition(t, instLSE, domain.Long)
			f := ae.faults()
			tt.set(f)
			tr := ae.tick(t)
			opens := ae.b.Opens - 1 // the setup position
			if tt.enters {
				if opens != 1 || ae.b.Intents[1].Amount != 2_000_00 {
					t.Fatalf("trace %+v intents %+v", tr, ae.b.Intents)
				}
			} else if opens != 0 || !strings.Contains(tr.Skipped, "no entries this tick") {
				t.Fatalf("trace %+v opens %d", tr, opens)
			}
			// exits are unaffected: LSE closes at 16:30, flatten 10 minutes before
			ae.clock.Advance(day(23, 16, 21).Sub(ae.clock.Now()))
			rep := ae.supervise(t)
			if len(rep.Exits) != 1 || rep.Exits[0].PositionID != ap.PositionID || ae.b.Closes != 1 {
				t.Fatalf("supervisor %+v closes %d", rep, ae.b.Closes)
			}
		})
	}
	t.Run("every knowledge call fails (the fake store)", func(t *testing.T) {
		ae := learnAgent(t, domain.LearnApply, recEnlarge)
		ae.store.KnowledgeErr = disk
		if tr := ae.tick(t); ae.b.Opens != 0 || tr.Skipped == "" {
			t.Fatalf("trace %+v opens %d", tr, ae.b.Opens)
		}
	})
}

// TestLearningRanksWatchlist: apply orders the watchlist by the record score (stable, unknown
// = neutral); observe keeps the order and says what it would do.
func TestLearningRanksWatchlist(t *testing.T) {
	for _, mode := range []domain.LearnMode{domain.LearnApply, domain.LearnObserve, domain.LearnOff} {
		t.Run(string(mode), func(t *testing.T) {
			ae := learnAgent(t, mode, recLSE)
			ae.addNYSE(t, instMSFT, "MSFT")
			if err := ae.store.Watchlist().Add(ae.ctx, ae.a.ID, instLSE, "test", ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
			ae.setCand(func(domain.InstrumentID) *domain.Candidate { return nil })
			wl, err := ae.store.Watchlist().List(ae.ctx, ae.a.ID)
			if err != nil {
				t.Fatal(err)
			}
			var listed, walked []domain.InstrumentID
			for _, w := range wl {
				listed = append(listed, w.Instrument.ID)
			}
			tr := ae.tick(t)
			for _, it := range tr.Instruments {
				walked = append(walked, it.Instrument)
			}
			want := listed
			if mode == domain.LearnApply {
				want = append([]domain.InstrumentID{instLSE}, slices.DeleteFunc(slices.Clone(listed), func(id domain.InstrumentID) bool { return id == instLSE })...)
			}
			if !slices.Equal(walked, want) {
				t.Fatalf("walked %v, want %v (listed %v)", walked, want, listed)
			}
			switch {
			case mode == domain.LearnApply && !strings.HasPrefix(tr.Learning, "ranked by the track records: BARC.L"):
				t.Fatalf("learning %q", tr.Learning)
			case mode == domain.LearnObserve && listed[0] != instLSE && !strings.HasPrefix(tr.Learning, "observe: would rank BARC.L"):
				t.Fatalf("learning %q", tr.Learning)
			case mode == domain.LearnOff && tr.Learning != "":
				t.Fatalf("learning %q", tr.Learning)
			}
		})
	}
}

// TestLearningT212: the Trading 212 agent uses the same step: skip, and a factor applied
// before its cost gate, reviewer and risk engine.
func TestLearningT212(t *testing.T) {
	rec := func(r domain.TrackRecord) domain.TrackRecord { r.Key = "1"; return r }
	tests := []struct {
		name string
		mode domain.LearnMode
		rec  domain.TrackRecord
		max  domain.Cents // the order's reservation is at most this (0 = no buy)
		min  domain.Cents
	}{
		{"off", domain.LearnOff, rec(recEnlarge), 1_000_00, 950_00},
		{"observe: unchanged", domain.LearnObserve, rec(recEnlarge), 1_000_00, 950_00},
		{"apply: enlarged", domain.LearnApply, rec(recEnlarge), 1_500_00, 1_450_00},
		{"apply: shrunk", domain.LearnApply, rec(recShrink), 750_00, 700_00},
		{"apply: skipped", domain.LearnApply, rec(recSkip), 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ag := newT212Agent(t)
			if _, err := ag.svc.StopAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
				t.Fatal(err)
			}
			ag.limits(t, func(l *domain.RiskLimits) { l.MaxPosition = 10_000 })
			if _, err := ag.svc.StartAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
				t.Fatal(err)
			}
			// High aggressiveness: the playbooks' cap is 30 % of the £5 000 budget, £1 500; the
			// candidate asks £1 000, so 150 % fits.
			highAggressiveness(t, ag.svc, ag.a.ID)
			ag.cand = func(id domain.InstrumentID) *domain.Candidate {
				c := barcCand(id)
				if c != nil {
					c.SuggestedSize = 1_000_00
				}
				return c
			}
			if err := ag.store.Knowledge().PutSettings(ag.ctx, domain.KnowledgeSettings{AccountID: ag.a.ID, Mode: tt.mode, UpdatedAt: ag.clock.Now()}); err != nil {
				t.Fatal(err)
			}
			if _, err := ag.store.Knowledge().CreateVersion(ag.ctx, domain.KnowledgeVersion{ID: "v1", AccountID: ag.a.ID, CreatedAt: ag.clock.Now()}, []domain.TrackRecord{tt.rec}); err != nil {
				t.Fatal(err)
			}
			tr := ag.tick(t)
			buys := intentsOf(ag.sim, domain.T212Buy, domain.T212Market)
			if tt.max == 0 {
				if len(buys) != 0 {
					t.Fatalf("bought %+v", buys)
				}
				ds, _ := ag.store.Decisions().List(ag.ctx, ag.a.ID, time.Time{}, "", 10)
				if len(ds) != 1 || ds[0].Outcome != domain.DecisionRejectedRecord {
					t.Fatalf("decisions %+v", ds)
				}
				return
			}
			if len(buys) != 1 {
				t.Fatalf("buys %+v (trace %+v)", buys, tr)
			}
			o := ag.orders(t, domain.OrderOpen)[0]
			if o.Amount > tt.max || o.Amount < tt.min {
				t.Fatalf("reserved %s, want %s–%s", o.Amount, tt.min, tt.max)
			}
			ag.sound(t)
		})
	}
	t.Run("apply: unreadable records, no buy", func(t *testing.T) {
		ag := newT212Agent(t)
		if err := ag.store.Knowledge().PutSettings(ag.ctx, domain.KnowledgeSettings{AccountID: ag.a.ID, Mode: domain.LearnApply, UpdatedAt: ag.clock.Now()}); err != nil {
			t.Fatal(err)
		}
		f := &knowledgeFaults{Store: ag.svc.d.Store, latest: errors.New("disk")}
		ag.svc.d.Store = f
		if tr := ag.tick(t); tr.Entries != 0 || len(intentsOf(ag.sim, domain.T212Buy, domain.T212Market)) != 0 || !strings.Contains(tr.Skipped, "D78") {
			t.Fatalf("trace %+v", tr)
		}
	})
}

func TestDescribeAction(t *testing.T) {
	tests := []struct {
		a    domain.LearnAction
		want string
	}{
		{domain.NeutralAction, "keep $10.00 (no track record yet)"},
		{domain.LearnAction{FactorBp: domain.FullSize, Score: 100, Sample: 12}, "keep $10.00 (record score 100 bp R over 12 trades)"},
		{domain.LearnAction{Skip: true, FactorBp: 5_000, Score: -3_000, Sample: 20}, "skip it (record score -3000 bp R over 20 trades)"},
		{domain.LearnAction{FactorBp: 7_500, Score: -1_250, Sample: 20}, "shrink $10.00 to $7.50 (75 %, record score -1250 bp R over 20 trades)"},
		{domain.LearnAction{FactorBp: 15_000, Score: 10_000, Sample: 40}, "enlarge $10.00 to $15.00 (150 %, record score 10000 bp R over 40 trades)"},
	}
	for _, tt := range tests {
		if got := describeAction(tt.a, 10_00, domain.ApplyFactor(10_00, tt.a.FactorBp)); got != tt.want {
			t.Errorf("describeAction(%+v) = %q, want %q", tt.a, got, tt.want)
		}
	}
}
