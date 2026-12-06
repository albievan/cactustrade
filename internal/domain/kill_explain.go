package domain

import (
	"fmt"
	"strings"
	"time"
)

// EquitySplit is what an account value is made of: the available cash, the money in pending
// orders and the open positions (amount plus unrealised P&L). Equity is their sum
// (Portfolio.Equity).
type EquitySplit struct {
	Cash      Cents
	Pending   Cents
	Positions Cents
	// PendingCounted: the pending orders are part of the value (Portfolio.PendingHeld; D100).
	PendingCounted bool
}

// Equity is the account value the split adds up to.
func (s EquitySplit) Equity() Cents {
	if s.PendingCounted {
		return s.Cash + s.Pending + s.Positions
	}
	return s.Cash + s.Positions
}

// Split is the portfolio's account value by part; Split().Equity() == Equity().
func (p Portfolio) Split() EquitySplit {
	s := EquitySplit{Cash: p.AvailableCash, Pending: p.PendingOpen, PendingCounted: p.PendingHeld}
	for _, pos := range p.Positions {
		s.Positions += pos.Amount + pos.UnrealisedPnL
	}
	return s
}

// SplitOf is the split of equity whose cash and pending parts are known: the open positions
// are the rest. counted says whether the pending orders are part of equity (D100).
func SplitOf(equity, cash, pending Cents, counted bool) EquitySplit {
	s := EquitySplit{Cash: cash, Pending: pending, PendingCounted: counted, Positions: equity - cash}
	if counted {
		s.Positions -= pending
	}
	return s
}

// DrawdownTrip is what the drawdown limit saw when it turned an account's kill switch on
// (owner, 2026-12-06: "i need to know why and it needs to be on the dashboard in plain english
// with facts"). Reason is the one line; Detail the facts in plain English.
type DrawdownTrip struct {
	At          time.Time
	Currency    string      // the account currency ("USD" on eToro)
	Now         EquitySplit // the account value that tripped it
	HighWater   Cents
	HighWaterAt time.Time   // zero when unknown (a mark raised before R102)
	HighSplit   EquitySplit // valid only when HighWaterAt is set
	Limit       BasisPoints
}

// fall is how far the value is below the high-water mark, in cents and basis points.
func (t DrawdownTrip) fall() (Cents, int64) {
	drop := t.HighWater - t.Now.Equity()
	if t.HighWater <= 0 {
		return drop, 0
	}
	return drop, mulDivTrunc(int64(drop), 10_000, int64(t.HighWater))
}

// Reason is the kill's one-line reason in plain English.
func (t DrawdownTrip) Reason() string {
	drop, bp := t.fall()
	return fmt.Sprintf("Drawdown limit: the account value fell %s (%s) below its highest value; the limit is a fall of %s, so the kill switch was turned on.",
		t.money(drop), pctText(bp), pctText(int64(t.Limit)))
}

// Detail is the kill's explanation in plain English: when, the figures, what each value was
// made of, and what pending orders had to do with it.
func (t DrawdownTrip) Detail() string {
	drop, bp := t.fall()
	var b strings.Builder
	fmt.Fprintf(&b, "At %s the account value was %s: %s (%s) below its highest value of %s. "+
		"The drawdown limit stops trading at a fall of %s, so the kill switch was turned on.",
		when(t.At), t.money(t.Now.Equity()), t.money(drop), pctText(bp), t.money(t.HighWater), pctText(int64(t.Limit)))
	if !t.HighWaterAt.IsZero() {
		fmt.Fprintf(&b, " Highest value, at %s: %s.", when(t.HighWaterAt), t.parts(t.HighSplit))
	}
	fmt.Fprintf(&b, " Value at the stop: %s.", t.parts(t.Now))
	if !t.HighWaterAt.IsZero() && t.HighSplit.PendingCounted && t.HighSplit.Pending > t.Now.Pending {
		fmt.Fprintf(&b, " The highest value counted %s of orders still waiting to be filled; %s of them are no longer counted. "+
			"An order that is refused or cancelled leaves the count without any money being lost.",
			t.money(t.HighSplit.Pending), t.money(t.HighSplit.Pending-t.Now.Pending))
	}
	if !t.HighWaterAt.IsZero() && t.HighSplit.Cash > t.Now.Cash {
		fmt.Fprintf(&b, " The cash is %s lower than at the highest value.", t.money(t.HighSplit.Cash-t.Now.Cash))
	}
	if !t.HighWaterAt.IsZero() && t.HighSplit.Positions > t.Now.Positions {
		fmt.Fprintf(&b, " The open positions are worth %s less than at the highest value.", t.money(t.HighSplit.Positions-t.Now.Positions))
	}
	b.WriteString(" The value counts every position on the account, also those not opened by cactusTrade.")
	return b.String()
}

func (t DrawdownTrip) parts(s EquitySplit) string {
	if !s.PendingCounted {
		// D100: eToro keeps a pending order's cash in the credit until it fills.
		return fmt.Sprintf("cash %s, open positions %s (pending orders %s, not counted: their cash is still in the cash)",
			t.money(s.Cash), t.money(s.Positions), t.money(s.Pending))
	}
	return fmt.Sprintf("cash %s, pending orders %s, open positions %s", t.money(s.Cash), t.money(s.Pending), t.money(s.Positions))
}

func (t DrawdownTrip) money(c Cents) string { return FormatMoney(cmpOrStr(t.Currency, "USD"), c) }

func cmpOrStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// pctText writes basis points as a percentage with one decimal ("10.5 %"), truncated.
func pctText(bp int64) string {
	sign := ""
	if bp < 0 {
		sign, bp = "-", -bp
	}
	return fmt.Sprintf("%s%d.%d %%", sign, bp/100, (bp%100)/10)
}

func when(t time.Time) string { return t.UTC().Format("15:04 UTC on 2 Jan 2006") }
