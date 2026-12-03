package domain

import "math/big"

// Trading 212 practice outcomes (PLAN 85.15, D83). A Trading 212 position of cactusTrade's is
// a buy order, then stops and sales of the quantity it bought (D44: never the owner's own
// shares). Its closed trade is built from those orders' fills as Trading 212's order history
// reports them, in the account currency (conversion and taxes included, D75), and then joined
// with its decision by domain.OutcomeFrom exactly as an eToro trade: the risk to the stop is
// the invested amount × |entry − stop| / entry. A position cactusTrade did not open, or one
// it did not sell in full itself, gives no outcome.

// Reasons a closed Trading 212 position is not learnt from (besides OutcomeFrom's).
const (
	SkipNotClosed     OutcomeSkip = "not_closed"     // the position is still open
	SkipNoFill        OutcomeSkip = "no_fill"        // the history lists no usable fill of the buy or a sale
	SkipFillCurrency  OutcomeSkip = "fill_currency"  // a fill's value is not in the account currency
	SkipFillMismatch  OutcomeSkip = "fill_mismatch"  // a fill's quantity is not what cactusTrade recorded
	SkipNotSoldByUs   OutcomeSkip = "not_sold_by_us" // cactusTrade's own stops and sales did not sell the whole position
	SkipFillValue     OutcomeSkip = "fill_value"     // a sale's value does not agree with the buy's rate
	SkipFillAmbiguous OutcomeSkip = "fill_ambiguous" // the history lists one order with several fills
)

// T212OutcomeValueToleranceBp bounds how far a sale's account-currency value may be from its
// quantity × price at the buy's own rate (account minor units per unit of price): ±5 % covers
// a day's currency move, the conversion fee and the taxes, and catches a value read in the
// wrong currency or with another meaning (fail closed: no outcome).
const T212OutcomeValueToleranceBp BasisPoints = 500

// T212Fill is the fill of one of cactusTrade's Trading 212 orders as the order history
// reports it.
type T212Fill struct {
	OrderID int64 // Trading 212's order id
	// Recorded is the quantity cactusTrade recorded as filled: the position's quantity for
	// the buy, the order's Filled for a stop or a sale.
	Recorded Micros
	// Found: the history lists the order; Ambiguous: it lists it with more than one fill.
	Found, Ambiguous bool
	Quantity         Micros // the quantity the history reports filled
	Price            Micros // average fill price, instrument currency
	Value            Cents  // in Currency: the cost of a buy, the proceeds of a sale
	Currency         string
}

// T212FillOf is the fill of order id among the history's orders hist (Found false when it is
// not listed), with recorded the quantity cactusTrade recorded as filled.
func T212FillOf(id int64, recorded Micros, hist []BrokerOrder) T212Fill {
	f := T212Fill{OrderID: id, Recorded: recorded}
	var fillID int64
	for _, h := range hist {
		if h.ID != id || id <= 0 {
			continue
		}
		if f.Found && h.FillID != fillID {
			f.Ambiguous = true
		}
		f.Found, fillID = true, h.FillID
		f.Quantity, f.Price, f.Value, f.Currency = h.FilledQuantity, h.FillPrice, h.FillValue, h.FillCurrency
	}
	return f
}

// T212Closed is one closed Trading 212 position of cactusTrade's with its buy and the stops
// and sales that sold part of it (each with something recorded as filled).
type T212Closed struct {
	AccountID string
	Mode      TradingMode
	Currency  string // the account currency
	Position  AgentPosition
	Buy       T212Fill
	Sales     []T212Fill
}

// usable says why fill f cannot be used ("" = it can).
func (f T212Fill) usable(currency string) OutcomeSkip {
	switch {
	case f.Ambiguous:
		return SkipFillAmbiguous
	case !f.Found || f.Quantity <= 0 || f.Price <= 0 || f.Value <= 0:
		return SkipNoFill
	case NormCurrency(f.Currency) == "" || NormCurrency(f.Currency) != NormCurrency(currency):
		return SkipFillCurrency
	case f.Quantity != f.Recorded:
		return SkipFillMismatch
	}
	return ""
}

// T212TradeFrom turns a closed Trading 212 position of cactusTrade's into the closed trade
// OutcomeFrom joins with its decision: open rate = the buy's fill price, close rate = the
// sales' average fill price, invested = the buy's cost and net = the sales' proceeds − the
// cost, both in the account currency. It returns why the position is not learnt from
// instead: not ours, still open, a fill missing, ambiguous, in another currency or not what
// cactusTrade recorded, sold in part by someone else, or a sale's value that disagrees with
// the buy's rate by more than T212OutcomeValueToleranceBp.
func T212TradeFrom(c T212Closed) (Trade, OutcomeSkip) {
	p := c.Position
	switch {
	case p.PositionID <= 0:
		return Trade{}, SkipNoPositionID
	case p.OpenRequestID == "" || p.Ticker == "" || p.AccountID != c.AccountID:
		return Trade{}, SkipNotOurs
	case p.Open():
		return Trade{}, SkipNotClosed
	case p.Direction != Long:
		return Trade{}, SkipInvalidDirection
	case c.Buy.OrderID != p.PositionID:
		return Trade{}, SkipFillMismatch
	}
	if why := c.Buy.usable(c.Currency); why != "" {
		return Trade{}, why
	}
	var sold Micros
	proceeds, notional := big.NewInt(0), big.NewInt(0) // notional: Σ quantity × price
	for _, f := range c.Sales {
		if why := f.usable(c.Currency); why != "" {
			return Trade{}, why
		}
		sold += f.Quantity
		proceeds.Add(proceeds, big.NewInt(int64(f.Value)))
		notional.Add(notional, bigProd(int64(f.Quantity), int64(f.Price)))
	}
	if sold != p.Quantity || sold != c.Buy.Quantity {
		return Trade{}, SkipNotSoldByUs
	}
	for _, f := range c.Sales {
		if !t212ValueAgrees(c.Buy, f) {
			return Trade{}, SkipFillValue
		}
	}
	closeRate := new(big.Int).Quo(notional, big.NewInt(int64(sold)))
	net := new(big.Int).Sub(proceeds, big.NewInt(int64(c.Buy.Value)))
	if !closeRate.IsInt64() || !net.IsInt64() {
		return Trade{}, SkipFillValue
	}
	return Trade{
		AccountID: c.AccountID, Mode: c.Mode, Ours: true, OpenRequestID: p.OpenRequestID,
		ClosedTrade: ClosedTrade{
			PositionID: p.PositionID, Instrument: p.Instrument, OpenedAt: p.OpenedAt, ClosedAt: p.ClosedAt,
			OpenRate: c.Buy.Price, CloseRate: Micros(closeRate.Int64()), NetProfit: Cents(net.Int64()),
			Long: true, Leverage: 1, Investment: c.Buy.Value, Units: p.Quantity, OrderID: c.Buy.OrderID,
		},
	}, ""
}

// t212ValueAgrees reports whether sale s's value is within T212OutcomeValueToleranceBp of its
// quantity × price at the buy's rate (the buy's value ÷ its quantity × price):
// |s.Value × qb × pb − bv × qs × ps| × 10 000 ≤ tolerance × bv × qs × ps.
func t212ValueAgrees(b, s T212Fill) bool {
	got := bigProd(int64(s.Value), int64(b.Quantity), int64(b.Price))
	want := bigProd(int64(b.Value), int64(s.Quantity), int64(s.Price))
	diff := new(big.Int).Sub(got, want)
	diff.Abs(diff).Mul(diff, big.NewInt(int64(FullSize)))
	return diff.Cmp(new(big.Int).Mul(want, big.NewInt(int64(T212OutcomeValueToleranceBp)))) <= 0
}
