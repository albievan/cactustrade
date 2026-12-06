package domain

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

func TestInvestedByAsset(t *testing.T) {
	since := time.Date(2026, 12, 4, 22, 0, 0, 0, time.UTC)
	in := since.Add(3 * time.Hour)
	orders := []Order{
		{RequestID: "s1", Kind: OrderOpen, Amount: 1_000, State: OrderFilled, CreatedAt: in},
		{RequestID: "c1", Kind: OrderOpen, Asset: AssetCrypto, Amount: 2_000, State: OrderFilled, CreatedAt: in},
		{RequestID: "c2", Kind: OrderOpen, Asset: AssetCrypto, Amount: 500, State: OrderPending, CreatedAt: in},       // not filled
		{RequestID: "s0", Kind: OrderOpen, Amount: 9_000, State: OrderFilled, CreatedAt: since.Add(-time.Minute)},     // yesterday
		{RequestID: "x1", Kind: OrderClose, Amount: 1_000, State: OrderFilled, CreatedAt: in, PositionID: 1},          // not an entry
		{RequestID: "u1", Kind: OrderOpen, Asset: AssetClass("bond"), Amount: 300, State: OrderFilled, CreatedAt: in}, // unknown class
	}
	positions := []Position{
		{ID: 1, Amount: 1_000, UnrealisedPnL: 50},
		{ID: 2, Asset: AssetCrypto, Amount: 2_000, UnrealisedPnL: -300},
		{ID: 3, Asset: AssetCrypto, Amount: 700, PnLUnknown: true},
	}
	got := InvestedByAsset(AssetSplitInput{
		Orders: orders, Since: since, Positions: positions,
		Shares: AgentRunning, Crypto: AgentPaused, WithCrypto: true,
	})
	want := []AssetSplit{
		{Asset: AssetShare, Agent: AgentRunning, Positions: 1, Invested: 1_000, Unrealised: 50, Value: 1_050, Trades: 1, Traded: 1_000, Since: since},
		{Asset: AssetCrypto, Agent: AgentPaused, Positions: 2, Invested: 2_700, Unrealised: -300, Value: 2_400, PnLUnknown: 1, Trades: 1, Traded: 2_000, Since: since},
		{Asset: AssetUnknown, Trades: 1, Traded: 300, Since: since},
	}
	if len(got) != len(want) {
		t.Fatalf("rows %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Crypto counts from the current risk day (its session runs every day), shares from the last
// day with a fill; refused entries are counted with the platform's latest reason (owner,
// 2026-12-06).
func TestInvestedByAssetRefusedAndCryptoToday(t *testing.T) {
	friday := time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)
	at := today.Add(19 * time.Hour)
	orders := []Order{
		{RequestID: "s1", Kind: OrderOpen, Amount: 1_000, State: OrderFilled, CreatedAt: friday.Add(time.Hour)},
		{RequestID: "c0", Kind: OrderOpen, Asset: AssetCrypto, Amount: 1_500, State: OrderRejected, Reason: "old", CreatedAt: friday.Add(2 * time.Hour), UpdatedAt: friday.Add(2 * time.Hour)},
		{RequestID: "c1", Kind: OrderOpen, Asset: AssetCrypto, Amount: 1_500, State: OrderRejected, Reason: "first", CreatedAt: at, UpdatedAt: at},
		{RequestID: "c2", Kind: OrderOpen, Asset: AssetCrypto, Amount: 1_600, State: OrderRejected, Reason: "latest", CreatedAt: at.Add(time.Minute), UpdatedAt: at.Add(time.Minute)},
		{RequestID: "c3", Kind: OrderClose, Asset: AssetCrypto, Amount: 1_600, State: OrderRejected, Reason: "a close", CreatedAt: at.Add(2 * time.Minute), UpdatedAt: at.Add(2 * time.Minute)},
	}
	got := InvestedByAsset(AssetSplitInput{Orders: orders, Since: friday, Today: today, Shares: AgentRunning, Crypto: AgentRunning, WithCrypto: true})
	if len(got) != 2 {
		t.Fatalf("rows %+v", got)
	}
	if s := got[0]; s.Since != friday || s.Trades != 1 || s.Refused != 0 {
		t.Errorf("shares %+v", s)
	}
	if c := got[1]; c.Since != today || c.Trades != 0 || c.Refused != 2 || c.RefusedReason != "latest" {
		t.Errorf("crypto %+v", c)
	}
}

func TestInvestedByAssetEmptyAndTrading212(t *testing.T) {
	// Nothing traded: shares and crypto are still there with their agents; no unknown row.
	got := InvestedByAsset(AssetSplitInput{Shares: AgentStopped, Crypto: AgentRunning, WithCrypto: true})
	if len(got) != 2 || got[0].Asset != AssetShare || got[1].Asset != AssetCrypto || got[1].Agent != AgentRunning {
		t.Fatalf("empty: %+v", got)
	}
	// Trading 212: no crypto row; a crypto position is never hidden or counted as a share.
	got = InvestedByAsset(AssetSplitInput{Positions: []Position{{ID: 9, Asset: AssetCrypto, Amount: 100}}, WithCrypto: false})
	if len(got) != 2 || got[0].Asset != AssetShare || got[0].Positions != 0 || got[1].Asset != AssetUnknown || got[1].Positions != 1 {
		t.Fatalf("trading 212: %+v", got)
	}
}

func TestInvestedByAssetSaturates(t *testing.T) {
	ps := []Position{{ID: 1, Amount: math.MaxInt64}, {ID: 2, Amount: math.MaxInt64}}
	got := InvestedByAsset(AssetSplitInput{Positions: ps, WithCrypto: true})
	if got[0].Invested != math.MaxInt64 || got[0].Value != math.MaxInt64 {
		t.Fatalf("not saturated: %+v", got[0])
	}
}

// The rows' sums are the account's totals: every position and filled entry since Since is in
// exactly one row, whatever the classes.
func TestInvestedByAssetSumsProperty(t *testing.T) {
	r := rand.New(rand.NewPCG(98, 2026))
	since := time.Date(2026, 12, 4, 22, 0, 0, 0, time.UTC)
	classes := []AssetClass{"", AssetShare, AssetCrypto, AssetClass("junk")}
	for range 2000 {
		var ps []Position
		var os []Order
		var wantPos, wantTrades int
		var wantInv, wantTraded int64
		for i := range r.IntN(8) {
			p := Position{ID: int64(i + 1), Asset: classes[r.IntN(len(classes))], Amount: Cents(r.Int64N(1_000_000)), UnrealisedPnL: Cents(r.Int64N(20_000) - 10_000)}
			ps = append(ps, p)
			wantPos++
			wantInv += int64(p.Amount)
		}
		for i := range r.IntN(8) {
			o := Order{
				RequestID: string(rune('a' + i)), Kind: OrderOpen, Asset: classes[r.IntN(len(classes))], Amount: Cents(r.Int64N(1_000_000) + 1),
				State: []OrderState{OrderFilled, OrderPending, OrderRejected}[r.IntN(3)], CreatedAt: since.Add(time.Duration(r.IntN(48)-24) * time.Hour),
			}
			os = append(os, o)
			if o.State == OrderFilled && !o.CreatedAt.Before(since) {
				wantTrades++
				wantTraded += int64(o.Amount)
			}
		}
		withCrypto := r.IntN(2) == 0
		rows := InvestedByAsset(AssetSplitInput{Orders: os, Since: since, Positions: ps, WithCrypto: withCrypto})
		var gotPos, gotTrades int
		var gotInv, gotTraded int64
		for _, row := range rows {
			if row.Asset == AssetCrypto && !withCrypto {
				t.Fatal("crypto row without crypto")
			}
			gotPos += row.Positions
			gotTrades += row.Trades
			gotInv += int64(row.Invested)
			gotTraded += int64(row.Traded)
		}
		if gotPos != wantPos || gotTrades != wantTrades || gotInv != wantInv || gotTraded != wantTraded {
			t.Fatalf("sums: positions %d/%d trades %d/%d invested %d/%d traded %d/%d", gotPos, wantPos, gotTrades, wantTrades, gotInv, wantInv, gotTraded, wantTraded)
		}
	}
}
