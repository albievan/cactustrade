package domain

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// btcSearch is eToro's answer to a search for BTC on the demo account (2026-12-05, read
// only), copied from internal/adapters/etoro/testdata/recorded/probe-2026-12-05/btc_search.json
// (the domain package reads no files).
//
//go:embed testdata/probe-2026-12-05-btc_search.json
var btcSearch []byte

type searchHit struct {
	DisplayName  string `json:"displayName"`
	ExchangeID   int64  `json:"exchangeId"`
	InstrumentID int64  `json:"instrumentId"`
	Symbol       string `json:"symbol"`
	Type         string `json:"type"`
}

func btcHits(t *testing.T) map[string]searchHit {
	t.Helper()
	var doc struct {
		Results []searchHit `json:"results"`
	}
	if err := json.Unmarshal(btcSearch, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]searchHit{}
	for _, h := range doc.Results {
		out[h.Symbol] = h
	}
	return out
}

func TestAssetClassOf(t *testing.T) {
	hits := btcHits(t)
	tests := []struct {
		symbol string
		class  AssetClass
		coin   bool
	}{
		{"BTC", AssetCrypto, true},
		{"BCH", AssetCrypto, true},
		{"BTCEUR", AssetCrypto, false},
		{"BTCXLM", AssetCrypto, false},
		{"BTCGBP", AssetCrypto, false},
		{"BTCAUD", AssetCrypto, false},
		{"BTCCAD", AssetCrypto, false},
		{"BTCJPY", AssetCrypto, false},
		{"BTCCHF", AssetCrypto, false},
		{"IBIT", AssetShare, false},     // ETF
		{"ABTC", AssetShare, false},     // Stocks
		{"Crypto10", AssetShare, false}, // Indices
		{"BTC.US", AssetShare, false},   // an ETF whose symbol starts like a coin
		{"BTCS", AssetShare, false},     // a share
	}
	for _, tc := range tests {
		t.Run(tc.symbol, func(t *testing.T) {
			h, ok := hits[tc.symbol]
			if !ok {
				t.Fatalf("%s is not in the recorded search", tc.symbol)
			}
			if got := AssetClassOf(h.Type, h.ExchangeID); got != tc.class {
				t.Fatalf("AssetClassOf(%q, %d) = %s, want %s", h.Type, h.ExchangeID, got, tc.class)
			}
			in := Instrument{ID: InstrumentID(h.InstrumentID), Symbol: h.Symbol, Name: h.DisplayName, Type: h.Type, ExchangeID: h.ExchangeID}
			if in.Asset() != tc.class {
				t.Fatalf("Instrument.Asset = %s", in.Asset())
			}
			if coin, why := in.IsCoin(); coin != tc.coin || (!coin && why == "") {
				t.Fatalf("IsCoin = %v %q, want %v", coin, why, tc.coin)
			}
		})
	}
	// Every crypto hit is on exchange 8; nothing else in the search is crypto.
	for _, h := range hits {
		if (AssetClassOf(h.Type, h.ExchangeID) == AssetCrypto) != (h.Type == "Crypto" && h.ExchangeID == 8) {
			t.Fatalf("%+v classified wrongly", h)
		}
	}
	for _, tc := range []struct {
		typ  string
		ex   int64
		want AssetClass
	}{
		{"crypto", 8, AssetCrypto},
		{" CRYPTO ", 8, AssetCrypto},
		{"Crypto", 4, AssetShare},
		{"Stocks", 8, AssetShare},
		{"", 8, AssetShare},
		{"Cryptos", 8, AssetShare},
	} {
		if got := AssetClassOf(tc.typ, tc.ex); got != tc.want {
			t.Errorf("AssetClassOf(%q, %d) = %s, want %s", tc.typ, tc.ex, got, tc.want)
		}
	}
	if !IsShare("Stocks") || IsShare("Crypto") {
		t.Fatal("IsShare changed")
	}
	var zero AssetClass
	if zero.Crypto() || !zero.Known() || zero.Norm() != AssetShare || AssetClass("bond").Known() || !AssetCrypto.Crypto() {
		t.Fatal("asset class helpers")
	}
}

func TestIsCryptoCoin(t *testing.T) {
	tests := []struct {
		name, typ   string
		ex          int64
		symbol, dsp string
		want        bool
	}{
		{"bitcoin", "Crypto", 8, "BTC", "Bitcoin", true},
		{"ethereum", "Crypto", 8, "ETH", "Ethereum", true},
		{"solana (CU9)", "Crypto", 8, "SOL", "Solana", true},
		{"lower-case symbol", "crypto", 8, "sol", "Solana", true},
		{"bitcoin/euro (CU9)", "Crypto", 8, "BTCEUR", "Bitcoin/Euro", false},
		{"bitcoin / stellar (CU9)", "Crypto", 8, "BTCXLM", "Bitcoin / Stellar ", false},
		{"pair named like a coin, fiat suffix", "Crypto", 8, "BTCEUR", "Bitcoin Euro", false},
		{"pair named like a coin, coin suffix", "Crypto", 8, "ETHBTC", "Ether Bitcoin", false},
		{"usd stablecoin refused (conservative)", "Crypto", 8, "PYUSD", "PayPal USD", false},
		{"no display name", "Crypto", 8, "BTC", "  ", false},
		{"symbol with a dot", "Crypto", 8, "BTC.X", "Bitcoin", false},
		{"symbol with a slash", "Crypto", 8, "BTC/EUR", "Bitcoin", false},
		{"symbol too long", "Crypto", 8, "ABCDEFGHIJK", "Something", false},
		{"empty symbol", "Crypto", 8, "", "Bitcoin", false},
		{"wrong exchange", "Crypto", 4, "BTC", "Bitcoin", false},
		{"an ETF", "ETF", 4, "IBIT", "iShares Bitcoin Trust", false},
		{"a share", "Stocks", 4, "ABTC", "American Bitcoin Corp", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, why := IsCryptoCoin(tc.typ, tc.ex, tc.symbol, tc.dsp)
			if got != tc.want || (!got && why == "") || (got && why != "") {
				t.Fatalf("IsCryptoCoin = %v %q, want %v", got, why, tc.want)
			}
		})
	}
}

func TestMarketFor(t *testing.T) {
	tests := []struct {
		typ         string
		ex          int64
		symbol, dsp string
		want        Market
		ok          bool
	}{
		{"Crypto", 8, "BTC", "Bitcoin", MarketCrypto, true},
		{"Crypto", 8, "BTCEUR", "Bitcoin/Euro", "", false}, // a pair is never mapped to NYSE
		{"Crypto", 8, "BTCXLM", "Bitcoin / Stellar ", "", false},
		{"Stocks", 4, "AAPL", "Apple", MarketNYSE, true},
		{"Stocks", 7, "BARC.L", "Barclays", MarketLSE, true},
		{"Stocks", 30, "CBA.ASX", "Commonwealth Bank", MarketASX, true},
		{"ETF", 38, "BITC.DE", "CoinShares Bitcoin ETP", "", false},
		{"Crypto", 4, "BTC", "Bitcoin", MarketNYSE, true}, // not crypto: the symbol rule (IsShare refuses it elsewhere)
	}
	for _, tc := range tests {
		got, ok := MarketFor(tc.typ, tc.ex, tc.symbol, tc.dsp)
		if got != tc.want || ok != tc.ok {
			t.Errorf("MarketFor(%q, %d, %q, %q) = %q %v, want %q %v", tc.typ, tc.ex, tc.symbol, tc.dsp, got, ok, tc.want, tc.ok)
		}
	}
	if MarketCrypto.Label() == "" || len(CryptoMarkets) != 1 || CryptoMarkets[0] != MarketCrypto {
		t.Fatal("crypto market")
	}
	for _, m := range Markets {
		if m == MarketCrypto {
			t.Fatal("Markets must stay shares only")
		}
	}
}

func TestEntriesAllowedCrypto(t *testing.T) {
	for _, tc := range []struct {
		m    Market
		want bool
	}{{MarketCrypto, true}, {MarketNYSE, true}, {MarketLSE, true}, {MarketASX, true}, {"XETRA", false}, {"", false}} {
		if got, why := EntriesAllowed(tc.m); got != tc.want || (!got && why == "") {
			t.Errorf("EntriesAllowed(%q) = %v %q", tc.m, got, why)
		}
	}
}

func bar(o, h, l, c Micros) Candle { return Candle{Open: o, High: h, Low: l, Close: c} }

func TestATR(t *testing.T) {
	tests := []struct {
		name string
		bars []Candle
		n    int
		want Micros
		ok   bool
	}{
		{"too few bars", []Candle{bar(10, 11, 9, 10), bar(10, 11, 9, 10)}, 2, 0, false},
		{"n zero", []Candle{bar(10, 11, 9, 10), bar(10, 11, 9, 10)}, 0, 0, false},
		{"high below low", []Candle{bar(10, 11, 9, 10), bar(10, 9, 11, 10)}, 1, 0, false},
		{"zero price", []Candle{bar(10, 11, 9, 10), bar(10, 11, 0, 10)}, 1, 0, false},
		// TRs: 2 (high − low), 4 (|high 14 − previous close 10|), 8 (|low 5 − previous close 13|).
		// n = 3: (2 + 4 + 8) / 3 = 4.67 → 5 (rounded up).
		{"first value is the mean", []Candle{bar(10, 11, 9, 10), bar(10, 11, 9, 10), bar(12, 14, 11, 13), bar(9, 10, 5, 6)}, 3, 5, true},
		// n = 2: (2 + 4) / 2 = 3, then (3 × 1 + 8) / 2 = 5.5 → 6 (rounded up).
		{"wilder smoothing rounds up", []Candle{bar(10, 11, 9, 10), bar(10, 11, 9, 10), bar(12, 14, 11, 13), bar(9, 10, 5, 6)}, 2, 6, true},
		{"gap counts", []Candle{bar(100, 100, 100, 100), bar(150, 150, 150, 150)}, 1, 50, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ATR(tc.bars, tc.n)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("ATR = %d %v, want %d %v", got, ok, tc.want, tc.ok)
			}
		})
	}
	// Property: the ATR is never below the smallest true range nor above the largest.
	r := rand.New(rand.NewPCG(96, 3))
	for range 2_000 {
		n := 1 + r.IntN(20)
		bars := make([]Candle, n+1+r.IntN(30))
		c := Micros(1_000_000 + r.Int64N(100_000_000_000))
		for i := range bars {
			lo := max(c-Micros(r.Int64N(int64(c)/5+1)), 1)
			hi := c + Micros(r.Int64N(int64(c)/5+1))
			bars[i] = bar(c, hi, lo, lo+Micros(r.Int64N(int64(hi-lo)+1)))
			c = bars[i].Close
		}
		atr, ok := ATR(bars, n)
		if !ok {
			t.Fatalf("ATR refused valid bars")
		}
		var lo, hi int64 = 1 << 62, 0
		for i := 1; i < len(bars); i++ {
			b, p := bars[i], bars[i-1].Close
			tr := max(int64(b.High-b.Low), absMicros(b.High-p), absMicros(b.Low-p))
			lo, hi = min(lo, tr), max(hi, tr)
		}
		if int64(atr) < lo || int64(atr) > hi+1 {
			t.Fatalf("ATR %d outside the true ranges [%d, %d]", atr, lo, hi)
		}
	}
}

var btcEligibility = Eligibility{Instrument: 100000, Symbol: "BTC", RealLong: true, MinPositionAmount: 1000, LongStop: StopRange{Min: 1000, Max: 10_000}}

func TestCryptoStop(t *testing.T) {
	entry := Micros(43_271_000_000) // $43,271
	tests := []struct {
		name string
		atr  Micros
		el   Eligibility
		want Micros
		err  bool
	}{
		{"calm: eToro's minimum + 0.5 %", 100_000_000, btcEligibility, entry - 4_543_455_000, false},
		{"volatile: 1.5 × ATR", 4_000_000_000, btcEligibility, entry - 6_000_000_000, false},
		{"too volatile: beyond 25 %", 8_000_000_000, btcEligibility, 0, true},
		{"beyond eToro's maximum", 4_000_000_000, Eligibility{LongStop: StopRange{Min: 1000, Max: 1200}}, 0, true},
		{"no ATR", 0, btcEligibility, 0, true},
		{"no bounds: 0.5 % or 1.5 × ATR", 1_000_000, Eligibility{}, entry - 216_355_000, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CryptoStop(entry, tc.atr, tc.el)
			if tc.err {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("CryptoStop = %d %v, want a refusal", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("CryptoStop = %d %v, want %d", got, err, tc.want)
			}
		})
	}
	if _, err := CryptoStop(0, 1, btcEligibility); err == nil {
		t.Fatal("no entry accepted")
	}
	// Property: for BTC's bounds (min 10 %) a stop is always at least 10.5 % below the entry,
	// at most 25 % below, at least 1.5 ATR below, and inside eToro's bounds.
	r := rand.New(rand.NewPCG(96, 4))
	for range 20_000 {
		e := Micros(1 + r.Int64N(200_000_000_000))
		atr := Micros(1 + r.Int64N(int64(e)/4+1))
		stop, err := CryptoStop(e, atr, btcEligibility)
		if err != nil {
			continue
		}
		dist := int64(e - stop)
		switch {
		case stop <= 0 || stop >= e:
			t.Fatalf("stop %d for entry %d", stop, e)
		case cmpMul(dist, 10_000, int64(e), 1050) < 0:
			t.Fatalf("stop %d less than 10.5 %% below %d", stop, e)
		case cmpMul(dist, 10_000, int64(e), 2500) > 0:
			t.Fatalf("stop %d more than 25 %% below %d", stop, e)
		case dist*2 < int64(atr)*3:
			t.Fatalf("stop %d closer than 1.5 ATR %d", stop, atr)
		}
		if ok, why := StopWithinBounds(e, stop, Long, btcEligibility); !ok {
			t.Fatalf("CryptoStop outside the bounds: %s", why)
		}
	}
}

func TestStopWithinBounds(t *testing.T) {
	el := Eligibility{LongStop: StopRange{Min: 1000, Max: 5000}, ShortStop: StopRange{Min: 200, Max: 0}}
	tests := []struct {
		name        string
		entry, stop Micros
		d           Direction
		el          Eligibility
		want        bool
	}{
		{"share long, no bounds", 100_000_000, 99_999_999, Long, Eligibility{}, true},
		{"share short, no bounds", 100_000_000, 100_000_001, Short, Eligibility{}, true},
		{"long exactly at the minimum", 100_000_000, 90_000_000, Long, el, true},
		{"long one micro inside the minimum", 100_000_000, 90_000_001, Long, el, false},
		{"long exactly at the maximum", 100_000_000, 50_000_000, Long, el, true},
		{"long one micro beyond the maximum", 100_000_000, 49_999_999, Long, el, false},
		{"short within its own minimum", 100_000_000, 102_000_000, Short, el, true},
		{"short inside its minimum", 100_000_000, 101_999_999, Short, el, false},
		{"short far away (no max)", 100_000_000, 900_000_000, Short, el, true},
		{"long stop on the wrong side", 100_000_000, 100_000_001, Long, Eligibility{}, false},
		{"short stop on the wrong side", 100_000_000, 99_000_000, Short, Eligibility{}, false},
		{"stop equals entry", 100_000_000, 100_000_000, Long, Eligibility{}, false},
		{"no stop", 100_000_000, 0, Long, Eligibility{}, false},
		{"no entry", 0, 1, Short, Eligibility{}, false},
		{"unknown direction", 100_000_000, 90_000_000, "", Eligibility{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, why := StopWithinBounds(tc.entry, tc.stop, tc.d, tc.el)
			if got != tc.want || (!got && why == "") {
				t.Fatalf("StopWithinBounds = %v %q, want %v", got, why, tc.want)
			}
		})
	}
	if (Eligibility{LongStop: StopRange{Min: 1}}).StopFor("sideways") != (StopRange{}) {
		t.Fatal("StopFor of an unknown direction")
	}
}

func TestCryptoCostCheck(t *testing.T) {
	btc := []CostItem{{Type: "transactionFee", Value: 990_000, Currency: "USD"}, {Type: "markup", Value: 0, Currency: "USD"}, {Type: "overnightFee", Value: 0, Currency: "USD"}}
	entry := Micros(43_271_000_000)
	tests := []struct {
		name   string
		tp     Micros
		costs  []CostItem
		ok     bool
		total  Cents
		reason bool
	}{
		{"$100 at 1 % fee each way costs $1.98, below a 5 % gain", entry + entry/20, btc, true, 198, false},
		{"a 1.5 % target does not cover $1.98", entry + entry*15/1000, btc, false, 198, true},
		{"no fee line: unknown cost", entry * 2, btc[1:], false, 0, true},
		{"take-profit below the entry", entry - 1, btc, false, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ok, _, total, why := CryptoCostCheck(10_000, entry, tc.tp, tc.costs, nil)
			if ok != tc.ok || total != tc.total || (why != "") != tc.reason {
				t.Fatalf("CryptoCostCheck = %v total %s %q", ok, total, why)
			}
		})
	}
}

// cryptoInput is an allowed crypto entry: BTC, long, a stop 12 % below the entry.
func cryptoInput() RiskInput {
	in := okInput()
	in.Asset, in.Instrument, in.RiskPerTrade = AssetCrypto, 100000, 100
	in.Limits.MaxCrypto = 2000
	in.Eligibility = btcEligibility
	in.Eligibility.CheckedAt = t0.Add(-time.Hour)
	in.Entry, in.StopLoss = 100_000_000, 88_000_000
	return in
}

func TestAssessEntryCrypto(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*RiskInput)
		allowed bool
		size    Cents
	}{
		// Budget $5,000: crypto cap 20 % = $1,000; risk 1 % = $50 at a 12 % stop = $416.66.
		{"cut to the per-trade risk", func(*RiskInput) {}, true, 41_666},
		{"cut to the crypto cap", func(in *RiskInput) { in.RiskPerTrade = 1000; in.Limits.MaxCrypto = 500 }, true, 25_000},
		{"open and reserved crypto use the cap", func(in *RiskInput) {
			in.RiskPerTrade = 1000
			in.State.Reserved, in.State.ReservedOrders, in.State.ReservedCrypto = 30_000, 1, 30_000
			in.Portfolio.Positions = []Position{{ID: 5, Instrument: 100001, Amount: 60_000, RealAsset: true, Long: true, Leverage: 1, Asset: AssetCrypto}}
		}, true, 10_000},
		{"cap used up", func(in *RiskInput) {
			in.Portfolio.Positions = []Position{{ID: 5, Instrument: 100001, Amount: 100_000, RealAsset: true, Long: true, Leverage: 1, Asset: AssetCrypto}}
		}, false, 0},
		{"shares do not use the crypto cap", func(in *RiskInput) {
			in.Portfolio.Positions = []Position{{ID: 5, Instrument: 7, Amount: 100_000, RealAsset: true, Long: true, Leverage: 1}}
		}, true, 41_666},
		{"no crypto short", func(in *RiskInput) {
			in.Direction, in.StopLoss = Short, 112_000_000
			in.Eligibility.ShortCFD, in.Eligibility.ShortStop = true, StopRange{Min: 1000}
		}, false, 0},
		{"crypto off", func(in *RiskInput) { in.Limits.MaxCrypto = 0 }, false, 0},
		{"no per-trade risk", func(in *RiskInput) { in.RiskPerTrade = 0 }, false, 0},
		{"stop bounds unknown", func(in *RiskInput) { in.Eligibility.LongStop = StopRange{} }, false, 0},
		{"stop inside eToro's minimum", func(in *RiskInput) { in.StopLoss = 95_000_000 }, false, 0},
		{"unknown asset class", func(in *RiskInput) { in.Asset = "bond" }, false, 0},
		{"below eToro's minimum after the cut", func(in *RiskInput) { in.RiskPerTrade = 1 }, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := cryptoInput()
			tc.edit(&in)
			d := AssessEntry(in)
			if d.Allowed != tc.allowed || d.Size != tc.size || (!d.Allowed && d.Reason == "") {
				t.Fatalf("decision = %+v, want allowed %v size %s", d, tc.allowed, tc.size)
			}
		})
	}
}

// TestAssessEntryCryptoProperties: random books never let a crypto entry exceed the crypto
// cap, go short, lose more than the per-trade risk at its stop, spend more than the cash left
// or the budget left, or sit outside eToro's stop bounds.
func TestAssessEntryCryptoProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(96, 5))
	allowed := 0
	for range 20_000 {
		in := cryptoInput()
		in.Portfolio.AvailableCash = Cents(r.Int64N(2_000_000))
		in.Portfolio.PendingOpen = Cents(r.Int64N(100_000))
		for j := range r.IntN(5) {
			in.Portfolio.Positions = append(in.Portfolio.Positions, Position{
				ID: int64(j + 10), Instrument: InstrumentID(j + 10), Amount: Cents(r.Int64N(300_000)),
				UnrealisedPnL: Cents(r.Int64N(40_000) - 20_000), Leverage: 1, RealAsset: true, Long: true,
			})
			if r.IntN(2) == 0 {
				in.Portfolio.Positions[j].Asset = AssetCrypto
			}
		}
		in.State.Reserved = Cents(r.Int64N(200_000))
		in.State.ReservedCrypto = min(in.State.Reserved, Cents(r.Int64N(100_000)))
		in.State.ReservedOrders = r.IntN(3)
		in.State.StartOfDayEquity = Cents(500_000 + r.Int64N(1_500_000))
		in.State.HighWaterMark = in.State.StartOfDayEquity + Cents(r.Int64N(300_000))
		in.Limits.TradingBudget = Cents(r.Int64N(3_000_000))
		in.Limits.MaxPosition = BasisPoints(r.Int64N(3_000))
		in.Limits.MaxOpenPositions = 1 + r.IntN(HardMaxOpenPositions)
		in.Limits.MaxCrypto = BasisPoints(r.Int64N(int64(HardMaxCrypto) + 1))
		in.RiskPerTrade = BasisPoints(r.Int64N(300))
		in.Requested = Cents(r.Int64N(1_000_000)) - 1000
		in.Eligibility.LongStop = StopRange{Min: BasisPoints(r.Int64N(1_500)), Max: BasisPoints(r.Int64N(10_001))}
		if r.IntN(8) == 0 {
			in.Direction = Short
			in.Eligibility.ShortCFD = true
			in.StopLoss = in.Entry + Micros(r.Int64N(int64(in.Entry)))
		} else {
			in.StopLoss = in.Entry - Micros(1+r.Int64N(int64(in.Entry)/3))
		}
		d := AssessEntry(in)
		if !d.Allowed {
			if d.Size != 0 {
				t.Fatalf("refused with a size: %+v", d)
			}
			continue
		}
		allowed++
		pf, st, l := in.Portfolio, in.State, in.Limits
		eq := pf.Equity()
		budget := min(l.TradingBudget, eq)
		invested, cryptoUsed := pf.PendingOpen+st.Reserved, st.ReservedCrypto
		for _, p := range pf.Positions {
			invested += p.Amount
			if p.Asset.Crypto() {
				cryptoUsed += p.Amount
			}
		}
		dist := int64(in.Entry - in.StopLoss)
		loss := mulDivCeil(int64(d.Size), dist, int64(in.Entry))
		switch {
		case in.Direction != Long:
			t.Fatalf("a crypto short was allowed: %+v", in)
		case l.MaxCrypto <= 0 || in.RiskPerTrade <= 0:
			t.Fatalf("crypto allowed with no cap or no per-trade risk")
		case d.Size <= 0 || d.Size > in.Requested:
			t.Fatalf("size %d vs requested %d", d.Size, in.Requested)
		case d.Size > pf.AvailableCash-st.Reserved:
			t.Fatalf("spends more than the cash left")
		case invested+d.Size > budget:
			t.Fatalf("breaches the budget")
		case cryptoUsed+d.Size > l.MaxCrypto.of(budget):
			t.Fatalf("breaches the crypto cap: %d + %d > %d", cryptoUsed, d.Size, l.MaxCrypto.of(budget))
		case Cents(loss) > in.RiskPerTrade.of(budget)+1:
			t.Fatalf("loss at the stop %d above the per-trade risk %d", loss, in.RiskPerTrade.of(budget))
		}
		if ok, why := StopWithinBounds(in.Entry, in.StopLoss, Long, in.Eligibility); !ok {
			t.Fatalf("allowed outside the stop bounds: %s", why)
		}
	}
	if allowed < 200 {
		t.Fatalf("only %d of 20000 random crypto inputs allowed", allowed)
	}
}

// TestAssessEntryShareUnchangedByCrypto is metamorphic: changing only crypto fields (the
// crypto cap, the per-trade risk, which positions are crypto, the crypto part of the
// reservation) never changes a share entry's decision.
func TestAssessEntryShareUnchangedByCrypto(t *testing.T) {
	r := rand.New(rand.NewPCG(96, 6))
	compared := 0
	for range 20_000 {
		in := okInput()
		if r.IntN(2) == 0 {
			in.Asset = AssetShare // the zero value and "share" are the same
		}
		in.Portfolio.AvailableCash = Cents(r.Int64N(2_000_000))
		for j := range r.IntN(4) {
			in.Portfolio.Positions = append(in.Portfolio.Positions, Position{
				ID: int64(j + 10), Instrument: InstrumentID(j + 10), Amount: Cents(r.Int64N(300_000)),
				Leverage: 1, RealAsset: true, Long: true,
			})
		}
		in.State.Reserved = Cents(r.Int64N(200_000))
		in.State.ReservedOrders = r.IntN(3)
		in.Limits.TradingBudget = Cents(r.Int64N(3_000_000))
		in.Limits.MaxShort = BasisPoints(r.Int64N(int64(HardMaxShort) + 1))
		in.Requested = Cents(r.Int64N(1_000_000))
		if r.IntN(2) == 0 {
			in.Direction = Short
			in.StopLoss = in.Entry + Micros(1+r.Int64N(int64(in.Entry)))
		} else {
			in.StopLoss = in.Entry - Micros(1+r.Int64N(int64(in.Entry)-1))
		}
		base := AssessEntry(in)
		v := in
		v.Portfolio.Positions = append([]Position(nil), in.Portfolio.Positions...)
		v.Limits.MaxCrypto = BasisPoints(r.Int64N(int64(HardMaxCrypto) + 1))
		v.RiskPerTrade = BasisPoints(r.Int64N(1_000))
		v.State.ReservedCrypto = min(v.State.Reserved, Cents(r.Int64N(200_000)))
		for i := range v.Portfolio.Positions {
			if r.IntN(2) == 0 {
				v.Portfolio.Positions[i].Asset = AssetCrypto
			}
		}
		if got := AssessEntry(v); got != base {
			t.Fatalf("crypto fields changed a share decision: %+v → %+v", base, got)
		}
		compared++
	}
	if compared == 0 {
		t.Fatal("nothing compared")
	}
}

func TestReservationsCrypto(t *testing.T) {
	orders := []Order{
		{Kind: OrderOpen, State: OrderPending, Direction: Long, Instrument: 100000, Amount: 1000, Asset: AssetCrypto},
		{Kind: OrderOpen, State: OrderSent, Direction: Long, Instrument: 1, Amount: 500},
		{Kind: OrderOpen, State: OrderFilled, Direction: Long, Instrument: 100001, Amount: 700, Asset: AssetCrypto, UpdatedAt: t0},
	}
	r := Reservations(orders)
	if r.Amount != 1500 || r.Crypto != 1000 {
		t.Fatalf("Reservations = %+v", r)
	}
	r = r.WithUnseenFills(orders, nil, Portfolio{AsOf: t0}, t0.Add(time.Second))
	if r.Crypto != 1700 || r.Amount != 2200 {
		t.Fatalf("WithUnseenFills = %+v", r)
	}
	if in := r.Apply(okInput()); in.State.ReservedCrypto != 1700 {
		t.Fatalf("Apply = %+v", in.State)
	}
}

func TestNewOrderCrypto(t *testing.T) {
	o := Order{RequestID: "r", AccountID: "a", Mode: ModeDemo, Kind: OrderOpen, Direction: Long, Instrument: 100000, Amount: 1000, Entry: 100, StopLoss: 88, Asset: AssetCrypto}
	if _, err := NewOrder(o, t0); err != nil {
		t.Fatalf("crypto long: %v", err)
	}
	o.Direction, o.StopLoss = Short, 112
	if _, err := NewOrder(o, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("crypto short: %v", err)
	}
	o.Direction, o.StopLoss, o.Asset = Long, 88, "bond"
	if _, err := NewOrder(o, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown asset: %v", err)
	}
}

// TestIntentForCarriesAsset: the intent carries the order's asset class to the adapter, which
// refuses a crypto short as a second guard (96.5).
func TestIntentForCarriesAsset(t *testing.T) {
	for _, a := range []AssetClass{"", AssetShare, AssetCrypto} {
		o, err := NewOrder(Order{RequestID: "r", AccountID: "a", Mode: ModeDemo, Kind: OrderOpen, Direction: Long, Instrument: 100000, Amount: 1000, Entry: 100, StopLoss: 88, Asset: a}, t0)
		if err != nil {
			t.Fatal(err)
		}
		if in, err := IntentFor(o, RealPermit{}); err != nil || in.Asset != a {
			t.Fatalf("asset %q: intent %+v %v", a, in, err)
		}
	}
}

func TestMaxCryptoLimits(t *testing.T) {
	l := DefaultRiskLimits
	if l.MaxCrypto != 0 || DefaultRealRiskLimits.MaxCrypto != 0 {
		t.Fatal("crypto must be off by default")
	}
	for _, tc := range []struct {
		bp       BasisPoints
		demo, rl bool
	}{{0, true, true}, {2000, true, true}, {2001, true, false}, {HardMaxCrypto, true, false}, {HardMaxCrypto + 1, false, false}, {-1, false, false}} {
		l := DefaultRiskLimits
		l.MaxCrypto = tc.bp
		if (l.Validate() == nil) != tc.demo {
			t.Errorf("demo %d: %v", tc.bp, l.Validate())
		}
		rl := DefaultRealRiskLimits
		rl.MaxCrypto = tc.bp
		if (rl.ValidateFor(ModeReal) == nil) != tc.rl {
			t.Errorf("real %d: %v", tc.bp, rl.ValidateFor(ModeReal))
		}
	}
	t212 := RiskLimits{MaxCrypto: 100}
	if err := t212.ValidateForPlatform(PlatformTrading212); !errors.Is(err, ErrInvalid) {
		t.Fatalf("crypto on Trading 212: %v", err)
	}
	up := DefaultRiskLimits
	up.MaxCrypto = 1
	if !RaisesAny(DefaultRiskLimits, up) || RaisesAny(up, DefaultRiskLimits) {
		t.Fatal("a larger crypto cap must count as a raise")
	}
}

func TestCryptoPresets(t *testing.T) {
	want := map[RiskPreset]BasisPoints{PresetLow: 0, PresetLowMedium: 0, PresetMedium: 1000, PresetMediumHigh: 1500, PresetHigh: 2000}
	prev := BasisPoints(-1)
	for _, p := range RiskPresets {
		v, _ := PresetFor(p, ModeDemo)
		if v.MaxCrypto != want[p] || v.MaxCrypto < prev {
			t.Fatalf("%s crypto %d", p, v.MaxCrypto)
		}
		prev = v.MaxCrypto
		rv, _ := PresetFor(p, ModeReal)
		if rv.MaxCrypto > RealCeilings.MaxCrypto {
			t.Fatalf("%s on real above the real crypto ceiling", p)
		}
		l := mustApply(t, DefaultRiskLimits, p, ModeDemo)
		if l.MaxCrypto != v.MaxCrypto || MatchPreset(l, ModeDemo) != p {
			t.Fatalf("%s applied: %+v → %s", p, l, MatchPreset(l, ModeDemo))
		}
		// Less crypto still reads as the preset; more never does.
		l.MaxCrypto = 0
		if MatchPreset(l, ModeDemo) != p {
			t.Fatalf("%s with crypto off is not %s", p, p)
		}
		l.MaxCrypto = v.MaxCrypto + 1
		if MatchPreset(l, ModeDemo) == p {
			t.Fatalf("%s with more crypto still matches", p)
		}
	}
	if s := presetTable[PresetMedium].Summary(); s == presetTable[PresetLow].Summary() || !strings.Contains(s, "crypto up to 10 % of the budget") {
		t.Fatalf("medium summary %q", s)
	}
}

func TestAgentKind(t *testing.T) {
	tests := []struct {
		k     AgentKind
		valid bool
		asset AssetClass
	}{
		{AgentShares, true, AssetShare},
		{AgentCrypto, true, AssetCrypto},
		{"", false, AssetShare},
		{"bonds", false, AssetShare},
	}
	for _, tt := range tests {
		if tt.k.Valid() != tt.valid || tt.k.Asset() != tt.asset {
			t.Fatalf("%q: valid %t asset %q", tt.k, tt.k.Valid(), tt.k.Asset())
		}
	}
}
