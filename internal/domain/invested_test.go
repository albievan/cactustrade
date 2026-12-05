package domain

import (
	"math"
	"testing"
	"time"
)

func TestOrderInvested(t *testing.T) {
	at := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	entry := Order{RequestID: "e1", Kind: OrderOpen, Amount: 2_641, State: OrderFilled, PositionID: 77, CreatedAt: at}
	partial := Order{RequestID: "e2", Kind: OrderOpen, Platform: PlatformTrading212, Amount: 1_000, Quantity: 4_000_000, Filled: 1_000_000, State: OrderPartial, PositionID: 78}
	partialEtoro := Order{RequestID: "e3", Kind: OrderOpen, Amount: 900, State: OrderPartial, PositionID: 79}
	rejected := Order{RequestID: "e4", Kind: OrderOpen, Amount: 1_914, State: OrderRejected}
	entries := EntriesByPosition([]Order{entry, partial, partialEtoro, rejected, {Kind: OrderClose, PositionID: 77, State: OrderFilled}})
	if len(entries) != 3 || entries[77].RequestID != "e1" {
		t.Fatalf("entries %+v", entries)
	}
	for _, tt := range []struct {
		name string
		o    Order
		want Cents
		ok   bool
	}{
		{"filled entry", entry, 2_641, true},
		{"partly filled T212 buy: its share", partial, 250, true},
		{"partly filled eToro entry: its amount", partialEtoro, 900, true},
		{"rejected entry", rejected, 0, false},
		{"pending entry", Order{Kind: OrderOpen, Amount: 500, State: OrderPending}, 0, false},
		{"close of a known entry", Order{Kind: OrderClose, PositionID: 77, State: OrderFilled}, 2_641, true},
		{"sell stop of a known entry", Order{Kind: OrderStop, PositionID: 78, State: OrderPending}, 250, true},
		{"close of an unknown entry", Order{Kind: OrderClose, PositionID: 5}, 0, false},
		{"close without a position", Order{Kind: OrderClose}, 0, false},
		{"cancel", Order{Kind: OrderCancel, PositionID: 77}, 0, false},
	} {
		if got, ok := OrderInvested(tt.o, entries); got != tt.want || ok != tt.ok {
			t.Errorf("%s: got %d %v, want %d %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestInvestedByExchange(t *testing.T) {
	since := time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)
	in := since.Add(17 * time.Hour)
	markets := map[InstrumentID]Market{1: MarketNYSE, 2: MarketLSE, 3: MarketNYSE}
	orders := []Order{
		{Kind: OrderOpen, Instrument: 1, Amount: 1_609, State: OrderFilled, CreatedAt: in},
		{Kind: OrderOpen, Instrument: 3, Amount: 1_934, State: OrderFilled, CreatedAt: in},
		{Kind: OrderOpen, Instrument: 2, Amount: 2_641, State: OrderFilled, CreatedAt: in},
		{Kind: OrderOpen, Instrument: 9, Amount: 100, State: OrderFilled, CreatedAt: in},                        // exchange not known
		{Kind: OrderOpen, Instrument: 1, Amount: 1_914, State: OrderRejected, CreatedAt: in},                    // nothing invested
		{Kind: OrderOpen, Instrument: 2, Amount: 5_000, State: OrderFilled, CreatedAt: since.Add(-time.Second)}, // yesterday
		{Kind: OrderClose, Instrument: 1, PositionID: 1, State: OrderFilled, CreatedAt: in},                     // not an entry
	}
	got := InvestedByExchange(orders, since, []Position{{Instrument: 2, Amount: 2_600}, {Instrument: 4, Amount: 50}}, markets)
	want := []ExchangeInvested{
		{Market: MarketLSE, Trades: 1, Traded: 2_641, Positions: 1, Open: 2_600},
		{Market: MarketNYSE, Trades: 2, Traded: 3_543},
		{Market: "", Trades: 1, Traded: 100, Positions: 1, Open: 50},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %+v, want %+v", i, got[i], want[i])
		}
	}
	if xs := InvestedByExchange(nil, since, nil, nil); len(xs) != 0 {
		t.Errorf("nothing: %+v", xs)
	}
	huge := InvestedByExchange([]Order{
		{Kind: OrderOpen, Instrument: 1, Amount: math.MaxInt64, State: OrderFilled, CreatedAt: in},
		{Kind: OrderOpen, Instrument: 1, Amount: math.MaxInt64, State: OrderFilled, CreatedAt: in},
	}, since, nil, markets)
	if huge[0].Traded != math.MaxInt64 {
		t.Errorf("saturation: %+v", huge)
	}
}

func TestInvestedDay(t *testing.T) {
	now := time.Date(2026, 12, 4, 23, 58, 0, 0, time.UTC) // after 22:00 UTC: a new risk day
	today := RiskDayStart(now)
	fri := Order{Kind: OrderOpen, Amount: 2_641, State: OrderFilled, CreatedAt: time.Date(2026, 12, 4, 15, 16, 0, 0, time.UTC)}
	thu := Order{Kind: OrderOpen, Amount: 100, State: OrderFilled, CreatedAt: time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)}
	rejected := Order{Kind: OrderOpen, Amount: 100, State: OrderRejected, CreatedAt: now.Add(-time.Minute)}
	if got := InvestedDay([]Order{thu, fri, rejected}, now); !got.Equal(RiskDayStart(fri.CreatedAt)) {
		t.Errorf("latest day = %s", got)
	}
	if got := InvestedDay(nil, now); !got.Equal(today) {
		t.Errorf("nothing = %s", got)
	}
	todays := Order{Kind: OrderOpen, Amount: 5, State: OrderFilled, CreatedAt: now.Add(-time.Minute)}
	if got := InvestedDay([]Order{fri, todays}, now); !got.Equal(today) {
		t.Errorf("today = %s", got)
	}
}

// TestInvestedByExchangeCrypto (R96 96.13): a coin's entries and positions make a row of their
// own, the CRYPTO market's, after the share markets and before the unknown exchange.
func TestInvestedByExchangeCrypto(t *testing.T) {
	at := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	const btc, aapl, sap InstrumentID = 100000, 1, 2
	orders := []Order{
		{RequestID: "b1", Kind: OrderOpen, Asset: AssetCrypto, Instrument: btc, Amount: 300_00, State: OrderFilled, CreatedAt: at},
		{RequestID: "b2", Kind: OrderOpen, Asset: AssetCrypto, Instrument: btc, Amount: 200_00, State: OrderFilled, CreatedAt: at},
		{RequestID: "a1", Kind: OrderOpen, Instrument: aapl, Amount: 1_000_00, State: OrderFilled, CreatedAt: at},
		{RequestID: "s1", Kind: OrderOpen, Instrument: sap, Amount: 50_00, State: OrderFilled, CreatedAt: at},
	}
	positions := []Position{{ID: 9, Instrument: btc, Amount: 300_00, Asset: AssetCrypto}}
	markets := map[InstrumentID]Market{btc: MarketCrypto, aapl: MarketNYSE}
	got := InvestedByExchange(orders, at, positions, markets)
	want := []ExchangeInvested{
		{Market: MarketNYSE, Trades: 1, Traded: 1_000_00},
		{Market: MarketCrypto, Trades: 2, Traded: 500_00, Positions: 1, Open: 300_00},
		{Market: "", Trades: 1, Traded: 50_00},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if MarketCrypto.Label() == "" {
		t.Fatal("the crypto row has no label")
	}
}
