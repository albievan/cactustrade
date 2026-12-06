package domain

import (
	"math/rand/v2"
	"testing"
	"time"
)

// wiOutcome is a closed long on instrument inst with net and no playbook or market (only the
// instrument record applies).
func wiOutcome(id int64, inst InstrumentID, net Cents, closed time.Time) TradeOutcome {
	return TradeOutcome{AccountID: "a", PositionID: id, Instrument: inst, Symbol: "S" + string(rune('A'+id%26)), Direction: Long, Net: net, Risk: 100, OpenedAt: closed.Add(-time.Hour), ClosedAt: closed}
}

// wiRecord is an instrument record of n trades with mean R meanBp.
func wiRecord(inst InstrumentID, n, meanBp int64) TrackRecord {
	return TrackRecord{Scope: ScopeInstrument, Key: LearnRefs(inst, "", "", "", "")[0].Key, N: n, SumRbp: n * meanBp}
}

func TestWhatIfApplyMode(t *testing.T) {
	recs := []TrackRecord{
		wiRecord(1, 20, -10_000), // score −20 000×20/40 = −0.5 R: skip
		wiRecord(2, 20, -2_000),  // score −1 000 bp: shrink to 100 % − 1 000×2 = 80 %
		wiRecord(3, 60, 6_000),   // score 4 500 bp with 60 trades: enlarge to 100 % + 2 000×5 000/7 500 = 113.33 %
		wiRecord(4, 5, -50_000),  // 5 trades: too few, keep
	}
	at := kt0
	trades := []WhatIfTrade{
		{Outcome: wiOutcome(1, 1, -500, at), Records: recs},
		{Outcome: wiOutcome(2, 2, 1_000, at.Add(time.Hour)), Records: recs},
		{Outcome: wiOutcome(3, 3, 900, at.Add(2*time.Hour)), Records: recs},
		{Outcome: wiOutcome(4, 4, 300, at.Add(3*time.Hour)), Records: recs},
		{Outcome: wiOutcome(5, 1, -700, at.Add(4*time.Hour)), Records: recs, Applied: true}, // sized already
		{Outcome: wiOutcome(6, 1, 50, at.Add(5*time.Hour))},                                 // no records yet: keep
		{Outcome: wiOutcome(1, 1, -500, at)},                                                // the same position again
	}
	got := WhatIfApplyMode(trades)
	if got.Trades != 6 || got.Actual != -500+1_000+900+300-700+50 {
		t.Fatalf("trades %d actual %d", got.Trades, got.Actual)
	}
	wantWhatIf := Cents(0 + 800 + 900*11_333/10_000 + 300 - 700 + 50)
	if got.WhatIf != wantWhatIf {
		t.Fatalf("what-if %d, want %d", got.WhatIf, wantWhatIf)
	}
	if got.Skipped != 1 || got.Shrunk != 1 || got.Enlarged != 1 || got.Kept != 2 || got.Applied != 1 || got.Changed != 3 {
		t.Fatalf("counts %+v", got)
	}
	if !got.From.Equal(at) || !got.To.Equal(at.Add(5*time.Hour)) {
		t.Fatalf("from %v to %v", got.From, got.To)
	}
	if len(got.Rows) != 3 || got.Rows[0].PositionID != 3 || got.Rows[0].Action != WhatIfEnlarge || got.Rows[0].FactorBp != 11_333 ||
		got.Rows[1].Action != WhatIfShrink || got.Rows[1].FactorBp != 8_000 || got.Rows[1].WhatIf != 800 ||
		got.Rows[2].Action != WhatIfSkip || got.Rows[2].WhatIf != 0 || got.Rows[2].Actual != -500 {
		t.Fatalf("rows %+v", got.Rows)
	}
}

func TestWhatIfApplyModeEmptyAndRowsBounded(t *testing.T) {
	if got := WhatIfApplyMode(nil); got.Trades != 0 || got.Actual != 0 || got.WhatIf != 0 || !got.From.IsZero() || got.Rows != nil {
		t.Fatalf("empty: %+v", got)
	}
	recs := []TrackRecord{wiRecord(1, 20, -10_000)}
	var ts []WhatIfTrade
	for i := range WhatIfMaxRows + 7 {
		ts = append(ts, WhatIfTrade{Outcome: wiOutcome(int64(i+1), 1, 10, kt0.Add(time.Duration(i)*time.Minute)), Records: recs})
	}
	got := WhatIfApplyMode(ts)
	if got.Changed != WhatIfMaxRows+7 || len(got.Rows) != WhatIfMaxRows || got.Rows[0].PositionID != WhatIfMaxRows+7 || got.WhatIf != 0 {
		t.Fatalf("bounded: changed %d rows %d first %+v", got.Changed, len(got.Rows), got.Rows[0])
	}
}

// Property: the what-if never moves a trade's result past what the factor bounds allow: a
// skip makes 0, otherwise the what-if is between 50 % and 150 % of the actual (same sign), and
// an applied or kept trade is unchanged; the totals are the sums of the rows' parts.
func TestWhatIfApplyModeBounds(t *testing.T) {
	r := rand.New(rand.NewPCG(2026, 1206))
	for range 3000 {
		var recs []TrackRecord
		for inst := InstrumentID(1); inst <= 4; inst++ {
			recs = append(recs, wiRecord(inst, r.Int64N(80), r.Int64N(40_000)-20_000))
		}
		tr := WhatIfTrade{Outcome: wiOutcome(1, InstrumentID(r.IntN(5)+1), Cents(r.Int64N(200_000)-100_000), kt0), Records: recs, Applied: r.IntN(4) == 0}
		action, factor, net := whatIfTrade(tr)
		a := int64(tr.Outcome.Net)
		switch action {
		case WhatIfSkip:
			if net != 0 {
				t.Fatalf("skip makes %d", net)
			}
		case WhatIfApplied, WhatIfKeep:
			if int64(net) != a || factor != FullSize {
				t.Fatalf("%s changed %d to %d", action, a, net)
			}
		default:
			lo, hi := a/2, a*3/2
			if a < 0 {
				lo, hi = hi, lo
			}
			if int64(net) < lo-1 || int64(net) > hi+1 || factor < LearnMinFactorBp || factor > LearnMaxFactorBp {
				t.Fatalf("%s factor %d: %d → %d", action, factor, a, net)
			}
		}
		if tr.Applied && action != WhatIfApplied {
			t.Fatal("an applied trade was changed")
		}
	}
}

func TestVersionAt(t *testing.T) {
	vs := []KnowledgeVersion{
		{Seq: 2, CreatedAt: kt0.Add(time.Hour)},
		{Seq: 1, CreatedAt: kt0},
		{Seq: 3, CreatedAt: kt0.Add(time.Hour)}, // same time, higher seq
		{Seq: 4, CreatedAt: kt0.Add(3 * time.Hour)},
	}
	if _, ok := VersionAt(vs, kt0.Add(-time.Second)); ok {
		t.Fatal("a version before the first")
	}
	for _, c := range []struct {
		at   time.Time
		want int64
	}{{kt0, 1}, {kt0.Add(30 * time.Minute), 1}, {kt0.Add(time.Hour), 3}, {kt0.Add(2 * time.Hour), 3}, {kt0.Add(5 * time.Hour), 4}} {
		if v, ok := VersionAt(vs, c.at); !ok || v.Seq != c.want {
			t.Errorf("at %v: %d %v, want %d", c.at, v.Seq, ok, c.want)
		}
	}
}
