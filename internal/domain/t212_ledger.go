package domain

import (
	"slices"
	"time"
)

// The Trading 212 holder ledger (PLAN R97 97.6, owner's decision D96; planner decision R97-c,
// default Q1). Trading 212 pools the shares of one ticker into one position, so cactusTrade's
// shares and the account holder's are told apart only by counting. Per account and ticker the
// ledger counts the holder's shares (Holder) and how many of cactusTrade's recorded shares the
// holder's hand sales took (Taken). Every decided observation keeps
//
//	Holder + max(recorded − Taken, 0) = Trading 212's quantity
//
// where recorded is what cactusTrade's open positions in the ticker bought and have not sold.
// A rise that cactusTrade's own orders do not explain is a hand buy: the holder's. A fall is a
// hand sale and counts against cactusTrade's shares first (Q1: the reading that leaves the
// holder the most); only what goes beyond them comes off the holder's — but a fall that would
// leave cactusTrade none of its recorded shares is never decided by itself: it reads the same
// as a fill of ours Trading 212 lists late (T4, T5b), so a person decides it. A sell of ours (a stop
// or a sale) is capped at what is left of cactusTrade's shares (T212SellCap), so it never
// sells a share the ledger counts as the holder's.

// T212UndecidedHoldAfter is how long an observation may stay undecidable (a mismatch while an
// order of ours in the ticker was working or its fill was fresh) before the ticker is held for
// a person (an ownership hold: no buy in it until resolved).
const T212UndecidedHoldAfter = 15 * time.Minute

// T212TickerLedger counts the account holder's shares in one Trading 212 ticker.
type T212TickerLedger struct {
	AccountID string
	Ticker    string
	// Holder is the account holder's shares in the ticker as cactusTrade counts them: never
	// sold, stopped or otherwise touched by cactusTrade (D96).
	Holder Micros
	// Taken is how many of cactusTrade's recorded unsold shares the holder's hand sales took
	// (Q1). They are not cactusTrade's any more: never stopped or sold by it.
	Taken Micros
	// Seen is Trading 212's quantity at the last decided observation.
	Seen      Micros
	UpdatedAt time.Time
	// Version is the stored version this ledger was read at (0 = never stored): a save with a
	// stale version fails with ErrConflict, so two observers never both apply one hand trade.
	Version int64
}

// Ours is what is left of cactusTrade's shares in the ticker: recorded (what its open
// positions in the ticker bought and have not sold) less what the holder's hand sales took.
func (l T212TickerLedger) Ours(recorded Micros) Micros { return max(recorded-max(l.Taken, 0), 0) }

// Validate checks a ledger before it is stored.
func (l T212TickerLedger) Validate() error {
	switch {
	case l.AccountID == "":
		return Invalid("accountId", "required")
	case l.Ticker == "" || len(l.Ticker) > 64:
		return Invalid("ticker", "1–64 characters")
	case l.Holder < 0 || l.Taken < 0 || l.Seen < 0:
		return Invalid("holder", "quantities are never negative")
	case l.UpdatedAt.IsZero():
		return Invalid("updatedAt", "required")
	}
	return nil
}

// T212Observation is one reading of a ticker on a Trading 212 account.
type T212Observation struct {
	// Quantity is Trading 212's quantity in the ticker (0 when it lists no position).
	Quantity Micros
	// Recorded is what cactusTrade's open positions in the ticker bought and have not sold.
	Recorded Micros
	// Settled: no order of ours in the ticker can have changed Quantity without cactusTrade's
	// records showing it (T212ObservationSettled). Only a settled observation is decided.
	Settled bool
	// Forced: a person resolved the ticker's hold "ours" — the reading is decided even when a
	// hand sale would take every share of cactusTrade's.
	Forced bool
	At     time.Time
}

// T212LedgerChange is what an observation found.
type T212LedgerChange string

// Ledger changes.
const (
	// T212LedgerSame: Trading 212's quantity is what the ledger and cactusTrade's records explain.
	T212LedgerSame T212LedgerChange = "same"
	// T212LedgerHandBuy: the holder bought shares by hand (Holder rose).
	T212LedgerHandBuy T212LedgerChange = "hand_buy"
	// T212LedgerHandSale: the holder sold shares by hand (cactusTrade's first, Q1).
	T212LedgerHandSale T212LedgerChange = "hand_sale"
	// T212LedgerUndecidable: the quantity differs from what is explained while an order of ours
	// may still explain it: nothing is changed (sells stay capped by both readings).
	T212LedgerUndecidable T212LedgerChange = "undecidable"
)

// T212Observed is the result of an observation: the new ledger and what changed.
type T212Observed struct {
	Ledger T212TickerLedger
	Change T212LedgerChange
	// Bought is a hand buy's quantity; Sold a hand sale's, of which FromOurs came off
	// cactusTrade's shares.
	Bought, Sold, FromOurs Micros
}

// Observe folds one reading of the ticker into the ledger (R97-c, Q1). With no open position
// of cactusTrade's in the ticker every share is the holder's. Otherwise a quantity above what
// is explained (Holder + Ours) is a hand buy, added to Holder; one below is a hand sale, taken
// from cactusTrade's shares first (Taken) and only beyond them from Holder. An unsettled
// observation that does not match, or a reading that cannot be (negative), changes nothing
// (T212LedgerUndecidable). The ledger's Version is kept (the store compares it).
func (l T212TickerLedger) Observe(obs T212Observation) T212Observed {
	if obs.Quantity < 0 || obs.Recorded < 0 {
		return T212Observed{Ledger: l, Change: T212LedgerUndecidable}
	}
	n := l
	n.Taken = min(max(n.Taken, 0), obs.Recorded) // shares sold by cactusTrade since are no longer taken
	ours := n.Ours(obs.Recorded)
	expected := n.Holder + ours
	q := obs.Quantity
	if q == expected {
		if n.Taken != l.Taken || n.Seen != q {
			n.Seen, n.UpdatedAt = q, obs.At
		}
		return T212Observed{Ledger: n, Change: T212LedgerSame}
	}
	if !obs.Settled && !obs.Forced {
		return T212Observed{Ledger: l, Change: T212LedgerUndecidable}
	}
	if q < expected && ours > 0 && expected-q >= ours && !obs.Forced {
		// Every share of cactusTrade's gone: a late-listed fill of ours reads the same.
		return T212Observed{Ledger: l, Change: T212LedgerUndecidable}
	}
	out := T212Observed{Change: T212LedgerHandBuy}
	if q > expected {
		out.Bought = q - expected
		n.Holder += out.Bought
	} else {
		out.Change = T212LedgerHandSale
		out.Sold = expected - q
		out.FromOurs = min(out.Sold, ours)
		n.Taken += out.FromOurs
		n.Holder -= out.Sold - out.FromOurs // never below 0: q ≥ 0
	}
	n.Seen, n.UpdatedAt = q, obs.At
	out.Ledger = n
	return out
}

// T212SellInput is what bounds a new sell of ours (a stop or a sale) of one position.
type T212SellInput struct {
	// Unsold is what the position bought and has not sold (AgentPosition.Unsold).
	Unsold Micros
	// Recorded is what all of cactusTrade's open positions in the ticker have not sold.
	Recorded Micros
	// Quantity and Available are Trading 212's quantity in the ticker and its
	// quantityAvailableForTrading.
	Quantity, Available Micros
	// Resting is what the sell orders of ours that are not final may still sell in the ticker.
	Resting Micros
	// Step is the quantity step (0 = none).
	Step Micros
}

// T212SellCap is the most a new sell of ours may sell (D44, R97-c): the position's unsold
// quantity, what is left of cactusTrade's shares in the ticker (Ours), Trading 212's quantity
// less the holder's shares, and what Trading 212 makes available — whichever is least — less
// what our resting sells may still sell, cut down to the step. Never below 0. A sell within it
// leaves Trading 212 holding at least the holder's shares whatever our resting sells do.
func T212SellCap(l T212TickerLedger, in T212SellInput) Micros {
	q := min(in.Unsold, l.Ours(in.Recorded), in.Quantity-max(l.Holder, 0), in.Available) - max(in.Resting, 0)
	if q <= 0 {
		return 0
	}
	if in.Step > 0 {
		q -= q % in.Step
	}
	return q
}

// T212StopsFit reports whether the sells of ours resting in the ticker (their remaining
// quantity) fit what is left of cactusTrade's shares there: at most Ours and at most Trading
// 212's quantity less the holder's shares. A stop that does not fit (after a hand sale took
// cactusTrade's shares) could sell the holder's: it is cancelled and placed again at the cap.
func T212StopsFit(l T212TickerLedger, recorded, quantity, resting Micros) bool {
	return resting <= min(l.Ours(recorded), quantity-max(l.Holder, 0))
}

// T212ObservationSettled reports whether a reading of a ticker's quantity taken at asOf can be
// decided: no order of ours in the ticker (ours: its buys, stops and sales) can have changed
// the quantity without cactusTrade's records showing it. open is Trading 212's open orders
// read AFTER the positions (a fill is never undone, so a stop listed there unfilled was
// unfilled when the positions were read). Not settled: a buy or a sale of ours not final; an
// order of ours without a Trading 212 id not final; a stop not final that open does not list,
// or lists with more filled than recorded; or a fill of ours recorded less than
// FillVisibleAfter before asOf (Trading 212 may not show it yet).
func T212ObservationSettled(ours []Order, open []BrokerOrder, asOf time.Time) bool {
	for _, o := range ours {
		if o.Kind != OrderOpen && o.Kind != OrderStop && o.Kind != OrderClose {
			continue
		}
		if o.State.Final() {
			if (o.Filled > 0 || o.Kind == OrderOpen && o.State == OrderFilled) && asOf.Sub(o.UpdatedAt) < FillVisibleAfter {
				return false
			}
			continue
		}
		if o.Kind != OrderStop || o.EtoroOrderID <= 0 {
			return false
		}
		i := slices.IndexFunc(open, func(b BrokerOrder) bool { return b.ID == o.EtoroOrderID })
		if i < 0 || open[i].FilledQuantity > o.Filled {
			return false
		}
	}
	return true
}
