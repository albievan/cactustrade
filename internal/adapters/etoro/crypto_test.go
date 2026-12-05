package etoro

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// probeCrypto is the read-only demo probe of 2026-12-05 (docs/etoro-api.md § Crypto).
const probeCrypto = "recorded/probe-2026-12-05/"

// TestCryptoEligibilityRecorded: BTC and ETH as eToro answered (CU2, CU4, CU6): the coin
// itself (real, long, x1) is offered with a stop at least 10 % and at most 100 % below the
// entry; the long cfd x2/x5 config (its maximum is 50 %) is never read; there is no short.
func TestCryptoEligibilityRecorded(t *testing.T) {
	for _, tt := range []struct {
		file string
		id   domain.InstrumentID
		sym  string
	}{{"btc_eligibility.json", 100000, "BTC"}, {"eth_eligibility.json", 100001, "ETH"}} {
		t.Run(tt.sym, func(t *testing.T) {
			e := newEnv(t)
			body := readFixture(t, probeCrypto+tt.file)
			e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, body, nil }
			els, err := e.c.Eligibility(e.ctx(), []domain.InstrumentID{tt.id})
			if err != nil || len(els) != 1 {
				t.Fatalf("Eligibility = %+v %v", els, err)
			}
			el := els[0]
			if el.Instrument != tt.id || el.Symbol != tt.sym || !el.RealLong || el.Reason != "" || el.MinPositionAmount != 10_00 {
				t.Fatalf("long side = %+v", el)
			}
			if el.LongStop != (domain.StopRange{Min: 1000, Max: 10_000}) {
				t.Fatalf("LongStop = %+v, want 1000-10000 bp from the real x1 config (not the cfd x2/x5 one)", el.LongStop)
			}
			if el.ShortCFD || el.ShortReason == "" || el.ShortStop != (domain.StopRange{}) || el.MinShortAmount != 0 {
				t.Fatalf("crypto offered a short: %+v", el)
			}
			if ok, why := el.Allows(domain.Short); ok || why == "" {
				t.Fatal("a crypto short is allowed")
			}
			// A stop 10 % below is inside the bounds, 9.99 % is not.
			if ok, _ := domain.StopWithinBounds(100_000_000, 90_000_000, domain.Long, el); !ok {
				t.Fatal("a stop 10 % below refused")
			}
			if ok, _ := domain.StopWithinBounds(100_000_000, 90_010_000, domain.Long, el); ok {
				t.Fatal("a stop 9.99 % below accepted")
			}
		})
	}
}

// TestCryptoInstrumentsRecorded: the recorded BTC and ETH instruments are crypto coins on the
// CRYPTO market; the coin/fiat pairs of the recorded searches get no market; shares found by
// the same search keep their exchange's market.
func TestCryptoInstrumentsRecorded(t *testing.T) {
	for _, tt := range []struct {
		file string
		id   domain.InstrumentID
	}{{"btc_instrument.json", 100000}, {"eth_instrument.json", 100001}} {
		e := newEnv(t)
		body := readFixture(t, probeCrypto+tt.file)
		e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, body, nil }
		ins, err := e.c.Instruments(e.ctx(), []domain.InstrumentID{tt.id})
		if err != nil || len(ins) != 1 {
			t.Fatalf("%s: %+v %v", tt.file, ins, err)
		}
		in := ins[0]
		if ok, why := in.IsCoin(); !ok || in.Market != domain.MarketCrypto || !in.Asset().Crypto() || domain.IsShare(in.Type) {
			t.Fatalf("%s = %+v (coin %v %s)", tt.file, in, ok, why)
		}
	}
	for _, f := range []string{"btc_search.json", "eth_search.json"} {
		e := newEnv(t)
		body := readFixture(t, probeCrypto+f)
		e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, body, nil }
		ins, err := e.c.Search(e.ctx(), strings.ToUpper(f[:3]))
		if err != nil || len(ins) == 0 {
			t.Fatalf("%s: %v", f, err)
		}
		coins := 0
		for _, in := range ins {
			coin, _ := in.IsCoin()
			switch {
			case coin:
				coins++
				if in.Market != domain.MarketCrypto {
					t.Errorf("%s: coin %s on market %q", f, in.Symbol, in.Market)
				}
			case in.Asset().Crypto():
				if in.Market != "" {
					t.Errorf("%s: crypto pair %s (%s) on market %q", f, in.Symbol, in.Name, in.Market)
				}
			case !domain.IsShare(in.Type):
				if in.Market != "" {
					t.Errorf("%s: %s %s on market %q", f, in.Type, in.Symbol, in.Market)
				}
			}
		}
		if coins == 0 {
			t.Fatalf("%s: no coin found", f)
		}
	}
}

// TestEligibilityStopBoundsShares: the recorded shares (2026-11-24) have no minimum stop
// distance; the long's maximum is 100 % (real x1), the short's 50 % (cfd x1); the long cfd
// config is never read.
func TestEligibilityStopBoundsShares(t *testing.T) {
	for _, tt := range []struct {
		file string
		id   domain.InstrumentID
	}{{"aapl_eligibility.json", 1001}, {"barc_l_eligibility.json", 2013}, {"cba_asx_eligibility.json", 7003}} {
		t.Run(tt.file, func(t *testing.T) {
			e := newEnv(t)
			body := readFixture(t, "recorded/probe-2026-11-24/"+tt.file)
			e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, body, nil }
			els, err := e.c.Eligibility(e.ctx(), []domain.InstrumentID{tt.id})
			if err != nil || len(els) != 1 {
				t.Fatalf("Eligibility = %+v %v", els, err)
			}
			el := els[0]
			if !el.RealLong || !el.ShortCFD {
				t.Fatalf("eligibility = %+v", el)
			}
			if el.LongStop != (domain.StopRange{Min: 0, Max: 10_000}) || el.ShortStop != (domain.StopRange{Min: 0, Max: 5_000}) {
				t.Fatalf("stop bounds long %+v short %+v", el.LongStop, el.ShortStop)
			}
			// A share stop of any distance up to the maximum keeps passing.
			if ok, why := domain.StopWithinBounds(100_000_000, 99_990_000, domain.Long, el); !ok {
				t.Fatalf("a close share stop refused: %s", why)
			}
		})
	}
	// The synthetic fixture states no bounds: no bound (the zero value).
	e := newEnv(t)
	els, err := e.c.Eligibility(e.ctx(), []domain.InstrumentID{1001})
	if err != nil || len(els) == 0 || els[0].LongStop != (domain.StopRange{}) || els[0].ShortStop != (domain.StopRange{}) {
		t.Fatalf("no bounds stated: %+v %v", els, err)
	}
}

// TestPercentToBP: a minimum rounds up, a maximum down, whole values are exact despite float
// rounding, and nonsense is clamped (0 = no bound, at most 100 %).
func TestPercentToBP(t *testing.T) {
	for _, tt := range []struct {
		pct      float64
		min, max domain.BasisPoints
	}{
		{0, 0, 0},
		{10, 1000, 1000},
		{100, 10_000, 10_000},
		{50, 5000, 5000},
		{0.07, 7, 7},
		{10.001, 1001, 1000},
		{12.345, 1235, 1234},
		{0.0001, 1, 0},
		{-5, 0, 0},
		{150, 10_000, 10_000},
		{math.NaN(), 0, 0},
		{math.Inf(1), 10_000, 10_000},
	} {
		if got := percentToBP(tt.pct, true); got != tt.min {
			t.Errorf("min %v %% = %d bp, want %d", tt.pct, got, tt.min)
		}
		if got := percentToBP(tt.pct, false); got != tt.max {
			t.Errorf("max %v %% = %d bp, want %d", tt.pct, got, tt.max)
		}
	}
}

// TestOpenBodyRefusesCryptoShort: a crypto intent is a long only (D87), refused before any
// request even if the risk engine let a short through; an unknown asset class is refused; a
// crypto long is the same "buy" + "real" + x1 body as a share long.
func TestOpenBodyRefusesCryptoShort(t *testing.T) {
	cryptoShort := shortIntent()
	cryptoShort.Asset = domain.AssetCrypto
	unknown := longIntent()
	unknown.Asset = "bond"
	for name, in := range map[string]domain.OrderIntent{"crypto short": cryptoShort, "unknown asset": unknown} {
		if _, err := openBody(in); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%s: openBody err = %v", name, err)
		}
		e := newEnv(t)
		if _, err := e.c.Open(e.ctx(), in); !errors.Is(err, domain.ErrInvalid) || len(e.fake.reqs) != 0 {
			t.Fatalf("%s: Open err = %v after %d requests", name, err, len(e.fake.reqs))
		}
	}
	coin := longIntent()
	coin.Asset = domain.AssetCrypto
	got, err := openBody(coin)
	want, _ := openBody(longIntent())
	if err != nil || got != want || got.Transaction != "buy" || got.SettlementType != "real" || got.Leverage != 1 {
		t.Fatalf("crypto long body = %+v %v", got, err)
	}
	for _, a := range []domain.AssetClass{"", domain.AssetShare} {
		in := shortIntent()
		in.Asset = a
		if b, err := openBody(in); err != nil || b.Transaction != "sellShort" || b.SettlementType != "cfd" {
			t.Fatalf("share short (%q) = %+v %v", a, b, err)
		}
	}
}
