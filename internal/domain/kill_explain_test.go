package domain

import (
	"strings"
	"testing"
	"time"
)

// The 2026-12-06 16:50 kill of the eToro demo account, as it was before D100: the highest value
// counted a pending order of $11,967.32 that eToro then refused; cash never moved. (A broker
// that takes the cash of a pending order, Trading 212, still counts it.)
func TestDrawdownTripPendingOrderGone(t *testing.T) {
	tr := DrawdownTrip{
		At: time.Date(2026, 12, 6, 16, 50, 29, 0, time.UTC), Currency: "USD",
		Now:       EquitySplit{Cash: 10_171_180, PendingCounted: true},
		HighWater: 11_367_912, HighWaterAt: time.Date(2026, 12, 6, 16, 49, 0, 0, time.UTC),
		HighSplit: SplitOf(11_367_912, 10_171_180, 1_196_732, true), Limit: 1_000,
	}
	if got, want := tr.Reason(), "Drawdown limit: the account value fell $11,967.32 (10.5 %) below its highest value; the limit is a fall of 10.0 %, so the kill switch was turned on."; got != want {
		t.Fatalf("Reason = %q\nwant %q", got, want)
	}
	d := tr.Detail()
	for _, want := range []string{
		"At 16:50 UTC on 6 Dec 2026 the account value was $101,711.80: $11,967.32 (10.5 %) below its highest value of $113,679.12.",
		"The drawdown limit stops trading at a fall of 10.0 %, so the kill switch was turned on.",
		"Highest value, at 16:49 UTC on 6 Dec 2026: cash $101,711.80, pending orders $11,967.32, open positions $0.00.",
		"Value at the stop: cash $101,711.80, pending orders $0.00, open positions $0.00.",
		"The highest value counted $11,967.32 of orders still waiting to be filled; $11,967.32 of them are no longer counted.",
		"An order that is refused or cancelled leaves the count without any money being lost.",
		"also those not opened by cactusTrade.",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("Detail lacks %q:\n%s", want, d)
		}
	}
	for _, not := range []string{"cash is", "positions are worth"} {
		if strings.Contains(d, not) {
			t.Errorf("Detail says %q though it did not change:\n%s", not, d)
		}
	}
	if len(d) > 2000 {
		t.Fatalf("Detail is %d characters (the column holds 2000)", len(d))
	}
}

// A real loss: cash and positions fell, nothing was pending.
func TestDrawdownTripLoss(t *testing.T) {
	tr := DrawdownTrip{
		At: time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC), Currency: "GBP",
		Now:       EquitySplit{Cash: 800_00, Positions: 100_00},
		HighWater: 1_000_00, HighWaterAt: time.Date(2026, 12, 7, 9, 5, 0, 0, time.UTC),
		HighSplit: SplitOf(1_000_00, 850_00, 0, true), Limit: 1_000,
	}
	d := tr.Detail()
	for _, want := range []string{"£900.00", "£100.00 (10.0 %)", "The cash is £50.00 lower", "The open positions are worth £50.00 less"} {
		if !strings.Contains(d, want) {
			t.Errorf("Detail lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "waiting to be filled") {
		t.Errorf("Detail blames pending orders:\n%s", d)
	}
}

// A mark raised before R102: when and what it held are unknown, so they are not claimed.
func TestDrawdownTripHighWaterUnknown(t *testing.T) {
	tr := DrawdownTrip{At: time.Date(2026, 12, 6, 16, 45, 0, 0, time.UTC), Now: EquitySplit{Cash: 131_95, Pending: 15_92, PendingCounted: true}, HighWater: 181_14, Limit: 1_000}
	d := tr.Detail()
	if strings.Contains(d, "Highest value, at") || strings.Contains(d, "no longer counted") {
		t.Fatalf("Detail claims what it does not know:\n%s", d)
	}
	if !strings.Contains(d, "Value at the stop: cash $131.95, pending orders $15.92, open positions $0.00.") || !strings.Contains(tr.Reason(), "$33.27 (18.3 %)") {
		t.Fatalf("Reason %q Detail:\n%s", tr.Reason(), d)
	}
}

func TestPortfolioSplitAddsUpToEquity(t *testing.T) {
	for _, held := range []bool{false, true} {
		pf := Portfolio{AvailableCash: 1_000, PendingOpen: 250, PendingHeld: held, Positions: []Position{{Amount: 500, UnrealisedPnL: -30}, {Amount: 100, UnrealisedPnL: 7}}}
		s := pf.Split()
		if s.Equity() != pf.Equity() || s.Positions != 577 || s.Pending != 250 || s.Cash != 1_000 || s.PendingCounted != held {
			t.Fatalf("held %v: split = %+v, equity %s", held, s, pf.Equity())
		}
		if got := SplitOf(pf.Equity(), 1_000, 250, held); got != s {
			t.Fatalf("held %v: SplitOf = %+v", held, got)
		}
	}
	if pctText(-1_055) != "-10.5 %" || pctText(0) != "0.0 %" {
		t.Fatal(pctText(-1_055))
	}
}

// D100 (owner, 2026-12-06): on eToro a pending order's cash is still in the credit, so the
// account value leaves the order out; a refused order then changes nothing. Trading 212 takes
// the cash of a pending order, so its value counts it.
func TestEquityPendingOrdersD100(t *testing.T) {
	etoro := Portfolio{AvailableCash: 131_95, PendingOpen: 15_88}
	if etoro.Equity() != 131_95 {
		t.Fatalf("eToro value with a pending order = %s, want the cash $131.95", etoro.Equity())
	}
	refused := Portfolio{AvailableCash: 131_95}
	if refused.Equity() != etoro.Equity() {
		t.Fatal("a refused order moved the eToro value")
	}
	t212 := T212Account{AvailableToTrade: 900_00, ReservedForOrders: 100_00}.Portfolio(nil, nil)
	if t212.Equity() != 1_000_00 || !t212.PendingHeld {
		t.Fatalf("Trading 212 value = %s (held %v), want the reserved cash counted", t212.Equity(), t212.PendingHeld)
	}
	tr := DrawdownTrip{
		At: time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC), Now: etoro.Split(), HighWater: 150_00,
		HighWaterAt: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC), HighSplit: SplitOf(150_00, 150_00, 20_00, false), Limit: 1_000,
	}
	d := tr.Detail()
	for _, want := range []string{
		"Value at the stop: cash $131.95, open positions $0.00 (pending orders $15.88, not counted: their cash is still in the cash).",
		"Highest value, at 09:00 UTC on 7 Dec 2026: cash $150.00, open positions $0.00 (pending orders $20.00, not counted",
		"The cash is $18.05 lower",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("Detail lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "waiting to be filled") {
		t.Errorf("Detail blames uncounted pending orders:\n%s", d)
	}
}
