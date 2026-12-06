package domain

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"
)

func sh(n int64) Micros { return Micros(n) * wholeShare }

func TestT212LedgerObserve(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)
	cases := []struct {
		name                  string
		l                     T212TickerLedger
		obs                   T212Observation
		change                T212LedgerChange
		holder, taken, seen   Micros
		bought, sold, fromOur Micros
	}{
		{
			name: "nothing of ours: all the holder's", obs: T212Observation{Quantity: sh(7), Settled: true},
			change: T212LedgerHandBuy, holder: sh(7), seen: sh(7), bought: sh(7),
		},
		{
			name: "explained: same", l: T212TickerLedger{Holder: sh(3), Seen: sh(13)}, obs: T212Observation{Quantity: sh(13), Recorded: sh(10)},
			change: T212LedgerSame, holder: sh(3), seen: sh(13),
		},
		{
			name: "hand buy raises the holder", l: T212TickerLedger{Seen: sh(10)}, obs: T212Observation{Quantity: sh(15), Recorded: sh(10), Settled: true},
			change: T212LedgerHandBuy, holder: sh(5), seen: sh(15), bought: sh(5),
		},
		{
			name: "hand sale takes ours first", l: T212TickerLedger{Holder: sh(5), Seen: sh(15)}, obs: T212Observation{Quantity: sh(12), Recorded: sh(10), Settled: true},
			change: T212LedgerHandSale, holder: sh(5), taken: sh(3), seen: sh(12), sold: sh(3), fromOur: sh(3),
		},
		{
			name: "a hand sale of all of ours with the holder's shares left is decided", l: T212TickerLedger{Holder: sh(5), Seen: sh(15)},
			obs:    T212Observation{Quantity: sh(5), Recorded: sh(10), Settled: true},
			change: T212LedgerHandSale, holder: sh(5), taken: sh(10), seen: sh(5), sold: sh(10), fromOur: sh(10),
		},
		{
			name: "a late-listed fill reads as all of ours sold", obs: T212Observation{Quantity: 0, Recorded: sh(3), Settled: true},
			change: T212LedgerUndecidable,
		},
		{
			name: "forced: hand sale beyond ours comes off the holder", l: T212TickerLedger{Holder: sh(5), Seen: sh(15)},
			obs:    T212Observation{Quantity: sh(2), Recorded: sh(10), Forced: true},
			change: T212LedgerHandSale, holder: sh(2), taken: sh(10), seen: sh(2), sold: sh(13), fromOur: sh(10),
		},
		{
			name: "forced: all sold by hand", l: T212TickerLedger{Holder: sh(5), Seen: sh(15)},
			obs:    T212Observation{Quantity: 0, Recorded: sh(10), Forced: true},
			change: T212LedgerHandSale, holder: 0, taken: sh(10), sold: sh(15), fromOur: sh(10),
		},
		{
			name: "bound: a hand sale masked by a hand buy is taken first", l: T212TickerLedger{Seen: sh(3)},
			obs:    T212Observation{Quantity: sh(3), Recorded: sh(3), Settled: true, HasBound: true},
			change: T212LedgerHandSale, holder: sh(3), taken: sh(3), seen: sh(3), bought: sh(3), sold: sh(3), fromOur: sh(3),
		},
		{
			name: "bound above ours changes nothing", l: T212TickerLedger{Holder: sh(2), Seen: sh(5)},
			obs:    T212Observation{Quantity: sh(5), Recorded: sh(3), Settled: true, HasBound: true, Bound: sh(4)},
			change: T212LedgerSame, holder: sh(2), seen: sh(5),
		},
		{
			name: "unsettled with a bound waits", l: T212TickerLedger{Holder: sh(2), Seen: sh(5)},
			obs:    T212Observation{Quantity: sh(5), Recorded: sh(3), HasBound: true, Bound: sh(1)},
			change: T212LedgerUndecidable, holder: sh(2), seen: sh(5),
		},
		{
			name: "unsettled surplus with no buy of ours working is the holder's", l: T212TickerLedger{Seen: sh(3)},
			obs:    T212Observation{Quantity: sh(5), Recorded: sh(3), SurplusSettled: true},
			change: T212LedgerHandBuy, holder: sh(2), seen: sh(5), bought: sh(2),
		},
		{
			name: "unsettled surplus while a buy of ours works waits", l: T212TickerLedger{Seen: sh(3)},
			obs:    T212Observation{Quantity: sh(5), Recorded: sh(3)},
			change: T212LedgerUndecidable, seen: sh(3),
		},
		{
			name: "forced: a hand buy", l: T212TickerLedger{Seen: sh(10)},
			obs:    T212Observation{Quantity: sh(12), Recorded: sh(10), Forced: true},
			change: T212LedgerHandBuy, holder: sh(2), seen: sh(12), bought: sh(2),
		},
		{
			name: "unsettled mismatch changes nothing", l: T212TickerLedger{Holder: sh(5), Seen: sh(15), UpdatedAt: at.Add(-time.Hour)}, obs: T212Observation{Quantity: sh(12), Recorded: sh(10)},
			change: T212LedgerUndecidable, holder: sh(5), seen: sh(15),
		},
		{
			name: "negative reading is undecidable", l: T212TickerLedger{Holder: sh(5)}, obs: T212Observation{Quantity: -1, Recorded: sh(10), Settled: true},
			change: T212LedgerUndecidable, holder: sh(5),
		},
		{
			name: "our sale after a hand sale: taken clamps to recorded", l: T212TickerLedger{Holder: sh(5), Taken: sh(3), Seen: sh(12)}, obs: T212Observation{Quantity: sh(5), Recorded: sh(2)},
			change: T212LedgerSame, holder: sh(5), taken: sh(2), seen: sh(5),
		},
		{
			name: "position closed: ledger forgets taken", l: T212TickerLedger{Holder: sh(5), Taken: sh(3), Seen: sh(5)}, obs: T212Observation{Quantity: sh(5), Settled: true},
			change: T212LedgerSame, holder: sh(5), seen: sh(5),
		},
		{
			name: "our stop fired, recorded: same", l: T212TickerLedger{Holder: sh(5), Seen: sh(15)}, obs: T212Observation{Quantity: sh(5), Recorded: 0, Settled: true},
			change: T212LedgerSame, holder: sh(5), seen: sh(5),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.l.AccountID, c.l.Ticker, c.l.Version = "a1", "AAPL_US_EQ", 4
			c.obs.At = at
			got := c.l.Observe(c.obs)
			l := got.Ledger
			if got.Change != c.change || l.Holder != c.holder || l.Taken != c.taken || l.Seen != c.seen ||
				got.Bought != c.bought || got.Sold != c.sold || got.FromOurs != c.fromOur {
				t.Fatalf("got %+v", got)
			}
			if l.Version != 4 || l.AccountID != "a1" || l.Ticker != "AAPL_US_EQ" {
				t.Fatalf("identity or version changed: %+v", l)
			}
			if c.change == T212LedgerUndecidable && (l != c.l || (c.obs.Quantity >= 0 && got.Deficit != (c.obs.Quantity < c.l.Holder+c.l.Ours(c.obs.Recorded)))) {
				t.Fatalf("an undecidable observation changed the ledger or misread the deficit: %+v", got)
			}
			if c.change == T212LedgerUndecidable && c.obs.HasBound {
				return
			}
			if c.change != T212LedgerUndecidable && l.Holder+l.Ours(c.obs.Recorded) != c.obs.Quantity {
				t.Fatalf("holder %s + ours %s != quantity %s", l.Holder, l.Ours(c.obs.Recorded), c.obs.Quantity)
			}
		})
	}
}

// TestT212LedgerNeverReducesHolder: over random sequences of hand buys, hand sales, our buys,
// our sales and stop fills (recorded or not yet), a decided observation never leaves the
// holder fewer shares than the reading that gives them the most (min(Holder, quantity) before,
// plus any hand buy), never gives cactusTrade more shares than its records, and keeps Holder +
// Ours = quantity; a sell within T212SellCap never takes Trading 212 below the holder's shares.
func TestT212LedgerNeverReducesHolder(t *testing.T) {
	r := rand.New(rand.NewPCG(97, 6))
	for run := range 20_000 {
		l := T212TickerLedger{AccountID: "a", Ticker: "X_US_EQ"}
		var qty, recorded, unrecorded Micros // unrecorded: our stop fill not recorded yet
		var bound Micros                     // set by an undecidable reading short of what is explained
		hasBound := false
		for step := range 30 {
			switch r.IntN(6) {
			case 0: // hand buy
				qty += sh(r.Int64N(5) + 1)
			case 1: // hand sale of anything there
				if qty > 0 {
					qty -= Micros(r.Int64N(int64(qty)/int64(wholeShare)+1)) * wholeShare
				}
			case 2: // our buy, recorded
				b := sh(r.Int64N(5) + 1)
				qty, recorded = qty+b, recorded+b
			case 3: // our sale within the cap, recorded
				c := T212SellCap(l, T212SellInput{Unsold: recorded, Recorded: recorded, Quantity: qty, Available: qty, Step: wholeShare})
				if c > 0 {
					s := Micros(r.Int64N(int64(c)/int64(wholeShare)+1)) * wholeShare
					if qty-s < l.Holder {
						t.Fatalf("run %d step %d: selling %s of %s leaves less than the holder's %s", run, step, s, qty, l.Holder)
					}
					qty, recorded = qty-s, recorded-s
				}
			case 4: // our stop fires within the cap, not recorded yet
				c := T212SellCap(l, T212SellInput{Unsold: recorded - unrecorded, Recorded: recorded, Quantity: qty, Available: qty, Step: wholeShare})
				if c > 0 && unrecorded == 0 {
					unrecorded = c
					qty -= c
				}
			case 5: // the stop fill is recorded
				recorded -= unrecorded
				unrecorded = 0
			}
			before := l
			forced := unrecorded == 0 && r.IntN(8) == 0
			got := l.Observe(T212Observation{
				Quantity: qty, Recorded: recorded, Settled: unrecorded == 0, Forced: forced,
				Bound: bound, HasBound: hasBound, At: time.Unix(int64(step), 0),
			})
			n := got.Ledger
			if got.Change == T212LedgerUndecidable {
				if n != before {
					t.Fatalf("run %d step %d: undecided but changed", run, step)
				}
				if got.Deficit && qty > 0 {
					bound, hasBound = T212Bound(l, qty, bound, hasBound), true
				}
				continue
			}
			if hasBound && !forced && n.Ours(recorded) > bound {
				t.Fatalf("run %d step %d: ours %s above the bound %s", run, step, n.Ours(recorded), bound)
			}
			bound, hasBound = 0, false
			l = n
			switch {
			case n.Holder < min(before.Holder, qty):
				t.Fatalf("run %d step %d: holder %s reduced below min(%s, %s)", run, step, n.Holder, before.Holder, qty)
			case n.Holder < 0 || n.Taken < 0 || n.Taken > recorded:
				t.Fatalf("run %d step %d: %+v recorded %s", run, step, n, recorded)
			case n.Holder+n.Ours(recorded) != qty:
				t.Fatalf("run %d step %d: holder %s + ours %s != %s", run, step, n.Holder, n.Ours(recorded), qty)
			case n.Ours(recorded) > recorded:
				t.Fatalf("run %d step %d: ours %s above recorded %s", run, step, n.Ours(recorded), recorded)
			case got.Change == T212LedgerHandBuy && n.Holder < before.Holder:
				t.Fatalf("run %d step %d: a hand buy lowered the holder", run, step)
			}
		}
	}
}

func TestT212FreshBuy(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		o    Order
		want bool
	}{
		{Order{Kind: OrderOpen, State: OrderPending}, true},
		{Order{Kind: OrderOpen, State: OrderFilled, Filled: 1, UpdatedAt: at.Add(-time.Minute)}, true},
		{Order{Kind: OrderOpen, State: OrderFilled, Filled: 1, UpdatedAt: at.Add(-time.Hour)}, false},
		{Order{Kind: OrderStop, State: OrderFilled, Filled: 1, UpdatedAt: at}, false},
	} {
		if got := T212FreshBuy([]Order{c.o}, at); got != c.want {
			t.Errorf("%+v: %v", c.o, got)
		}
	}
}

func TestT212SurplusSettled(t *testing.T) {
	if !T212SurplusSettled([]Order{{Kind: OrderOpen, State: OrderFilled}, {Kind: OrderStop, State: OrderPending}}) ||
		T212SurplusSettled([]Order{{Kind: OrderOpen, State: OrderPending}}) {
		t.Fatal("SurplusSettled")
	}
}

func TestT212BoundNow(t *testing.T) {
	for _, c := range []struct {
		bound, at, now, want Micros
		ok                   bool
	}{{sh(3), sh(5), sh(5), sh(3), true}, {sh(3), sh(5), sh(4), sh(2), true}, {sh(1), sh(5), sh(2), 0, true}, {sh(1), sh(2), sh(3), 0, false}, {sh(1), sh(2), 0, 0, false}} {
		if got, ok := T212BoundNow(c.bound, c.at, c.now); got != c.want || ok != c.ok {
			t.Errorf("%+v: %s %v", c, got, ok)
		}
	}
	if b := T212Bound(T212TickerLedger{Holder: sh(2)}, sh(5), sh(1), true); b != sh(1) {
		t.Fatalf("bound %s", b)
	}
	if b := T212Bound(T212TickerLedger{Holder: sh(6)}, sh(5), 0, false); b != 0 {
		t.Fatalf("bound %s", b)
	}
}

func TestT212SellCap(t *testing.T) {
	l := T212TickerLedger{Holder: sh(5), Taken: sh(3)}
	cases := []struct {
		name string
		in   T212SellInput
		want Micros
	}{
		{"ours after a hand sale", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(12), Available: sh(12), Step: wholeShare}, sh(7)},
		{"quantity less the holder", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(9), Available: sh(9)}, sh(4)},
		{"available", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(12), Available: sh(2)}, sh(2)},
		{"resting", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(12), Available: sh(12), Resting: sh(6)}, sh(1)},
		{"position's unsold", T212SellInput{Unsold: sh(1), Recorded: sh(10), Quantity: sh(12), Available: sh(12)}, sh(1)},
		{"nothing", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(5), Available: sh(5)}, 0},
		{"step", T212SellInput{Unsold: sh(10), Recorded: sh(10), Quantity: sh(12) - 1, Available: sh(12), Step: wholeShare}, sh(6)},
	}
	for _, c := range cases {
		if got := T212SellCap(l, c.in); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if !T212StopsFit(l, sh(10), sh(12), sh(7)) || T212StopsFit(l, sh(10), sh(12), sh(8)) || T212StopsFit(l, sh(10), sh(11), sh(7)) {
		t.Fatal("StopsFit")
	}
}

func TestT212ObservationSettled(t *testing.T) {
	asOf := time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)
	old := asOf.Add(-time.Hour)
	stop := Order{Kind: OrderStop, State: OrderPending, EtoroOrderID: 9, UpdatedAt: old}
	cases := []struct {
		name string
		ours []Order
		open []BrokerOrder
		want bool
	}{
		{"nothing", nil, nil, true},
		{"stop resting unfilled", []Order{stop}, []BrokerOrder{{ID: 9}}, true},
		{"stop not listed", []Order{stop}, nil, false},
		{"stop filled unrecorded", []Order{stop}, []BrokerOrder{{ID: 9, FilledQuantity: 1}}, false},
		{"stop without id", []Order{{Kind: OrderStop, State: OrderUnknown}}, nil, false},
		{"buy working", []Order{{Kind: OrderOpen, State: OrderPending, EtoroOrderID: 3}}, []BrokerOrder{{ID: 3}}, false},
		{"sale working", []Order{{Kind: OrderClose, State: OrderPending, EtoroOrderID: 3}}, []BrokerOrder{{ID: 3}}, false},
		{"fresh buy fill", []Order{{Kind: OrderOpen, State: OrderFilled, Filled: 1, UpdatedAt: asOf.Add(-time.Minute)}}, nil, false},
		{"old buy fill", []Order{{Kind: OrderOpen, State: OrderFilled, Filled: 1, UpdatedAt: old}}, nil, true},
		{"fresh sale fill", []Order{{Kind: OrderClose, State: OrderCancelled, Filled: 1, UpdatedAt: asOf.Add(-time.Minute)}}, nil, false},
		{"fresh unfilled cancel of a stop", []Order{{Kind: OrderStop, State: OrderCancelled, UpdatedAt: asOf}}, nil, true},
		{"cancel rows ignored", []Order{{Kind: OrderCancel, State: OrderSent}}, nil, true},
	}
	for _, c := range cases {
		if got := T212ObservationSettled(c.ours, c.open, asOf); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestT212LedgerValidate(t *testing.T) {
	ok := T212TickerLedger{AccountID: "a", Ticker: "X_US_EQ", UpdatedAt: time.Unix(1, 0)}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []T212TickerLedger{
		{Ticker: "X", UpdatedAt: time.Unix(1, 0)},
		{AccountID: "a", UpdatedAt: time.Unix(1, 0)},
		{AccountID: "a", Ticker: string(make([]byte, 65)), UpdatedAt: time.Unix(1, 0)},
		{AccountID: "a", Ticker: "X", Holder: -1, UpdatedAt: time.Unix(1, 0)},
		{AccountID: "a", Ticker: "X"},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
