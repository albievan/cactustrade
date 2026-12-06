package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// ledgerSetup buys 3 BARC (with its stop), lets the fill age past FillVisibleAfter, and has
// the holder buy handBuy by hand; one supervisor pass counts the hand buy.
func ledgerSetup(t *testing.T, handBuy domain.Micros) (*t212X, domain.AgentPosition) {
	t.Helper()
	x := newT212X(t)
	o, err := x.place(t, "req-1")
	if err != nil {
		t.Fatal(err)
	}
	x.clock.Advance(domain.FillVisibleAfter + time.Minute)
	if handBuy > 0 {
		x.sim.HandBuy(barc, handBuy)
		x.supervise(t)
	}
	return x, x.position(t, o.EtoroOrderID)
}

func (x *t212X) supervise(t *testing.T) SupervisorReport {
	t.Helper()
	rep, err := x.svc.Supervise(x.ctx, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func (x *t212X) ledger(t *testing.T) domain.T212TickerLedger {
	t.Helper()
	l, err := x.svc.t212LedgerOf(x.ctx, x.a.ID, barc)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (x *t212X) held(t *testing.T) domain.Micros {
	t.Helper()
	return x.sim.Held[barc].Quantity
}

// TestT212HandBuyRaisesHolderFloor (97.8): a hand buy in a ticker of ours is the holder's:
// the ledger counts it, an event says so, and the holder keeps it whatever cactusTrade sells.
func TestT212HandBuyRaisesHolderFloor(t *testing.T) {
	x, ap := ledgerSetup(t, 5*oneShare)
	if l := x.ledger(t); l.Holder != 5*oneShare || l.Taken != 0 || l.Seen != 8*oneShare || l.Version == 0 {
		t.Fatalf("ledger %+v", l)
	}
	if !x.hasEvent(t, "position.hand_trade") {
		t.Fatalf("events %v", x.events(t))
	}
	if _, err := x.svc.closeT212Position(x.ctx, x.a, ap, "flatten", t212ClosePolls); err != nil {
		t.Fatal(err)
	}
	if x.held(t) != 5*oneShare || x.position(t, ap.PositionID).Open() {
		t.Fatalf("held %s, position %+v", x.held(t), x.position(t, ap.PositionID))
	}
	x.sound(t)
}

// TestT212HandSaleCapsOurSale (97.8, Q1): a hand sale in a shared ticker takes cactusTrade's
// shares first; its sale is capped at what is left (never the holder's), and its position is
// released once the rest is sold.
func TestT212HandSaleCapsOurSale(t *testing.T) {
	x, ap := ledgerSetup(t, 5*oneShare)
	x.sim.HandSell(barc, 2*oneShare) // 8 → 6: 2 of cactusTrade's 3 by Q1
	o, err := x.svc.closeT212Position(x.ctx, x.a, ap, "flatten", t212ClosePolls)
	if err != nil || o.Quantity != oneShare || o.State != domain.OrderFilled {
		t.Fatalf("sale %+v %v", o, err)
	}
	if x.held(t) != 5*oneShare {
		t.Fatalf("held %s, want the holder's 5", x.held(t))
	}
	if got := x.position(t, ap.PositionID); got.Open() {
		t.Fatalf("position %+v not released", got)
	}
	if l := x.ledger(t); l.Holder != 5*oneShare {
		t.Fatalf("ledger %+v", l)
	}
	x.sound(t)
}

// TestT212StopResizedAfterHandSale (97.8): after a hand sale took some of cactusTrade's
// shares, its stop (resting on all 3) could sell the holder's: it is cancelled and placed
// again at what is left; when it fires the holder keeps theirs.
func TestT212StopResizedAfterHandSale(t *testing.T) {
	x, ap := ledgerSetup(t, 5*oneShare)
	old := x.activeStops(t)
	if len(old) != 1 || old[0].Quantity != 3*oneShare {
		t.Fatalf("stops %+v", old)
	}
	x.sim.HandSell(barc, 2*oneShare)
	x.clock.Advance(time.Minute)
	x.supervise(t)
	stops := x.activeStops(t)
	if len(stops) != 1 || stops[0].ID == old[0].ID || stops[0].Quantity != oneShare || !slices.Contains(x.sim.CancelIDs, old[0].ID) {
		t.Fatalf("stops %+v, cancels %v", stops, x.sim.CancelIDs)
	}
	if !x.hasEvent(t, "order.stop_resized") || !x.position(t, ap.PositionID).Open() {
		t.Fatalf("events %v", x.events(t))
	}
	if x.sim.TriggerStop(barc, 190_000_000) != 1 {
		t.Fatal("the stop did not fire")
	}
	x.clock.Advance(time.Minute)
	x.supervise(t)
	if x.held(t) != 5*oneShare || x.position(t, ap.PositionID).Open() {
		t.Fatalf("held %s, position %+v", x.held(t), x.position(t, ap.PositionID))
	}
	x.sound(t)
}

// TestT212UndecidableTickerHeld (97.8): a reading that cannot be decided — here every share
// of cactusTrade's gone while its stop is listed nowhere (it fired, or the holder sold them)
// — changes nothing and sells nothing; after T212UndecidedHoldAfter the ticker is held for a
// person (no buy in it); its exits stay capped.
func TestT212UndecidableTickerHeld(t *testing.T) {
	x, ap := ledgerSetup(t, 5*oneShare)
	nh := &noHistory{T212Broker: x.sim, hide: true}
	x.svc.d.T212 = nh
	if x.sim.TriggerStop(barc, 190_000_000) != 1 {
		t.Fatal("the stop did not fire")
	}
	before := x.ledger(t)
	x.supervise(t)
	if hs := x.holdsT212(t); len(hs) != 0 || x.ledger(t) != before {
		t.Fatalf("decided at once: holds %+v ledger %+v", hs, x.ledger(t))
	}
	x.clock.Advance(domain.T212UndecidedHoldAfter + time.Minute)
	x.supervise(t)
	hs := x.holdsT212(t)
	if len(hs) != 1 || !hs[0].Open() || hs[0].Ticker != barc || hs[0].OnPlatform() != domain.PlatformTrading212 {
		t.Fatalf("holds %+v", hs)
	}
	if why := x.svc.t212TickerBlocked(x.ctx, x.a.ID, barc); why == "" {
		t.Fatal("a held ticker takes buys")
	}
	if x.held(t) != 5*oneShare || len(intentsOf(x.sim, domain.T212Sell, domain.T212Market)) != 0 || !x.position(t, ap.PositionID).Open() {
		t.Fatalf("held %s, sells %+v", x.held(t), intentsOf(x.sim, domain.T212Sell, domain.T212Market))
	}
	if !x.hasEvent(t, "position.unproven") {
		t.Fatalf("events %v", x.events(t))
	}
	x.sound(t)
}

func (x *t212X) holdsT212(t *testing.T) []domain.OwnershipHold {
	t.Helper()
	hs, err := x.store.OwnershipHolds().List(x.ctx, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

func (x *t212X) holdTicker(t *testing.T, res domain.HoldResolution) {
	t.Helper()
	h := domain.OwnershipHold{AccountID: x.a.ID, Platform: domain.PlatformTrading212, Ticker: barc, Reason: "test", CreatedAt: x.clock.Now()}
	if err := x.store.OwnershipHolds().Add(x.ctx, h); err != nil {
		t.Fatal(err)
	}
	if res == domain.HoldOpen {
		return
	}
	done, _ := h.Resolve(res, "olga", x.clock.Now())
	if err := x.store.OwnershipHolds().Resolve(x.ctx, done); err != nil {
		t.Fatal(err)
	}
}

// TestT212NoBuyInHeldTicker (97.8): no buy in a ticker under an open hold, one resolved as
// the holder's, or while the holds cannot be read — before anything is stored or sent.
func TestT212NoBuyInHeldTicker(t *testing.T) {
	for _, c := range []struct {
		name string
		res  domain.HoldResolution
		err  error
	}{{"open", domain.HoldOpen, nil}, {"holder", domain.HoldHolder, nil}, {"unreadable", "", errors.New("db down")}} {
		t.Run(c.name, func(t *testing.T) {
			x := newT212X(t)
			if c.err != nil {
				x.store.HoldsErr = c.err
			} else {
				x.holdTicker(t, c.res)
			}
			if _, err := x.place(t, "req-1"); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("buy: %v", err)
			}
			x.store.HoldsErr = nil
			if x.sim.Places != 0 || len(x.orders(t, "")) != 0 {
				t.Fatalf("places %d orders %+v", x.sim.Places, x.orders(t, ""))
			}
		})
	}
	t.Run("ours resolved: buys again", func(t *testing.T) {
		x := newT212X(t)
		x.holdTicker(t, domain.HoldOurs)
		if o, err := x.place(t, "req-1"); err != nil || o.State != domain.OrderFilled {
			t.Fatalf("buy %+v %v", o, err)
		}
	})
}

// TestT212KillLeavesHolderShares (97.8): the kill switch sells only what is left of
// cactusTrade's shares: the holder's hand buy — counted on the sale's own reading, without a
// supervisor pass first — stays.
func TestT212KillLeavesHolderShares(t *testing.T) {
	x, ap := ledgerSetup(t, 0)
	x.sim.HandBuy(barc, 7*oneShare)
	if _, err := x.svc.Kill(x.ctx, x.owner, x.a.ID, "drill"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		x.clock.Advance(SupervisorInterval)
		x.supervise(t)
	}
	if x.held(t) != 7*oneShare || x.position(t, ap.PositionID).Open() || len(x.activeStops(t)) != 0 {
		t.Fatalf("held %s, position %+v, stops %+v", x.held(t), x.position(t, ap.PositionID), x.activeStops(t))
	}
	x.sound(t)
}

// TestResolveT212TickerHold (97.8): "holder" makes the whole ticker the holder's — our stop
// cancelled, our position released, nothing sold, never bought again; "ours" decides the
// reading by Q1 once — a hand sale of every share of cactusTrade's releases its position and
// cancels its stop (nothing sold), and the ticker trades again.
func TestResolveT212TickerHold(t *testing.T) {
	t.Run("holder", func(t *testing.T) {
		x, ap := ledgerSetup(t, 0)
		stop := x.activeStops(t)[0]
		x.holdTicker(t, domain.HoldOpen)
		if _, err := x.svc.ResolveOwnershipHold(x.ctx, x.owner, x.a.ID, 0, barc, domain.HoldHolder); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(x.sim.CancelIDs, stop.ID) || x.position(t, ap.PositionID).Open() || x.held(t) != 3*oneShare {
			t.Fatalf("cancels %v position %+v held %s", x.sim.CancelIDs, x.position(t, ap.PositionID), x.held(t))
		}
		if len(intentsOf(x.sim, domain.T212Sell, domain.T212Market)) != 0 || x.svc.t212TickerBlocked(x.ctx, x.a.ID, barc) == "" {
			t.Fatal("sold, or the ticker trades again")
		}
		x.sound(t)
	})
	t.Run("ours", func(t *testing.T) {
		x, ap := ledgerSetup(t, 0)
		x.sim.HandSell(barc, 3*oneShare) // every share: Trading 212 lists nothing (a late listing reads the same)
		x.clock.Advance(time.Minute)
		x.supervise(t)
		if !x.position(t, ap.PositionID).Open() {
			t.Fatal("released without a person")
		}
		if hs := x.holdsT212(t); len(hs) != 1 || !hs[0].Open() {
			t.Fatalf("an empty listing is not held for a person: %+v", hs)
		}
		x.clock.Advance(time.Minute)
		if _, err := x.svc.ResolveOwnershipHold(x.ctx, x.owner, x.a.ID, 0, barc, domain.HoldOurs); err != nil {
			t.Fatal(err)
		}
		if x.position(t, ap.PositionID).Open() || len(x.activeStops(t)) != 0 || x.held(t) != 0 {
			t.Fatalf("position %+v stops %+v held %s", x.position(t, ap.PositionID), x.activeStops(t), x.held(t))
		}
		if l := x.ledger(t); l.Holder != 0 {
			t.Fatalf("ledger %+v", l)
		}
		if len(intentsOf(x.sim, domain.T212Sell, domain.T212Market)) != 0 || x.svc.t212TickerBlocked(x.ctx, x.a.ID, barc) != "" {
			t.Fatal("sold, or the ticker still blocked")
		}
		x.sound(t)
	})
}

// TestOwnershipHoldsLedgerView (97.11): on a Trading 212 account the holds view says, per
// ticker, how many shares the holder keeps and how many are left of cactusTrade's.
func TestOwnershipHoldsLedgerView(t *testing.T) {
	x, _ := ledgerSetup(t, 5*oneShare)
	v, err := x.svc.OwnershipHolds(x.ctx, x.owner, x.a.ID)
	if err != nil || len(v.Ledgers) != 1 {
		t.Fatalf("view %+v %v", v, err)
	}
	if l := v.Ledgers[0]; l.Ticker != barc || l.Symbol != "BARC.L" || l.Holder != 5*oneShare || l.Ours != 3*oneShare || l.Quantity != 8*oneShare {
		t.Fatalf("ledger %+v", l)
	}
	x.sim.HandSell(barc, 2*oneShare)
	x.clock.Advance(time.Minute)
	x.supervise(t)
	if v, _ := x.svc.OwnershipHolds(x.ctx, x.owner, x.a.ID); v.Ledgers[0].Holder != 5*oneShare || v.Ledgers[0].Ours != oneShare {
		t.Fatalf("after a hand sale %+v", v.Ledgers)
	}
}

// TestT212ShortStopNeverProtection (second review of R97, BLOCKER 2; the reviewer's probe):
// 3 of ours and 5 of the holder's, our stop gone, Trading 212 making only 1 available. A stop
// smaller than cactusTrade's shares is never placed as protection: it is a stop failure (what
// is available is sold, the instrument blocked), and once availability is back the rest is
// sold too — the holder keeps their 5. A listed stop that covers less than ours is placed
// again in full.
func TestT212ShortStopNeverProtection(t *testing.T) {
	t.Run("too little available", func(t *testing.T) {
		x, ap := ledgerSetup(t, 5*oneShare)
		st := x.activeStops(t)[0]
		if err := x.sim.Cancel(ports.WithAccount(x.ctx, x.a), st.ID); err != nil {
			t.Fatal(err)
		}
		p := x.sim.Held[barc]
		p.QuantityAvailable = oneShare
		x.sim.Held[barc] = p
		if _, err := x.svc.placeT212Stop(x.ctx, x.a, x.position(t, ap.PositionID), 194_000_000); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("a short stop: %v", err)
		}
		for _, in := range intentsOf(x.sim, domain.T212Sell, domain.T212StopOrder) {
			if in.Quantity < 3*oneShare {
				t.Fatalf("a stop of %s placed for 3 of ours", in.Quantity)
			}
		}
		if !x.isBlocked(t) {
			t.Fatal("the instrument is not blocked after a stop failure")
		}
		p = x.sim.Held[barc]
		p.QuantityAvailable = p.Quantity
		x.sim.Held[barc] = p
		for range 5 {
			x.clock.Advance(time.Minute)
			x.supervise(t)
		}
		if got := x.position(t, ap.PositionID); got.Open() || x.held(t) != 5*oneShare {
			t.Fatalf("position %+v held %s", got, x.held(t))
		}
		x.sound(t)
	})
	t.Run("a listed stop short of ours", func(t *testing.T) {
		x, ap := ledgerSetup(t, 5*oneShare)
		st := x.activeStops(t)[0]
		if err := x.sim.Cancel(ports.WithAccount(x.ctx, x.a), st.ID); err != nil {
			t.Fatal(err)
		}
		// A 1-share stop of ours, as 97.8 used to place it (set up at the sim directly).
		hook := x.sim.OnPlace
		x.sim.OnPlace = nil
		short, err := x.sim.Place(ports.WithAccount(x.ctx, x.a), domain.T212Intent{
			RequestID: "short", Ticker: barc, Quantity: oneShare,
			Side: domain.T212Sell, Type: domain.T212StopOrder, StopPrice: 194_000_000,
		})
		x.sim.OnPlace = hook
		if err != nil {
			t.Fatal(err)
		}
		if err := x.svc.d.Store.Orders().Update(x.ctx, x.order(t, x.orders(t, domain.OrderStop)[0].RequestID), func() domain.Order {
			o := x.order(t, x.orders(t, domain.OrderStop)[0].RequestID)
			o.EtoroOrderID, o.Quantity = short.ID, oneShare
			return o
		}()); err != nil {
			t.Fatal(err)
		}
		x.clock.Advance(time.Minute)
		x.supervise(t)
		var covered domain.Micros
		for _, s := range x.activeStops(t) {
			covered += s.Quantity - s.FilledQuantity
		}
		if covered != 3*oneShare || !x.position(t, ap.PositionID).Open() {
			t.Fatalf("stops %+v", x.activeStops(t))
		}
		x.sound(t)
	})
}

// shortStop replaces the position's stop at the sim by a 1-share stop of ours (as 97.8 used to
// place it), recorded on our stop order.
func (x *t212X) shortStop(t *testing.T) {
	t.Helper()
	st := x.activeStops(t)[0]
	if err := x.sim.Cancel(ports.WithAccount(x.ctx, x.a), st.ID); err != nil {
		t.Fatal(err)
	}
	hook := x.sim.OnPlace
	x.sim.OnPlace = nil
	short, err := x.sim.Place(ports.WithAccount(x.ctx, x.a), domain.T212Intent{
		RequestID: "short", Ticker: barc, Quantity: oneShare,
		Side: domain.T212Sell, Type: domain.T212StopOrder, StopPrice: 194_000_000,
	})
	x.sim.OnPlace = hook
	if err != nil {
		t.Fatal(err)
	}
	prev := x.order(t, x.orders(t, domain.OrderStop)[0].RequestID)
	next := prev
	next.EtoroOrderID, next.Quantity = short.ID, oneShare
	if err := x.store.Orders().Update(x.ctx, prev, next); err != nil {
		t.Fatal(err)
	}
}

func (x *t212X) stopCover(t *testing.T) domain.Micros {
	t.Helper()
	var q domain.Micros
	for _, s := range x.activeStops(t) {
		q += s.Quantity - s.FilledQuantity
	}
	return q
}

// TestT212StopsOutOfSession (third review of R97): out of session nothing can be sold, so a
// position of ours is never left without a stop: with too little available it gets a stop of
// what can be covered and an alert (BLOCKER; the reviewer's probe), and a listed stop short of
// ours is kept, never cancelled before a full one is certain. In session the coverage check of
// t212CheckStops places a short stop again in full on its own (MINOR 1).
func TestT212StopsOutOfSession(t *testing.T) {
	afterClose := func(x *t212X) {
		x.clock.Advance(time.Date(2026, 11, 23, 18, 0, 0, 0, time.UTC).Sub(x.clock.Now()))
	}
	t.Run("no stop, too little available", func(t *testing.T) {
		x, ap := ledgerSetup(t, 5*oneShare)
		st := x.activeStops(t)[0]
		if err := x.sim.Cancel(ports.WithAccount(x.ctx, x.a), st.ID); err != nil {
			t.Fatal(err)
		}
		p := x.sim.Held[barc]
		p.QuantityAvailable = oneShare
		x.sim.Held[barc] = p
		afterClose(x)
		for range 3 {
			x.clock.Advance(time.Minute)
			x.supervise(t)
		}
		if !x.position(t, ap.PositionID).Open() || x.held(t) != 8*oneShare || x.stopCover(t) != oneShare || !x.hasEvent(t, "order.stop_short") {
			t.Fatalf("open %v held %s stops %+v events %v", x.position(t, ap.PositionID).Open(), x.held(t), x.activeStops(t), x.events(t))
		}
		x.sound(t)
	})
	t.Run("a listed short stop is kept", func(t *testing.T) {
		x, ap := ledgerSetup(t, 5*oneShare)
		x.shortStop(t)
		short := x.activeStops(t)[0]
		afterClose(x)
		for range 3 {
			x.clock.Advance(time.Minute)
			x.supervise(t)
		}
		if slices.Contains(x.sim.CancelIDs, short.ID) || x.stopCover(t) != oneShare || !x.position(t, ap.PositionID).Open() || !x.hasEvent(t, "order.stop_short") {
			t.Fatalf("cancels %v stops %+v events %v", x.sim.CancelIDs, x.activeStops(t), x.events(t))
		}
		x.sound(t)
	})
	t.Run("t212CheckStops alone places a short stop again in session", func(t *testing.T) {
		x, ap := ledgerSetup(t, 5*oneShare)
		x.shortStop(t)
		x.clock.Advance(time.Minute)
		acct, err := x.sim.Account(ports.WithAccount(x.ctx, x.a))
		if err != nil {
			t.Fatal(err)
		}
		var rep SupervisorReport
		x.svc.t212CheckStops(x.ctx, x.a, acct, []domain.AgentPosition{x.position(t, ap.PositionID)}, &rep)
		if x.stopCover(t) != 3*oneShare || !x.position(t, ap.PositionID).Open() {
			t.Fatalf("stops %+v errors %v", x.activeStops(t), rep.Errors)
		}
		x.sound(t)
	})
}

// TestT212NoStopNeededIsAnnounced (third review, MINOR 3): when nothing of a position is
// surely cactusTrade's (an undecided reading left room for none), no stop is placed — and a
// warning says so.
func TestT212NoStopNeededIsAnnounced(t *testing.T) {
	x, ap := ledgerSetup(t, 5*oneShare)
	x.svc.t212SetBound(t212LedgerKey(x.a.ID, barc), 0, 3*oneShare)
	places := x.sim.Places
	if _, err := x.svc.placeT212Stop(x.ctx, x.a, ap, 194_000_000); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stop: %v", err)
	}
	if x.sim.Places != places || !x.hasEvent(t, "order.stop_none") {
		t.Fatalf("places %d, events %v", x.sim.Places-places, x.events(t))
	}
}
