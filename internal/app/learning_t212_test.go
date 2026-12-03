package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Trading 212 practice outcomes (PLAN 85.15): learning on a Trading 212 practice account from
// cactusTrade's own closed positions (a buy, then stops and sales of what it bought) and
// their fills in the order history, in the account currency.

// ownerHistory is Trading 212 listing, besides cactusTrade's orders, the owner's own buy and
// sale of the same ticker made by hand (they are never ours and never learnt from).
type ownerHistory struct {
	ports.T212Broker
	at time.Time
}

func (o ownerHistory) History(ctx context.Context, ticker, cursor string) (domain.T212HistoryPage, error) {
	p, err := o.T212Broker.History(ctx, ticker, cursor)
	if err != nil || cursor != "" {
		return p, err
	}
	own := []domain.BrokerOrder{
		{
			ID: 777_002, Ticker: barc, Side: domain.T212Sell, Type: domain.T212Market, Quantity: 2 * oneShare, FilledQuantity: 2 * oneShare,
			FillPrice: 210_000_000, FillID: 1, FillValue: 4_20, FillCurrency: "GBP", Status: "FILLED", State: domain.OrderFilled, Final: true,
			InitiatedFrom: "WEB", CreatedAt: o.at.Add(-time.Hour),
		},
		{
			ID: 777_001, Ticker: barc, Side: domain.T212Buy, Type: domain.T212Market, Quantity: 10 * oneShare, FilledQuantity: 10 * oneShare,
			FillPrice: 190_000_000, FillID: 2, FillValue: 19_00, FillCurrency: "GBP", Status: "FILLED", State: domain.OrderFilled, Final: true,
			InitiatedFrom: "WEB", CreatedAt: o.at.Add(-2 * time.Hour),
		},
	}
	p.Orders = append(own, p.Orders...)
	return p, nil
}

// t212Decision stores the decision that opened the position of request id req: entry 200 p,
// stop 194 p (3 % below).
func (x *t212X) t212Decision(t *testing.T, req string) {
	t.Helper()
	d := domain.Decision{
		ID: "dec-" + req, AccountID: x.a.ID, At: x.clock.Now(),
		Signal: domain.DecisionSignal{
			Instrument: 1, Symbol: "BARC.L", Direction: domain.Long, Playbook: "trend_breakout", Entry: 200_000_000, StopLoss: 194_000_000,
			TakeProfit: 212_000_000, SuggestedSize: 6_12, RegimeProbs: map[domain.Regime]float64{domain.RegimeTrending: 0.8, domain.RegimeChoppy: 0.2},
		},
		Risk: domain.DecisionRisk{Allowed: true, Size: 6_12}, Outcome: domain.DecisionOrdered, OrderRequestID: req,
	}
	if err := x.store.Decisions().Add(x.ctx, d); err != nil {
		t.Fatal(err)
	}
}

// boughtT212 buys 3 BARC at 200 p (request req-1, its decision logged) with its stop, and
// returns the position and the stop.
func (x *t212X) boughtT212(t *testing.T) (domain.AgentPosition, domain.Order) {
	t.Helper()
	x.t212Decision(t, "req-1")
	o, err := x.place(t, "req-1")
	if err != nil || o.State != domain.OrderFilled {
		t.Fatalf("buy %+v %v", o, err)
	}
	return x.position(t, o.EtoroOrderID), x.orders(t, domain.OrderStop)[0]
}

// partialStopThenSale fills 1 share of the stop at 194 p and sells the other 2 at 206 p.
func (x *t212X) partialStopThenSale(t *testing.T, ap domain.AgentPosition, st domain.Order) {
	t.Helper()
	if !x.sim.FillPart(st.EtoroOrderID, oneShare) {
		t.Fatal("no stop to fill")
	}
	x.sim.Prices[barc] = 206_000_000
	if _, err := x.svc.closeT212Position(x.ctx, x.a, ap, "flatten", t212ClosePolls); err != nil {
		t.Fatal(err)
	}
	if got := x.position(t, ap.PositionID); got.Open() || got.Sold != 3*oneShare {
		t.Fatalf("position %+v", got)
	}
}

// afterClose moves the clock past the LSE close + 30 minutes.
func (x *t212X) afterClose() {
	x.clock.Advance(time.Date(2026, 11, 23, 17, 30, 0, 0, time.UTC).Sub(x.clock.Now()))
}

// brokerCalls are the Trading 212 order calls made so far (Places, Cancels).
func (x *t212X) brokerCalls() [2]int { return [2]int{x.sim.Places, len(x.sim.CancelIDs)} }

func (x *t212X) storedOutcomes(t *testing.T) []domain.TradeOutcome {
	t.Helper()
	os, err := x.store.Knowledge().Outcomes(x.ctx, x.a.ID, time.Time{}, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return os
}

// TestT212LearnOutcome: a closed Trading 212 position of ours — a stop that filled 1 of the 3
// shares, then a sale of the other 2 — gives one outcome with the fills in the account
// currency and the risk as for eToro; the owner's own orders in the same ticker and a closed
// position whose buy is not ours give none; learning writes a version and makes no order call.
func TestT212LearnOutcome(t *testing.T) {
	x := newT212X(t)
	x.ownerHolds10()
	ap, st := x.boughtT212(t)
	x.partialStopThenSale(t, ap, st)
	// A closed position recorded without a buy order of ours (e.g. adopted with nothing to
	// join): skipped, never learnt from.
	stray := domain.AgentPosition{
		AccountID: x.a.ID, PositionID: 4_242, OpenRequestID: "req-stray", Instrument: 1, Direction: domain.Long,
		OpenedAt: x.clock.Now().Add(-time.Hour), ClosedAt: x.clock.Now(), Ticker: barc, Quantity: 2 * oneShare,
	}
	if err := x.store.AgentPositions().Add(x.ctx, stray); err != nil {
		t.Fatal(err)
	}
	x.afterClose()
	x.svc.d.T212 = ownerHistory{T212Broker: x.sim, at: x.clock.Now()}
	calls, orders := x.brokerCalls(), len(x.orders(t, ""))
	r, err := x.svc.Learn(x.ctx, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Learned() || !slices.Equal(r.Positions, []int64{ap.PositionID}) || r.Skipped[domain.SkipFillMismatch] != 1 || len(r.Skipped) != 1 {
		t.Fatalf("run %+v", r)
	}
	if x.brokerCalls() != calls || len(x.orders(t, "")) != orders || len(x.sim.Violations) != 0 {
		t.Fatalf("learning traded: calls %v → %v, orders %d → %d, violations %v", calls, x.brokerCalls(), orders, len(x.orders(t, "")), x.sim.Violations)
	}
	os := x.storedOutcomes(t)
	if len(os) != 1 {
		t.Fatalf("outcomes %+v", os)
	}
	// Bought 3 × 200 p = 600 p; sold 1 × 194 + 2 × 206 = 606 p: net 6 p. Risk 600 × 6/200 = 18 p.
	o := os[0]
	if o.PositionID != ap.PositionID || o.DecisionID != "dec-req-1" || o.Invested != 6_00 || o.Net != 6 || o.Risk != 18 || o.Rbp != 3_333 ||
		o.Open != 200_000_000 || o.Close != 202_000_000 || o.Stop != 194_000_000 || o.Market != domain.MarketLSE ||
		o.Direction != domain.Long || o.Regime != domain.RegimeTrending || !o.LearnedAt.Equal(r.Version.CreatedAt) {
		t.Fatalf("outcome %+v", o)
	}
	recs, err := x.store.Knowledge().Records(x.ctx, x.a.ID, r.Version.ID)
	if err != nil || len(recs) != 3 {
		t.Fatalf("records %+v %v", recs, err)
	}
	for _, rec := range recs {
		if rec.N != 1 || rec.SumRbp != 3_333 || rec.SumNet != 6 {
			t.Fatalf("record %+v", rec)
		}
	}
	if audited(x.env, "knowledge.learn") != 1 || !x.hasEvent(t, "knowledge.learned") {
		t.Fatal("not audited or announced")
	}
	if held := x.sim.Held[barc].Quantity; held != 10*oneShare {
		t.Fatalf("%s held, want the owner's 10", held)
	}
	// Learnt once: the next close folds nothing new.
	x.clock.Advance(24 * time.Hour)
	r2, err := x.svc.Learn(x.ctx, x.a.ID)
	if err != nil || !r2.Learned() || len(r2.Positions) != 0 || r2.Version.Seq != 2 || x.brokerCalls() != calls {
		t.Fatalf("second run %+v %v", r2, err)
	}
}

// TestT212LearnFX (D75): a USD share on the GBP practice account — the cost and the proceeds
// are the fills' values in pence (the conversion fee included), the prices stay in dollars.
func TestT212LearnFX(t *testing.T) {
	x := newT212X(t)
	x.sim.Catalogue = slices.Clone(x.sim.Catalogue)
	x.sim.Catalogue[slices.IndexFunc(x.sim.Catalogue, func(i domain.T212Instrument) bool { return i.Ticker == barc })].Currency = "USD"
	x.sim.FXRate = 80_000_000 // 80 p per dollar
	ap, _ := x.boughtT212(t)
	x.sim.Prices[barc] = 206_000_000
	if _, err := x.svc.closeT212Position(x.ctx, x.a, ap, "flatten", t212ClosePolls); err != nil {
		t.Fatal(err)
	}
	x.afterClose()
	calls := x.brokerCalls()
	r, err := x.svc.Learn(x.ctx, x.a.ID)
	if err != nil || !r.Learned() || !slices.Equal(r.Positions, []int64{ap.PositionID}) || x.brokerCalls() != calls {
		t.Fatalf("run %+v %v", r, err)
	}
	// Cost 3 × $200 × 80 p = 48 000 p + 0.15 % = 48 072 p; proceeds 3 × $206 × 80 p = 49 440 p.
	o := x.storedOutcomes(t)[0]
	if o.Invested != 480_72 || o.Net != 13_68 || o.Risk != 14_42 || o.Rbp != 9_486 || o.Open != 200_000_000 || o.Close != 206_000_000 {
		t.Fatalf("outcome %+v", o)
	}
}

// TestT212LearnFailsClosed: a history that cannot be read, or an account summary without a
// currency, stores nothing and keeps the previous version; an empty run (nothing closed)
// reads nothing from Trading 212.
func TestT212LearnFailsClosed(t *testing.T) {
	t.Run("history unreadable", func(t *testing.T) {
		x := newT212X(t)
		ap, st := x.boughtT212(t)
		x.partialStopThenSale(t, ap, st)
		x.afterClose()
		x.sim.ReadErr = errors.New("HTTP 503")
		r, err := x.svc.Learn(x.ctx, x.a.ID)
		if err == nil || r.Learned() || len(x.storedOutcomes(t)) != 0 {
			t.Fatalf("run %+v %v", r, err)
		}
		if _, err := x.store.Knowledge().LatestVersion(x.ctx, x.a.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a version was stored: %v", err)
		}
	})
	t.Run("nothing closed: no Trading 212 read", func(t *testing.T) {
		x := newT212X(t)
		x.afterClose()
		reads := x.sim.Reads
		r, err := x.svc.Learn(x.ctx, x.a.ID)
		if err != nil || !r.Learned() || len(r.Positions) != 0 || x.sim.Reads != reads {
			t.Fatalf("run %+v %v (reads %d → %d)", r, err, reads, x.sim.Reads)
		}
	})
	t.Run("no Trading 212 client", func(t *testing.T) {
		x := newT212X(t)
		x.afterClose()
		x.svc.d.T212 = nil
		r, err := x.svc.Learn(x.ctx, x.a.ID)
		if err != nil || r.Learned() || !strings.Contains(r.Why, "Trading 212 client is not configured") {
			t.Fatalf("run %+v %v", r, err)
		}
	})
}

// TestT212LearnAllAndNow: the learn loop learns on the Trading 212 practice account and never
// on the real one (D41 g); learn now works there too.
func TestT212LearnAllAndNow(t *testing.T) {
	x := newT212X(t)
	ap, st := x.boughtT212(t)
	x.partialStopThenSale(t, ap, st)
	x.afterClose()
	calls := x.brokerCalls()
	runs, err := x.svc.LearnAll(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var practice bool
	for _, r := range runs {
		switch r.AccountID {
		case x.t212Rl.ID:
			t.Fatalf("the real Trading 212 account learnt: %+v", r)
		case x.a.ID:
			practice = r.Learned() && slices.Equal(r.Positions, []int64{ap.PositionID})
		}
	}
	if !practice || x.brokerCalls() != calls {
		t.Fatalf("runs %+v", runs)
	}
	if r, err := x.svc.Learn(x.ctx, x.t212Rl.ID); err != nil || r.Learned() || !strings.Contains(r.Why, "Trading 212 practice accounts") {
		t.Fatalf("real account %+v %v", r, err)
	}
	r, err := x.svc.LearnNow(x.ctx, x.owner, x.a.ID)
	if err != nil || !r.Learned() || r.Version.Seq != 2 || len(r.Positions) != 0 || r.Version.By != x.owner.UserID || x.brokerCalls() != calls {
		t.Fatalf("learn now %+v %v", r, err)
	}
	if _, err := x.svc.LearnNow(x.ctx, x.owner, x.t212Rl.ID); err == nil {
		t.Fatal("learn now on the real Trading 212 account")
	}
}
