package domain

import (
	"testing"
	"time"
)

// t212Closed is a closed Trading 212 position of ours on a GBP account: 3 shares of a GBX
// share bought at 200 p for £6.05 (stamp duty included), then sales as given.
func t212Closed(sales ...T212Fill) T212Closed {
	opened := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	return T212Closed{
		AccountID: "acc", Mode: ModeDemo, Currency: "GBP",
		Position: AgentPosition{
			AccountID: "acc", PositionID: 9001, OpenRequestID: "req-1", Instrument: 1, Direction: Long,
			OpenedAt: opened, ClosedAt: opened.Add(3 * time.Hour), Ticker: "BARCl_EQ", Quantity: 3_000_000, Sold: 3_000_000,
		},
		Buy:   T212Fill{OrderID: 9001, Recorded: 3_000_000, Found: true, Quantity: 3_000_000, Price: 200_000_000, Value: 6_05, Currency: "GBP"},
		Sales: sales,
	}
}

func sale(id int64, q, price Micros, value Cents) T212Fill {
	return T212Fill{OrderID: id, Recorded: q, Found: true, Quantity: q, Price: price, Value: value, Currency: "GBP"}
}

// t212Decision is the decision that opened t212Closed's position: entry 200 p, stop 194 p.
func t212Decision() Decision {
	return Decision{
		ID: "dec-1", AccountID: "acc", OrderRequestID: "req-1", Verdict: DecisionVerdict{Kind: VerdictApprove},
		Signal: DecisionSignal{Instrument: 1, Symbol: "BARC.L", Direction: Long, Playbook: "trend_breakout", Entry: 200_000_000, StopLoss: 194_000_000},
	}
}

func TestT212TradeFrom(t *testing.T) {
	tests := []struct {
		name string
		c    T212Closed
		edit func(c *T212Closed)
		// want: open, close, invested, net (or skip)
		open, closeRate Micros
		invested, net   Cents
		skip            OutcomeSkip
	}{
		{name: "one sale", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), open: 200_000_000, closeRate: 206_000_000, invested: 6_05, net: 13},
		{
			name: "a partial stop, then a sale of the rest",
			c:    t212Closed(sale(9002, 1_000_000, 194_000_000, 1_94), sale(9003, 2_000_000, 203_000_000, 4_06)),
			open: 200_000_000, closeRate: 200_000_000, invested: 6_05, net: -5,
		},
		{
			name: "FX: a USD share on a GBP account (values in pence, prices in dollars)",
			c: func() T212Closed {
				c := t212Closed(T212Fill{OrderID: 9002, Recorded: 3_000_000, Found: true, Quantity: 3_000_000, Price: 206_000_000, Value: 494_40, Currency: "GBP"})
				c.Buy.Value = 480_72 // 3 × $200 at 80 p, + 0.15 % conversion fee
				return c
			}(),
			open: 200_000_000, closeRate: 206_000_000, invested: 480_72, net: 13_68,
		},
		{name: "still open", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Position.ClosedAt = time.Time{} }, skip: SkipNotClosed},
		{name: "no request id: not ours", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Position.OpenRequestID = "" }, skip: SkipNotOurs},
		{name: "an eToro position: not a Trading 212 one", c: t212Closed(), edit: func(c *T212Closed) { c.Position.Ticker = "" }, skip: SkipNotOurs},
		{name: "another account's", c: t212Closed(), edit: func(c *T212Closed) { c.Position.AccountID = "other" }, skip: SkipNotOurs},
		{name: "no position id", c: t212Closed(), edit: func(c *T212Closed) { c.Position.PositionID = 0 }, skip: SkipNoPositionID},
		{name: "not long", c: t212Closed(), edit: func(c *T212Closed) { c.Position.Direction = Short }, skip: SkipInvalidDirection},
		{name: "the buy row is not the position's", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Buy.OrderID = 0 }, skip: SkipFillMismatch},
		{name: "the buy is not in the history", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Buy.Found = false }, skip: SkipNoFill},
		{name: "the buy has no value", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Buy.Value = 0 }, skip: SkipNoFill},
		{name: "the buy listed twice", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Buy.Ambiguous = true }, skip: SkipFillAmbiguous},
		{name: "a value in another currency", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Sales[0].Currency = "USD" }, skip: SkipFillCurrency},
		{name: "a value without a currency", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Buy.Currency = "" }, skip: SkipFillCurrency},
		{name: "a fill quantity not as recorded", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), edit: func(c *T212Closed) { c.Sales[0].Recorded = 2_000_000 }, skip: SkipFillMismatch},
		{name: "sold in part by the owner", c: t212Closed(sale(9002, 2_000_000, 206_000_000, 4_12)), skip: SkipNotSoldByUs},
		{name: "no sale of ours at all", c: t212Closed(), skip: SkipNotSoldByUs},
		{name: "a sale's value far from the buy's rate", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 618_00)), skip: SkipFillValue},
		{name: "a sale's value 4 % off: within the tolerance", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 5_93)), open: 200_000_000, closeRate: 206_000_000, invested: 6_05, net: -12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.c
			c.Sales = append([]T212Fill(nil), c.Sales...)
			if tt.edit != nil {
				tt.edit(&c)
			}
			tr, skip := T212TradeFrom(c)
			if skip != tt.skip {
				t.Fatalf("skip %q, want %q (trade %+v)", skip, tt.skip, tr)
			}
			if skip != "" {
				return
			}
			if tr.OpenRate != tt.open || tr.CloseRate != tt.closeRate || tr.Investment != tt.invested || tr.NetProfit != tt.net ||
				!tr.Ours || !tr.Long || tr.Leverage != 1 || tr.OpenRequestID != "req-1" || tr.PositionID != 9001 || tr.Units != 3_000_000 ||
				tr.Mode != ModeDemo || tr.AccountID != "acc" || !tr.ClosedAt.Equal(c.Position.ClosedAt) {
				t.Fatalf("trade %+v", tr)
			}
		})
	}
}

// TestT212Outcome: a closed Trading 212 position joined with its decision gives the outcome as
// for eToro: risk = invested × |entry − stop| / entry, R = net ÷ risk (FX: in pence).
func TestT212Outcome(t *testing.T) {
	tests := []struct {
		name       string
		c          T212Closed
		net, risk  Cents
		rbp        BasisPoints
		slippageBp BasisPoints
	}{
		// £6.05 × 6/200 = 18.15 p → 18 p; net 13 p = 0.7222 R.
		{name: "GBX on GBP", c: t212Closed(sale(9002, 3_000_000, 206_000_000, 6_18)), net: 13, risk: 18, rbp: 7_222},
		// 48 072 p × 6/200 = 1 442.16 → 1 442 p; net 1 368 p = 0.9486 R.
		{name: "USD on GBP", c: func() T212Closed {
			c := t212Closed(T212Fill{OrderID: 9002, Recorded: 3_000_000, Found: true, Quantity: 3_000_000, Price: 206_000_000, Value: 494_40, Currency: "GBP"})
			c.Buy.Value = 480_72
			return c
		}(), net: 13_68, risk: 14_42, rbp: 9_486},
		// The stop at 194 filled 1 share, the rest sold at 203: net −5 p of 18 p risk.
		{name: "partial stop, then a sale", c: t212Closed(sale(9002, 1_000_000, 194_000_000, 1_94), sale(9003, 2_000_000, 203_000_000, 4_06)), net: -5, risk: 18, rbp: -2_777},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, skip := T212TradeFrom(tt.c)
			if skip != "" {
				t.Fatalf("skip %q", skip)
			}
			o, skip := OutcomeFrom(tr, t212Decision(), MarketLSE)
			if skip != "" {
				t.Fatalf("outcome skip %q", skip)
			}
			if o.Net != tt.net || o.Risk != tt.risk || o.Rbp != tt.rbp || o.SlippageBp != tt.slippageBp || o.Invested != tt.c.Buy.Value ||
				o.Stop != 194_000_000 || o.Open != 200_000_000 || o.DecisionID != "dec-1" || o.Market != MarketLSE || o.HoldSeconds != 3*3600 {
				t.Fatalf("outcome %+v", o)
			}
			if err := o.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestT212FillOf(t *testing.T) {
	hist := []BrokerOrder{
		{ID: 1, FillID: 11, FilledQuantity: 3_000_000, FillPrice: 200_000_000, FillValue: 6_05, FillCurrency: "GBP"},
		{ID: 2, FillID: 21, FilledQuantity: 1_000_000},
		{ID: 2, FillID: 22, FilledQuantity: 1_000_000},
		{ID: 3, FillID: 31, FilledQuantity: 1_000_000},
		{ID: 3, FillID: 31, FilledQuantity: 1_000_000}, // the same fill listed twice
	}
	if f := T212FillOf(1, 3_000_000, hist); !f.Found || f.Ambiguous || f.Quantity != 3_000_000 || f.Price != 200_000_000 || f.Value != 6_05 || f.Currency != "GBP" || f.Recorded != 3_000_000 {
		t.Fatalf("fill %+v", f)
	}
	if f := T212FillOf(2, 0, hist); !f.Found || !f.Ambiguous {
		t.Fatalf("two fills %+v", f)
	}
	if f := T212FillOf(3, 0, hist); !f.Found || f.Ambiguous {
		t.Fatalf("one fill listed twice %+v", f)
	}
	if f := T212FillOf(4, 0, hist); f.Found {
		t.Fatalf("not listed %+v", f)
	}
	if f := T212FillOf(0, 0, []BrokerOrder{{ID: 0}}); f.Found {
		t.Fatalf("id 0 %+v", f)
	}
}
