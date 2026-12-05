package domain

import (
	"math/rand/v2"
	"testing"
	"time"
)

func goodLong(id int64, inst InstrumentID) Position {
	return Position{ID: id, Instrument: inst, OpenRate: 100_000_000, StopLossRate: 97_000_000, RealAsset: true, Long: true, Leverage: 1, Amount: 10_000, OpenedAt: t0.Add(-time.Hour)}
}

func goodShort(id int64, inst InstrumentID) Position {
	return Position{ID: id, Instrument: inst, OpenRate: 100_000_000, StopLossRate: 103_000_000, CFD: true, Leverage: 1, Amount: 10_000}
}

func TestExitsDueTable(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	tests := []struct {
		name string
		pos  Position
		sess MarketSession
		now  time.Time
		want ExitReason
	}{
		{"long in session", goodLong(1, 1), open, t0, ""},
		{"short in session", goodShort(1, 1), open, t0, ""},
		{"close-11 min", goodLong(1, 1), open, cl.Add(-11 * time.Minute), ""},
		{"close-10 min", goodLong(1, 1), open, cl.Add(-10 * time.Minute), ExitFlatten},
		{"after the close", goodShort(1, 1), open, cl.Add(time.Hour), ExitFlatten},
		{"short before the open", goodShort(1, 1), open, open.Open.Add(-time.Minute), ExitFlatten},
		{"short on a holiday", goodShort(1, 1), MarketSession{Known: true}, t0, ExitFlatten},
		{"short close-10 min at a loss", func() Position { p := goodShort(1, 1); p.UnrealisedPnL = -500; return p }(), open, cl.Add(-10 * time.Minute), ExitFlatten},
		// D84: a long is closed by the session rule only at no loss, never while its market is shut
		{"long before the open", goodLong(1, 1), open, open.Open.Add(-time.Minute), ""},
		{"long on a holiday", goodLong(1, 1), MarketSession{Known: true}, t0, ""},
		{"long after the close", goodLong(1, 1), open, cl.Add(time.Minute), ""},
		{"long close-10 min at a loss", func() Position { p := goodLong(1, 1); p.UnrealisedPnL = -1; return p }(), open, cl.Add(-10 * time.Minute), ""},
		{"long close-10 min at exactly no loss", goodLong(1, 1), open, cl.Add(-10 * time.Minute), ExitFlatten},
		{"long close-10 min, P&L not reported", func() Position { p := goodLong(1, 1); p.PnLUnknown = true; return p }(), open, cl.Add(-10 * time.Minute), ""},
		{"carried long, P&L not reported", func() Position {
			p := goodLong(1, 1)
			p.OpenedAt, p.PnLUnknown = open.Open.Add(-20*time.Hour), true
			return p
		}(), open, t0, ""},
		{"long opened at an unknown time, mid-session", func() Position { p := goodLong(1, 1); p.OpenedAt = time.Time{}; return p }(), open, t0, ""},
		{"carried long back to no loss", func() Position { p := goodLong(1, 1); p.OpenedAt = open.Open.Add(-20 * time.Hour); return p }(), open, t0, ExitRecovered},
		{"carried long still at a loss", func() Position {
			p := goodLong(1, 1)
			p.OpenedAt = open.Open.Add(-20 * time.Hour)
			p.UnrealisedPnL = -300
			return p
		}(), open, t0, ""},
		{"carried long at a loss on a holiday", func() Position {
			p := goodLong(1, 1)
			p.OpenedAt = t0.Add(-48 * time.Hour)
			p.UnrealisedPnL = -300
			return p
		}(), MarketSession{Known: true}, t0, ""},
		{"long at a loss without a stop", func() Position { p := goodLong(1, 1); p.StopLossRate, p.UnrealisedPnL = 0, -300; return p }(), open, cl.Add(time.Hour), ExitNoStop},
		{"unknown market or calendar error", goodLong(1, 1), MarketSession{}, t0, ExitNoSession},
		{"long at a loss, calendar error", func() Position { p := goodLong(1, 1); p.UnrealisedPnL = -300; return p }(), MarketSession{}, t0, ExitNoSession},
		{"leverage 2", func() Position { p := goodLong(1, 1); p.Leverage = 2; return p }(), open, t0, ExitNonConforming},
		{"CFD long", func() Position { p := goodLong(1, 1); p.RealAsset, p.CFD = false, true; return p }(), open, t0, ExitNonConforming},
		{"long without stop", func() Position { p := goodLong(1, 1); p.StopLossRate = 0; return p }(), open, t0, ExitNoStop},
		{"long stop above the open", func() Position { p := goodLong(1, 1); p.StopLossRate = p.OpenRate; return p }(), open, t0, ExitStopWrongSide},
		{"short stop below the open", func() Position { p := goodShort(1, 1); p.StopLossRate = p.OpenRate - 1; return p }(), open, t0, ExitStopWrongSide},
		{"non-conforming beats flatten", func() Position { p := goodShort(1, 1); p.Leverage = 5; return p }(), MarketSession{}, t0, ExitNonConforming},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExitsDue([]Position{tt.pos}, map[InstrumentID]MarketSession{1: tt.sess}, tt.now, DefaultRiskLimits, true)
			switch {
			case tt.want == "" && len(got) != 0:
				t.Fatalf("exits = %+v, want none", got)
			case tt.want != "" && (len(got) != 1 || got[0].Reason != tt.want || got[0].PositionID != 1 || got[0].Instrument != 1 || got[0].Detail == ""):
				t.Fatalf("exits = %+v, want %s", got, tt.want)
			}
		})
	}
	// a position whose instrument has no session entry at all is due
	if got := ExitsDue([]Position{goodLong(4, 77)}, map[InstrumentID]MarketSession{1: open}, t0, DefaultRiskLimits, true); len(got) != 1 || got[0].Reason != ExitNoSession {
		t.Fatalf("missing session: %+v", got)
	}
	// limits that would not validate never flatten later than the default
	l := DefaultRiskLimits
	l.FlattenBeforeClose = 0
	if got := ExitsDue([]Position{goodLong(1, 1)}, map[InstrumentID]MarketSession{1: open}, cl.Add(-10*time.Minute), l, true); len(got) != 1 {
		t.Fatal("a zero flatten time must fall back to the default")
	}
}

// TestExitsDue (property): for any now at or after close − FlattenBeforeClose every position
// is due; every non-conforming position is always due; a conforming position with a sound
// stop in an open session well before the flatten time never is.
func TestExitsDue(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	exercised := map[ExitReason]int{}
	for range 5_000 {
		l := DefaultRiskLimits
		l.FlattenBeforeClose = time.Duration(5+r.IntN(116)) * time.Minute
		openAt := t0.Add(-time.Duration(r.IntN(10*60)) * time.Minute)
		closeAt := openAt.Add(time.Duration(180+r.IntN(400)) * time.Minute)
		sessions := map[InstrumentID]MarketSession{}
		var positions []Position
		for i := range 1 + r.IntN(8) {
			inst := InstrumentID(1 + r.IntN(4))
			var p Position
			if r.IntN(2) == 0 {
				p = goodLong(int64(i+1), inst)
			} else {
				p = goodShort(int64(i+1), inst)
			}
			switch r.IntN(10) {
			case 0:
				p.Leverage = 1 + r.IntN(5)
			case 1:
				p.RealAsset, p.CFD = r.IntN(2) == 0, r.IntN(2) == 0
			case 2:
				p.Long = !p.Long
			case 3:
				p.StopLossRate = Micros(r.Int64N(200_000_000))
			case 4:
				p.StopLossRate = 0
			}
			p.UnrealisedPnL = Cents(r.IntN(3)-1) * 100
			p.PnLUnknown = r.IntN(8) == 0
			p.OpenedAt = openAt.Add(time.Duration(r.IntN(4*60)-2*60) * time.Minute)
			positions = append(positions, p)
			switch r.IntN(12) {
			case 0: // no entry: unknown market
			case 1:
				sessions[inst] = MarketSession{Known: true}
			default:
				sessions[inst] = MarketSession{Known: true, Trading: true, Open: openAt, Close: closeAt}
			}
		}
		now := closeAt.Add(time.Duration(r.Int64N(int64(12*time.Hour))) - 9*time.Hour)
		exits := ExitsDue(positions, sessions, now, l, true)
		due := map[int64]ExitReason{}
		for _, e := range exits {
			if _, dup := due[e.PositionID]; dup {
				t.Fatalf("position %d listed twice", e.PositionID)
			}
			due[e.PositionID] = e.Reason
			exercised[e.Reason]++
		}
		for _, p := range positions {
			reason, isDue := due[p.ID]
			s := sessions[p.Instrument]
			soundStop := p.StopLossRate > 0 && ((p.Long && p.StopLossRate < p.OpenRate) || (!p.Long && p.StopLossRate > p.OpenRate))
			soundLong := p.Long && p.Conforms() && soundStop && s.Known
			inSession := s.Trading && !now.Before(s.Open) && now.Before(s.Close)
			switch {
			case soundLong && (p.UnrealisedPnL < 0 || p.PnLUnknown || !inSession) && isDue:
				t.Fatalf("D84: long %+v at a loss or in a shut market closed (%s) at %s", p, reason, now)
			case soundLong && inSession && p.UnrealisedPnL >= 0 && !p.PnLUnknown && !now.Before(closeAt.Add(-l.FlattenBeforeClose)) && reason != ExitFlatten:
				t.Fatalf("D84: long %+v at no loss not flattened at %s (%q)", p, now, reason)
			case soundLong && inSession && p.UnrealisedPnL >= 0 && !p.PnLUnknown && p.OpenedAt.Before(s.Open) && !isDue:
				t.Fatalf("D84: carried long %+v at no loss not closed at %s", p, now)
			case !soundLong && !now.Before(closeAt.Add(-l.FlattenBeforeClose)) && !isDue:
				t.Fatalf("position %+v not due at %s (close %s, flatten %s)", p, now, closeAt, l.FlattenBeforeClose)
			case !p.Conforms() && reason != ExitNonConforming:
				t.Fatalf("non-conforming position %+v: reason %q", p, reason)
			case p.Conforms() && soundStop && s.Known && s.Trading && !now.Before(s.Open) &&
				now.Before(s.Close.Add(-l.FlattenBeforeClose)) && isDue && (!p.Long || reason != ExitRecovered || !p.OpenedAt.Before(s.Open)):
				t.Fatalf("sound position %+v due (%s) at %s", p, reason, now)
			}
		}
		if len(exits) == 0 {
			exercised[""]++
		}
	}
	for _, r := range []ExitReason{ExitNonConforming, ExitNoStop, ExitStopWrongSide, ExitNoSession, ExitFlatten, ExitRecovered, ""} {
		if exercised[r] < 50 {
			t.Fatalf("reason %q exercised only %d times: %v", r, exercised[r], exercised)
		}
	}
}

func TestSessionExitsDue(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	ap := func(id int64, inst InstrumentID) AgentPosition {
		return AgentPosition{AccountID: "a", PositionID: id, Instrument: inst, Direction: Long}
	}
	closed := ap(9, 1)
	closed.ClosedAt = t0
	tests := []struct {
		name string
		sess MarketSession
		now  time.Time
		l    RiskLimits
		want ExitReason
	}{
		{"in session", open, t0, DefaultRiskLimits, ""},
		{"close-11 min", open, cl.Add(-11 * time.Minute), DefaultRiskLimits, ""},
		{"close-10 min", open, cl.Add(-10 * time.Minute), DefaultRiskLimits, ExitFlatten},
		{"before the open", open, open.Open.Add(-time.Second), DefaultRiskLimits, ExitFlatten},
		{"holiday", MarketSession{Known: true}, t0, DefaultRiskLimits, ExitFlatten},
		{"unknown", MarketSession{}, t0, DefaultRiskLimits, ExitNoSession},
		{"invalid flatten falls back to 10 min", open, cl.Add(-10 * time.Minute), RiskLimits{}, ExitFlatten},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SessionExitsDue([]AgentPosition{ap(1, 1), closed}, map[InstrumentID]MarketSession{1: tt.sess}, tt.now, tt.l, false)
			switch {
			case tt.want == "" && len(got) != 0:
				t.Fatalf("exits = %+v, want none", got)
			case tt.want != "" && (len(got) != 1 || got[0].Reason != tt.want || got[0].PositionID != 1 || got[0].Detail == ""):
				t.Fatalf("exits = %+v, want %s", got, tt.want)
			}
		})
	}
}

// TestSessionExitsDueHoldsLongs (D84): without a portfolio read an eToro long's P&L is not
// known, so only an unknown session closes it; a short is flattened as before.
func TestSessionExitsDueHoldsLongs(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	long := AgentPosition{AccountID: "a", PositionID: 1, Instrument: 1, Direction: Long}
	short := AgentPosition{AccountID: "a", PositionID: 2, Instrument: 1, Direction: Short}
	got := SessionExitsDue([]AgentPosition{long, short}, map[InstrumentID]MarketSession{1: open}, cl.Add(-5*time.Minute), DefaultRiskLimits, true)
	if len(got) != 1 || got[0].PositionID != 2 || got[0].Reason != ExitFlatten {
		t.Fatalf("flatten = %+v", got)
	}
	got = SessionExitsDue([]AgentPosition{long}, map[InstrumentID]MarketSession{}, t0, DefaultRiskLimits, true)
	if len(got) != 1 || got[0].Reason != ExitNoSession {
		t.Fatalf("unknown session = %+v", got)
	}
}

// TestLongsHeld: the activity log hears of every long D84 keeps open, and of no other.
func TestLongsHeld(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	losing := goodLong(1, 1)
	losing.UnrealisedPnL = -250
	winning := goodLong(2, 1)
	noStop := goodLong(3, 1)
	noStop.StopLossRate, noStop.UnrealisedPnL = 0, -1
	short := goodShort(4, 1)
	short.UnrealisedPnL = -1
	ps := []Position{losing, winning, noStop, short}
	sess := map[InstrumentID]MarketSession{1: open}
	held := LongsHeld(ps, sess, cl.Add(-5*time.Minute), RiskLimits{}, true)
	if len(held) != 1 || held[0].PositionID != 1 || held[0].Why == "" {
		t.Fatalf("held at the flatten time = %+v", held)
	}
	if held := LongsHeld(ps, sess, t0, DefaultRiskLimits, true); len(held) != 0 {
		t.Fatalf("held mid-session = %+v", held)
	}
	shut := LongsHeld(ps, map[InstrumentID]MarketSession{1: {Known: true}}, t0, DefaultRiskLimits, true)
	if len(shut) != 2 || shut[0].PositionID != 1 || shut[1].PositionID != 2 {
		t.Fatalf("held while shut = %+v", shut)
	}
	if held := LongsHeld(ps, map[InstrumentID]MarketSession{}, t0, DefaultRiskLimits, true); len(held) != 0 {
		t.Fatalf("unknown session = %+v", held)
	}
}

// TestExitsDueCloseLongsAtLoss (D85): with the lever on "close even at a loss" a long is
// flattened like a short, whatever its P&L, and nothing is reported held.
func TestExitsDueCloseLongsAtLoss(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	losing := goodLong(1, 1)
	losing.UnrealisedPnL = -400
	sess := map[InstrumentID]MarketSession{1: open}
	for _, tt := range []struct {
		name string
		now  time.Time
		sess map[InstrumentID]MarketSession
		hold bool
		want ExitReason
	}{
		{"held at the flatten time", cl.Add(-10 * time.Minute), sess, true, ""},
		{"closed at the flatten time", cl.Add(-10 * time.Minute), sess, false, ExitFlatten},
		{"closed after the close", cl.Add(time.Hour), sess, false, ExitFlatten},
		{"closed on a holiday", t0, map[InstrumentID]MarketSession{1: {Known: true}}, false, ExitFlatten},
		{"in session: not due either way", t0, sess, false, ""},
	} {
		got := ExitsDue([]Position{losing}, tt.sess, tt.now, DefaultRiskLimits, tt.hold)
		if (tt.want == "" && len(got) != 0) || (tt.want != "" && (len(got) != 1 || got[0].Reason != tt.want)) {
			t.Errorf("%s: %+v, want %q", tt.name, got, tt.want)
		}
	}
	if held := LongsHeld([]Position{losing}, sess, cl.Add(-10*time.Minute), DefaultRiskLimits, false); held != nil {
		t.Errorf("held with the lever on close: %+v", held)
	}
}

func TestHeldPastClose(t *testing.T) {
	cl := t0.Add(2 * time.Hour)
	open := MarketSession{Known: true, Trading: true, Open: t0.Add(-5 * time.Hour), Close: cl}
	today := goodLong(1, 1) // opened in this session
	carried := goodLong(2, 1)
	carried.OpenedAt = open.Open.Add(-20 * time.Hour)
	for _, tt := range []struct {
		name string
		p    Position
		s    MarketSession
		now  time.Time
		want bool
	}{
		{"today's long in session", today, open, t0, false},
		{"today's long after the close", today, open, cl, true},
		{"carried long in session", carried, open, t0, true},
		{"long on a holiday", today, MarketSession{Known: true}, t0, true},
		{"long, market unknown", today, MarketSession{}, t0, true},
		{"short after the close", goodShort(3, 1), open, cl, false},
	} {
		if got := HeldPastClose(tt.p, tt.s, tt.now); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
