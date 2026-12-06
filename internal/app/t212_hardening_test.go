package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// lostStop stores a sell stop of ours (3 BARC) whose answer was lost: unknown, no Trading 212
// id, sent at sentAt.
func (x *t212X) lostStop(t *testing.T, id string, sentAt time.Time) domain.Order {
	t.Helper()
	o, err := domain.NewOrder(domain.Order{
		RequestID: id, AccountID: x.a.ID, Mode: domain.ModeDemo, Kind: domain.OrderStop, Platform: domain.PlatformTrading212,
		Ticker: barc, Quantity: 3 * oneShare, Direction: domain.Long, Instrument: 1, StopLoss: 194_000_000, PositionID: 77,
	}, sentAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.store.Orders().Create(x.ctx, o); err != nil {
		t.Fatal(err)
	}
	sent, _ := o.Transition(domain.OrderSent, sentAt, "")
	if err := x.store.Orders().Update(x.ctx, o, sent); err != nil {
		t.Fatal(err)
	}
	lost, _ := sent.Transition(domain.OrderUnknown, sentAt, "lost")
	if err := x.store.Orders().Update(x.ctx, sent, lost); err != nil {
		t.Fatal(err)
	}
	return lost
}

// TestResolveT212OrderRequiresAPI (97.9): the owner can name as ours only a Trading 212 order
// sent through the API and created within the match window of our send — never one the
// account holder placed (app or web), nor an API order from another time.
func TestResolveT212OrderRequiresAPI(t *testing.T) {
	x := newT212X(t)
	x.sim.HandBuy(barc, 10*oneShare)
	early, err := x.sim.Place(ports.WithAccount(x.ctx, x.a), domain.T212Intent{
		RequestID: "other", Ticker: barc, Quantity: 3 * oneShare,
		Side: domain.T212Sell, Type: domain.T212StopOrder, StopPrice: 150_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	x.clock.Advance(10 * time.Minute)
	o := x.lostStop(t, "lost-1", x.clock.Now())
	hand := x.sim.HandOrder(barc, 3*oneShare, 194_000_000)
	for _, c := range []struct {
		name string
		id   int64
	}{{"the holder's order", hand}, {"an API order outside the window", early.ID}} {
		if _, err := x.svc.ResolveT212Order(x.ctx, x.owner, o.RequestID, c.id, false); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	if got := x.order(t, o.RequestID); got.State != domain.OrderUnknown || got.EtoroOrderID != 0 {
		t.Fatalf("order %+v", got)
	}
	// An API stop of ours placed within the window is accepted.
	mine, err := x.sim.Place(ports.WithAccount(x.ctx, x.a), domain.T212Intent{
		RequestID: o.RequestID, Ticker: barc, Quantity: 3 * oneShare,
		Side: domain.T212Sell, Type: domain.T212StopOrder, StopPrice: 194_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := x.svc.ResolveT212Order(x.ctx, x.owner, o.RequestID, mine.ID, false); err != nil || n.EtoroOrderID != mine.ID {
		t.Fatalf("resolve = %+v %v", n, err)
	}
}

// TestT212NeverCancelsForeignOrder (97.9, D96): cactusTrade cancels only an order Trading 212
// lists as sent through the API in our order's ticker: an order of ours whose recorded id
// points at the holder's order (a wrong match) is never cancelled — not directly, not as an
// orphan stop by the reconciliation — and a danger event says so.
func TestT212NeverCancelsForeignOrder(t *testing.T) {
	x := newT212X(t)
	x.sim.HandBuy(barc, 10*oneShare)
	hand := x.sim.HandOrder(barc, 4*oneShare, 150_000_000)
	st, err := domain.NewOrder(domain.Order{
		RequestID: "stop-x", AccountID: x.a.ID, Mode: domain.ModeDemo, Kind: domain.OrderStop, Platform: domain.PlatformTrading212,
		Ticker: barc, Quantity: 4 * oneShare, Direction: domain.Long, Instrument: 1, StopLoss: 150_000_000, PositionID: 88,
	}, x.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := x.store.Orders().Create(x.ctx, st); err != nil {
		t.Fatal(err)
	}
	sent, _ := st.Transition(domain.OrderSent, x.clock.Now(), "")
	sent.EtoroOrderID = hand // a wrong record: the holder's order
	if err := x.store.Orders().Update(x.ctx, st, sent); err != nil {
		t.Fatal(err)
	}
	if _, err := x.svc.cancelT212(x.ctx, x.a, sent, "test"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("cancel: %v", err)
	}
	// The reconciliation takes it for an orphan stop (its position 88 is not ours): refused too.
	if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(x.sim.CancelIDs, hand) || len(x.sim.CancelIDs) != 0 {
		t.Fatalf("cancels %v", x.sim.CancelIDs)
	}
	if !x.hasEvent(t, "order.foreign") {
		t.Fatalf("events %v", x.events(t))
	}
	if os, _ := x.sim.OpenOrders(ports.WithAccount(x.ctx, x.a)); !slices.ContainsFunc(os, func(b domain.BrokerOrder) bool { return b.ID == hand }) {
		t.Fatal("the holder's order is gone")
	}
}

// TestT212CancelWithoutInitiatedFrom (second review, minor 3): Trading 212 answering without
// initiatedFrom does not block the cancel of our own stored stop (a sale at the close needs
// it), while an order listed as placed from the web is still never cancelled.
func TestT212CancelWithoutInitiatedFrom(t *testing.T) {
	x := newT212X(t)
	if _, err := x.place(t, "req-1"); err != nil {
		t.Fatal(err)
	}
	st := x.orders(t, domain.OrderStop)[0]
	x.sim.NoInitiatedFrom = true
	if _, err := x.svc.cancelT212(x.ctx, x.a, st, "test"); err != nil {
		t.Fatalf("cancel of our own stop: %v", err)
	}
	if !slices.Contains(x.sim.CancelIDs, st.EtoroOrderID) {
		t.Fatalf("cancels %v", x.sim.CancelIDs)
	}
}

// TestT212DuplicateAccountRefused (97.9): two cactusTrade accounts linked to one Trading 212
// account are both refused (not reconciled: no entries), each naming the other; removing one
// lets the other trade again.
func TestT212DuplicateAccountRefused(t *testing.T) {
	x := newT212X(t)
	if rc, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || !rc.OK {
		t.Fatalf("first account alone: %+v %v", rc, err)
	}
	v, err := x.svc.CreateAccountOn(x.ctx, x.owner, domain.PlatformTrading212, "E Trading 212 practice again", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	setKeys(t, x.env, v.Account)
	rc, err := x.svc.Reconcile(x.ctx, v.ID)
	if err != nil || rc.OK || !strings.Contains(rc.Reason, x.a.Name) {
		t.Fatalf("second = %+v %v", rc, err)
	}
	if rc, _ := x.svc.Reconcile(x.ctx, x.a.ID); rc.OK || !strings.Contains(rc.Reason, v.Name) {
		t.Fatalf("first after the second = %+v", rc)
	}
	if why := x.svc.t212Gate(x.ctx, x.a, x.svc.riskLimitsFor(x.ctx, x.a)); why == "" {
		t.Fatal("entries allowed on a duplicate")
	}
	if err := x.store.Accounts().Delete(x.ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if rc, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || !rc.OK {
		t.Fatalf("after the duplicate was removed = %+v %v", rc, err)
	}
	// No account number from Trading 212: refused (fail closed).
	x.sim.Number = -1
	if rc, _ := x.svc.Reconcile(x.ctx, x.a.ID); rc.OK {
		t.Fatal("reconciled without an account number")
	}
}
