package domain

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

var kt0 = time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)

// knowledgeLong is a closed long of cactusTrade and the decision that opened it: risk to the
// stop $20 (invested $1 000 × 2 / 100), net $30 → 1.5 R.
func knowledgeLong() (Trade, Decision) {
	t := Trade{
		AccountID: "acc", Mode: ModeDemo, Ours: true, OpenRequestID: "req-1",
		ClosedTrade: ClosedTrade{
			PositionID: 7, Instrument: 1001, OpenedAt: kt0, ClosedAt: kt0.Add(90 * time.Minute),
			OpenRate: 100_000_000, CloseRate: 103_000_000, NetProfit: 3_000, Long: true, Leverage: 1,
			Investment: 100_000, Units: 10_000_000,
		},
	}
	d := Decision{
		ID: "dec-1", AccountID: "acc", At: kt0.Add(-time.Minute), Outcome: DecisionOrdered, OrderRequestID: "req-1",
		Signal: DecisionSignal{
			Instrument: 1001, Symbol: "AAPL", Direction: Long, Playbook: "trend_breakout",
			Entry: 99_500_000, StopLoss: 98_000_000, TakeProfit: 104_000_000,
			RegimeProbs: map[Regime]float64{RegimeTrending: 0.7, RegimeChoppy: 0.3},
		},
		Verdict: DecisionVerdict{Kind: VerdictApprove, SizeBp: FullSize},
		Risk:    DecisionRisk{Allowed: true, Size: 100_000},
	}
	return t, d
}

func TestOutcomeFrom(t *testing.T) {
	short := func() (Trade, Decision) {
		tr, d := knowledgeLong()
		tr.Long, tr.OpenRate, tr.CloseRate, tr.Investment, tr.NetProfit = false, 50_000_000, 50_750_000, 50_000, -1_500
		d.Signal.Direction, d.Signal.Entry, d.Signal.StopLoss, d.Signal.TakeProfit = Short, 50_200_000, 51_000_000, 48_000_000
		d.Signal.RegimeProbs = map[Regime]float64{RegimeHighVol: 0.6, RegimeChoppy: 0.4}
		return tr, d
	}
	cases := []struct {
		name   string
		mutate func(*Trade, *Decision)
		base   func() (Trade, Decision)
		skip   OutcomeSkip
		check  func(*testing.T, TradeOutcome)
	}{
		{name: "long", base: knowledgeLong, check: func(t *testing.T, o TradeOutcome) {
			if o.Risk != 2_000 || o.Rbp != 15_000 || o.SlippageBp != 50 || o.HoldSeconds != 5_400 || !o.Win() {
				t.Fatalf("figures %+v", o)
			}
			if o.Regime != RegimeTrending || o.Playbook != "trend_breakout" || o.Verdict != VerdictApprove || o.Market != MarketNYSE ||
				o.DecisionID != "dec-1" || o.Symbol != "AAPL" || o.Entry != 99_500_000 || o.Stop != 98_000_000 || o.Open != 100_000_000 ||
				o.Close != 103_000_000 || o.Net != 3_000 || o.Invested != 100_000 || o.Direction != Long {
				t.Fatalf("fields %+v", o)
			}
			if err := o.Validate(); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "short", base: short, check: func(t *testing.T, o TradeOutcome) {
			// risk $500 × 1/50 = $10, net −$15 → −1.5 R; opened 0.2 below the entry: worse.
			if o.Risk != 1_000 || o.Rbp != -15_000 || o.SlippageBp != 39 || o.Win() || o.Direction != Short || o.Regime != RegimeHighVol {
				t.Fatalf("short %+v", o)
			}
		}},
		{name: "better fill is negative slippage", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.Entry = 101_000_000 }, check: func(t *testing.T, o TradeOutcome) {
			if o.SlippageBp != -99 {
				t.Fatalf("slippage %d", o.SlippageBp)
			}
		}},
		{name: "no logged entry: no slippage", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.Entry = 0 }, check: func(t *testing.T, o TradeOutcome) {
			if o.SlippageBp != 0 {
				t.Fatalf("slippage %d", o.SlippageBp)
			}
		}},
		{name: "huge multiple capped", base: knowledgeLong, mutate: func(tr *Trade, d *Decision) {
			d.Signal.StopLoss, tr.NetProfit = 99_999_000, 1_000_000
		}, check: func(t *testing.T, o TradeOutcome) {
			if o.Risk != 1 || o.Rbp != OutcomeMaxRbp {
				t.Fatalf("capped %+v", o)
			}
		}},
		{name: "huge loss floored", base: knowledgeLong, mutate: func(tr *Trade, d *Decision) {
			d.Signal.StopLoss, tr.NetProfit = 99_999_000, -math.MaxInt64
		}, check: func(t *testing.T, o TradeOutcome) {
			if o.Rbp != OutcomeMinRbp {
				t.Fatalf("floored %+v", o)
			}
		}},
		{name: "no open time: no hold", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.OpenedAt = time.Time{} }, check: func(t *testing.T, o TradeOutcome) {
			if o.HoldSeconds != 0 {
				t.Fatalf("hold %d", o.HoldSeconds)
			}
		}},
		{name: "no regime", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.RegimeProbs = nil }, check: func(t *testing.T, o TradeOutcome) {
			if o.Regime != "" || len(o.Refs()) != 2 {
				t.Fatalf("regime %q refs %v", o.Regime, o.Refs())
			}
		}},
		{name: "no decision", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { *d = Decision{} }, skip: SkipNoDecision},
		{name: "no stop", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.StopLoss = 0 }, skip: SkipNoStop},
		{name: "not ours", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.Ours = false }, skip: SkipNotOurs},
		{name: "ours without request id", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.OpenRequestID = "" }, skip: SkipNotOurs},
		{name: "no position id", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.PositionID = 0 }, skip: SkipNoPositionID},
		{name: "no close time", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.ClosedAt = time.Time{} }, skip: SkipNoCloseTime},
		{name: "bad direction", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.Direction = "up" }, skip: SkipInvalidDirection},
		{name: "other account", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.AccountID = "x" }, skip: SkipDecisionMismatch},
		{name: "other request", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.OrderRequestID = "req-2" }, skip: SkipDecisionMismatch},
		{name: "other share", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.Instrument = 2 }, skip: SkipDecisionMismatch},
		{name: "other direction", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.Direction = Short }, skip: SkipDecisionMismatch},
		{name: "no open rate", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.OpenRate = 0 }, skip: SkipNoOpenRate},
		{name: "long stop above open", base: knowledgeLong, mutate: func(_ *Trade, d *Decision) { d.Signal.StopLoss = 100_000_000 }, skip: SkipStopWrongSide},
		{name: "short stop below open", base: short, mutate: func(_ *Trade, d *Decision) { d.Signal.StopLoss = 49_000_000 }, skip: SkipStopWrongSide},
		{name: "no investment", base: knowledgeLong, mutate: func(tr *Trade, _ *Decision) { tr.Investment = 0 }, skip: SkipNoInvestment},
		{name: "risk rounds to 0", base: knowledgeLong, mutate: func(tr *Trade, d *Decision) {
			tr.Investment, d.Signal.StopLoss = 1, 99_000_000
		}, skip: SkipZeroRisk},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, d := tc.base()
			if tc.mutate != nil {
				tc.mutate(&tr, &d)
			}
			o, skip := OutcomeFrom(tr, d, MarketNYSE)
			if skip != tc.skip {
				t.Fatalf("skip %q, want %q (%+v)", skip, tc.skip, o)
			}
			if tc.skip != "" {
				if o != (TradeOutcome{}) {
					t.Fatalf("a skipped trade gave %+v", o)
				}
				return
			}
			tc.check(t, o)
		})
	}
}

func TestOutcomeValidate(t *testing.T) {
	tr, d := knowledgeLong()
	good, _ := OutcomeFrom(tr, d, MarketNYSE)
	for name, f := range map[string]func(*TradeOutcome){
		"account": func(o *TradeOutcome) { o.AccountID = "" }, "position": func(o *TradeOutcome) { o.PositionID = 0 },
		"direction": func(o *TradeOutcome) { o.Direction = "" }, "closed": func(o *TradeOutcome) { o.ClosedAt = time.Time{} },
		"risk": func(o *TradeOutcome) { o.Risk = 0 }, "r high": func(o *TradeOutcome) { o.Rbp = OutcomeMaxRbp + 1 },
		"r low": func(o *TradeOutcome) { o.Rbp = OutcomeMinRbp - 1 },
	} {
		o := good
		f(&o)
		if err := o.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoggedRegime(t *testing.T) {
	for _, tc := range []struct {
		p    map[Regime]float64
		want Regime
	}{
		{nil, ""},
		{map[Regime]float64{RegimeChoppy: 0, RegimeTrending: -1}, ""},
		{map[Regime]float64{RegimeChoppy: 0.5, RegimeTrending: 0.5}, RegimeChoppy}, // tie: first name
		{map[Regime]float64{RegimeChoppy: 0.2, RegimeHighVol: 0.8, RegimeTrending: math.Inf(1)}, RegimeHighVol},
		{map[Regime]float64{RegimeTrending: math.NaN(), RegimeChoppy: 0.1}, RegimeChoppy},
	} {
		if got := LoggedRegime(tc.p); got != tc.want {
			t.Errorf("LoggedRegime(%v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestLearnMode(t *testing.T) {
	for _, tc := range []struct {
		in             string
		want           LearnMode
		ok             bool
		applies, learn bool
	}{
		{"", LearnObserve, true, false, true},
		{"off", LearnOff, true, false, false},
		{"observe", LearnObserve, true, false, true},
		{"apply", LearnApply, true, true, true},
		{"APPLY", "", false, false, false},
		{"on", "", false, false, false},
	} {
		m, err := ParseLearnMode(tc.in)
		if (err == nil) != tc.ok || m != tc.want {
			t.Errorf("ParseLearnMode(%q) = %q %v", tc.in, m, err)
		}
		if tc.ok && (m.Applies() != tc.applies || m.Learns() != tc.learn) {
			t.Errorf("%q applies %v learns %v", m, m.Applies(), m.Learns())
		}
	}
	if DefaultLearnMode != LearnObserve {
		t.Fatal("the default must be observe (D76)")
	}
	s := KnowledgeSettings{AccountID: "a", Mode: LearnApply, UpdatedAt: kt0}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []KnowledgeSettings{{Mode: LearnOff, UpdatedAt: kt0}, {AccountID: "a", Mode: "x", UpdatedAt: kt0}, {AccountID: "a", Mode: LearnOff}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestLearnConstants(t *testing.T) {
	// D77/D79 pinned: changing one is an owner's decision.
	if LearnPriorK != 20 || LearnMinSample != 10 || LearnMinSampleEnlarge != 30 || LearnSkipBelowBp != -2_500 ||
		LearnEnlargeFromBp != 2_500 || LearnEnlargeFullBp != 10_000 || LearnEnlargeRampBp != 7_500 ||
		LearnMinFactorBp != 5_000 || LearnMaxFactorBp != 15_000 || LearnShrinkPerBp != 2 {
		t.Fatal("a learning constant changed")
	}
	if FullSize+LearnSkipBelowBp*LearnShrinkPerBp != LearnMinFactorBp {
		t.Fatal("the shrink ramp does not end at the minimum factor")
	}
	if EventReleaseFactorBp >= FullSize || EventFilingFactorBp >= FullSize || EventFilingFactorBp < LearnMinFactorBp {
		t.Fatal("an event-day factor must shrink, within the bounds (D82)")
	}
}

func TestScore(t *testing.T) {
	for _, tc := range []struct {
		r    TrackRecord
		want BasisPoints
	}{
		{TrackRecord{}, 0},
		{TrackRecord{N: -3, SumRbp: 1_000}, 0},
		{TrackRecord{N: 5, SumRbp: 50_000}, 2_000}, // 50 000 / 25
		{TrackRecord{N: 30, SumRbp: -1_299}, -25},  // −25.98 truncated towards 0
		{TrackRecord{N: 80, SumRbp: 10_000_000}, 100_000},
	} {
		if got := tc.r.Score(); got != tc.want {
			t.Errorf("Score(%+v) = %d, want %d", tc.r, got, tc.want)
		}
	}
}

func TestRecordAction(t *testing.T) {
	rec := func(n int64, score BasisPoints) TrackRecord {
		return TrackRecord{Scope: ScopeInstrument, Key: "1", N: n, SumRbp: int64(score) * (n + LearnPriorK)}
	}
	for _, tc := range []struct {
		name string
		r    TrackRecord
		skip bool
		f    BasisPoints
	}{
		{"no trades", TrackRecord{}, false, FullSize},
		{"too few to act", rec(9, -5_000), false, FullSize},
		{"skip", rec(10, -2_501), true, LearnMinFactorBp},
		{"skip far below", rec(500, -9_000), true, LearnMinFactorBp},
		{"last shrink", rec(10, -2_500), false, LearnMinFactorBp},
		{"half shrink", rec(10, -1_250), false, 7_500},
		{"old threshold only shrinks", rec(10, -26), false, 9_948},
		{"mild shrink", rec(12, -1), false, 9_998},
		{"zero", rec(12, 0), false, FullSize},
		{"good but too few to enlarge", rec(29, 2_000), false, FullSize},
		{"below the enlarge threshold", rec(30, 2_499), false, FullSize},
		{"enlarge threshold", rec(30, 2_500), false, FullSize},
		{"enlarge half", rec(30, 6_250), false, 12_500},
		{"enlarge full", rec(30, 10_000), false, LearnMaxFactorBp},
		{"enlarge just short of full", rec(30, 9_999), false, 14_999},
		{"enlarge capped", rec(1_000, 90_000), false, LearnMaxFactorBp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := RecordAction(tc.r)
			if a.Skip != tc.skip || a.FactorBp != tc.f || a.Score != tc.r.Score() {
				t.Fatalf("RecordAction(%+v) = %+v, want skip %v factor %d", tc.r, a, tc.skip, tc.f)
			}
		})
	}
}

func TestCombineActions(t *testing.T) {
	act := func(skip bool, f, score BasisPoints, n int64) LearnAction {
		return LearnAction{Skip: skip, FactorBp: f, Score: score, Sample: n}
	}
	for _, tc := range []struct {
		name string
		in   []LearnAction
		want LearnAction
	}{
		{"none", nil, NeutralAction},
		{"neutral", []LearnAction{act(false, FullSize, 3, 5)}, act(false, FullSize, 0, 5)},
		{"one skips", []LearnAction{act(false, 15_000, 500, 40), act(true, 5_000, -30, 12)}, act(true, 5_000, -30, 40)},
		{"shrink beats enlarge", []LearnAction{act(false, 15_000, 900, 40), act(false, 8_000, -10, 20)}, act(false, 8_000, -10, 40)},
		{"smallest shrink", []LearnAction{act(false, 9_000, -5, 10), act(false, 7_000, -15, 10), act(false, FullSize, 0, 3)}, act(false, 7_000, -15, 10)},
		{"smallest enlargement", []LearnAction{act(false, 14_000, 800, 40), act(false, 11_000, 200, 35), act(false, FullSize, 0, 0)}, act(false, 11_000, 200, 40)},
		{"out-of-range factors clamped", []LearnAction{act(false, 90_000, 0, 0)}, act(false, LearnMaxFactorBp, 0, 0)},
		{"negative factor clamped", []LearnAction{act(false, -4, 0, 0)}, act(false, LearnMinFactorBp, 0, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CombineActions(tc.in); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLearnRefsAndDecide(t *testing.T) {
	refs := LearnRefs(1001, "trend_breakout", RegimeTrending, Long, MarketNYSE)
	want := []RecordRef{{ScopeInstrument, "1001"}, {ScopePlaybookRegime, "trend_breakout/trending"}, {ScopeDirectionMarket, "long/NYSE"}}
	if fmt.Sprint(refs) != fmt.Sprint(want) {
		t.Fatalf("refs %v", refs)
	}
	if r := LearnRefs(0, "", RegimeTrending, "x", ""); len(r) != 0 {
		t.Fatalf("refs of nothing %v", r)
	}
	records := []TrackRecord{
		{Scope: ScopeInstrument, Key: "1001", N: 40, SumRbp: 60 * 10_000},            // enlarge fully
		{Scope: ScopeDirectionMarket, Key: "long/NYSE", N: 40, SumRbp: 60 * 6_250},   // enlarge half
		{Scope: ScopeDirectionMarket, Key: "short/NYSE", N: 40, SumRbp: 60 * -3_000}, // another key
	}
	if a := LearnDecide(records, refs); a.Skip || a.FactorBp != 12_500 || a.Score != 6_250 {
		t.Fatalf("decide %+v", a)
	}
	if a := LearnDecide(records, LearnRefs(1001, "", "", Short, MarketNYSE)); !a.Skip {
		t.Fatalf("short decide %+v", a)
	}
	if a := LearnDecide(nil, refs); a != (LearnAction{FactorBp: FullSize}) {
		t.Fatalf("no records %+v", a)
	}
}

func TestEventDay(t *testing.T) {
	for _, tc := range []struct {
		release, filing bool
		want            BasisPoints
	}{
		{false, false, FullSize}, {true, false, EventReleaseFactorBp}, {false, true, EventFilingFactorBp}, {true, true, EventFilingFactorBp},
	} {
		if got := EventDayFactor(tc.release, tc.filing); got != tc.want {
			t.Errorf("EventDayFactor(%v, %v) = %d", tc.release, tc.filing, got)
		}
	}
	enlarge := LearnAction{FactorBp: 14_000}
	if a := WithEventDay(enlarge, EventReleaseFactorBp); a.FactorBp != EventReleaseFactorBp {
		t.Fatalf("an event day kept an enlargement: %+v", a)
	}
	if a := WithEventDay(enlarge, FullSize); a.FactorBp != 14_000 {
		t.Fatalf("no event changed the action: %+v", a)
	}
	if a := WithEventDay(LearnAction{FactorBp: 6_000}, EventReleaseFactorBp); a.FactorBp != 6_000 {
		t.Fatalf("an event raised a shrink: %+v", a)
	}
	if a := WithEventDay(LearnAction{FactorBp: 6_000}, 10); a.FactorBp != LearnMinFactorBp {
		t.Fatalf("below the minimum: %+v", a)
	}
}

func TestApplyFactor(t *testing.T) {
	for _, tc := range []struct {
		size Cents
		f    BasisPoints
		want Cents
	}{
		{0, 15_000, 0},
		{-5, 15_000, 0},
		{1_000, FullSize, 1_000},
		{1_000, 15_000, 1_500},
		{1_000, 99_999, 1_500},
		{1_000, 5_000, 500},
		{1_000, 0, 500},
		{1_000, -7, 500},
		{999, 12_345, 1_233},
		{math.MaxInt64, 15_000, math.MaxInt64},
	} {
		if got := ApplyFactor(tc.size, tc.f); got != tc.want {
			t.Errorf("ApplyFactor(%d, %d) = %d, want %d", tc.size, tc.f, got, tc.want)
		}
	}
}

func TestFold(t *testing.T) {
	tr, d := knowledgeLong()
	win, _ := OutcomeFrom(tr, d, MarketNYSE)
	tr2, d2 := knowledgeLong()
	tr2.PositionID, tr2.NetProfit = 8, -2_000
	loss, _ := OutcomeFrom(tr2, d2, MarketNYSE)
	recs := Fold(nil, []TradeOutcome{win, loss, win}) // win counted once
	if len(recs) != 3 {
		t.Fatalf("records %+v", recs)
	}
	want := TrackRecord{N: 2, Wins: 1, SumRbp: 15_000 - 10_000, SumNet: 1_000}
	for i, r := range recs {
		if r.N != want.N || r.Wins != want.Wins || r.SumRbp != want.SumRbp || r.SumNet != want.SumNet || r.Validate() != nil {
			t.Fatalf("record %d %+v", i, r)
		}
	}
	if recs[0].Scope != ScopeDirectionMarket || recs[1].Scope != ScopeInstrument || recs[2].Scope != ScopePlaybookRegime {
		t.Fatalf("order %+v", recs)
	}
	// Incremental: prev is not changed and a new outcome adds to it.
	tr3, d3 := knowledgeLong()
	tr3.PositionID = 9
	third, _ := OutcomeFrom(tr3, d3, MarketLSE)
	more := Fold(recs, []TradeOutcome{third})
	if recs[0].N != 2 || len(more) != 4 {
		t.Fatalf("prev changed or wrong count: %+v %+v", recs, more)
	}
	for _, r := range more {
		switch r.Key {
		case "long/LSE":
			if r.N != 1 {
				t.Fatalf("%+v", r)
			}
		case "long/NYSE":
			if r.N != 2 {
				t.Fatalf("%+v", r)
			}
		default:
			if r.N != 3 {
				t.Fatalf("%+v", r)
			}
		}
	}
	// An over-long key is left out rather than stored cut.
	long := win
	long.PositionID, long.Playbook = 10, string(make([]byte, MaxRecordKey))
	if rs := Fold(nil, []TradeOutcome{long}); len(rs) != 2 {
		t.Fatalf("over-long key kept: %+v", rs)
	}
	// Sums saturate.
	big := TrackRecord{Scope: ScopeInstrument, Key: "1", N: math.MaxInt64, Wins: math.MaxInt64, SumRbp: math.MinInt64 + 1, SumNet: math.MaxInt64}
	loss.Net = math.MinInt64 + 1
	if r := big.Add(loss).Add(loss); r.N != math.MaxInt64 || r.SumRbp != math.MinInt64 {
		t.Fatalf("saturation %+v", r)
	}
	if r := big.Add(win); r.SumNet != math.MaxInt64 || r.Wins != math.MaxInt64 {
		t.Fatalf("saturation %+v", r)
	}
}

func TestTrackRecordAndVersionValidate(t *testing.T) {
	good := TrackRecord{Scope: ScopeInstrument, Key: "1", N: 2, Wins: 1}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []TrackRecord{
		{Scope: "x", Key: "1"},
		{Scope: ScopeInstrument},
		{Scope: ScopeInstrument, Key: string(make([]byte, MaxRecordKey+1))},
		{Scope: ScopeInstrument, Key: "1", N: -1},
		{Scope: ScopeInstrument, Key: "1", N: 1, Wins: 2},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	v := KnowledgeVersion{ID: "v1", AccountID: "a", CreatedAt: kt0}
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []KnowledgeVersion{{AccountID: "a", CreatedAt: kt0}, {ID: "v", CreatedAt: kt0}, {ID: "v", AccountID: "a"}, {ID: "v", AccountID: "a", CreatedAt: kt0, Outcomes: -1}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// randomRecord draws a record of any shape, extremes included.
func randomRecord(r *rand.Rand) TrackRecord {
	n := r.Int64N(200) - 5
	switch r.IntN(10) {
	case 0:
		n = math.MaxInt64 - r.Int64N(3)
	case 1:
		n = LearnMinSampleEnlarge + r.Int64N(3) - 1
	case 2:
		n = LearnMinSample + r.Int64N(3) - 1
	}
	sum := r.Int64N(400_000) - 200_000
	switch r.IntN(8) {
	case 0:
		sum = math.MinInt64 + r.Int64N(10)
	case 1:
		sum = math.MaxInt64 - r.Int64N(10)
	case 2:
		sum = (r.Int64N(12_000) - 6_000) * (max(n, 0)%1_000 + LearnPriorK) // scores around the thresholds
	}
	return TrackRecord{Scope: ScopeInstrument, Key: "1", N: n, SumRbp: sum}
}

// TestRecordActionBounds is the property of PLAN 85.2: whatever the record, the factor is
// within 50–150 %, an enlargement needs ≥ 30 trades and a score ≥ +2 500 bp R (+0.25 R), a skip or a
// shrink needs ≥ 10 trades, and ApplyFactor never goes negative or above 1.5 × the size.
func TestRecordActionBounds(t *testing.T) {
	r := rand.New(rand.NewPCG(85, 2))
	var skips, shrinks, enlarges int
	for i := range 200_000 {
		rec := randomRecord(r)
		a := RecordAction(rec)
		s := rec.Score()
		switch {
		case a.FactorBp < LearnMinFactorBp || a.FactorBp > LearnMaxFactorBp:
			t.Fatalf("#%d %+v: factor %d out of range", i, rec, a.FactorBp)
		case a.FactorBp > FullSize && (rec.N < LearnMinSampleEnlarge || s < LearnEnlargeFromBp || a.Skip):
			t.Fatalf("#%d %+v: enlarged without the record for it (%+v)", i, rec, a)
		case a.Skip && (rec.N < LearnMinSample || s >= LearnSkipBelowBp):
			t.Fatalf("#%d %+v: skipped (%+v)", i, rec, a)
		case !a.Skip && rec.N >= LearnMinSample && s < LearnSkipBelowBp:
			t.Fatalf("#%d %+v: a poor record did not skip (%+v)", i, rec, a)
		case a.FactorBp < FullSize && rec.N < LearnMinSample:
			t.Fatalf("#%d %+v: shrank on too few trades (%+v)", i, rec, a)
		case a.FactorBp < FullSize && s >= 0:
			t.Fatalf("#%d %+v: shrank a record that is not poor (%+v)", i, rec, a)
		}
		switch {
		case a.Skip:
			skips++
		case a.FactorBp < FullSize:
			shrinks++
		case a.FactorBp > FullSize:
			enlarges++
		}
		size := Cents(r.Int64N(10_000_000) - 1_000)
		if r.IntN(20) == 0 {
			size = math.MaxInt64 - Cents(r.Int64N(5))
		}
		got := ApplyFactor(size, a.FactorBp)
		limit := Cents(mulDivTrunc(int64(max(size, 0)), int64(LearnMaxFactorBp), int64(FullSize)))
		if got < 0 || got > limit || (a.FactorBp <= FullSize && got > max(size, 0)) {
			t.Fatalf("#%d ApplyFactor(%d, %d) = %d", i, size, a.FactorBp, got)
		}
		ev := EventDayFactor(r.IntN(2) == 0, r.IntN(2) == 0)
		if w := WithEventDay(a, ev); w.FactorBp < LearnMinFactorBp || w.FactorBp > a.FactorBp || (ev < FullSize && w.FactorBp > ev) {
			t.Fatalf("#%d event %d: %+v → %+v", i, ev, a, w)
		}
	}
	if skips == 0 || shrinks == 0 || enlarges == 0 {
		t.Fatalf("not exercised: %d skips, %d shrinks, %d enlargements", skips, shrinks, enlarges)
	}
}

// TestCombineActionsBounds: combining never leaves the range, skips when any record skips,
// never enlarges when any shrinks and never exceeds the largest single factor.
func TestCombineActionsBounds(t *testing.T) {
	r := rand.New(rand.NewPCG(85, 3))
	for i := range 50_000 {
		as := make([]LearnAction, r.IntN(5))
		anySkip, anyShrink, maxF := false, false, FullSize
		for j := range as {
			as[j] = RecordAction(randomRecord(r))
			anySkip = anySkip || as[j].Skip
			anyShrink = anyShrink || as[j].FactorBp < FullSize
			maxF = max(maxF, as[j].FactorBp)
		}
		c := CombineActions(as)
		switch {
		case c.FactorBp < LearnMinFactorBp || c.FactorBp > LearnMaxFactorBp:
			t.Fatalf("#%d factor %d", i, c.FactorBp)
		case c.Skip != anySkip:
			t.Fatalf("#%d skip %v, any %v", i, c.Skip, anySkip)
		case anyShrink && c.FactorBp >= FullSize:
			t.Fatalf("#%d enlarged or kept despite a shrink: %+v from %+v", i, c, as)
		case c.FactorBp > maxF:
			t.Fatalf("#%d %d above the largest %d", i, c.FactorBp, maxF)
		}
	}
}
