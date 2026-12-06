package domain

import (
	"fmt"
	"math"
	"math/bits"
	"strings"
)

// Crypto (PLAN R96; owner's decisions D87–D94). A crypto trade is the coin itself on eToro:
// buy + real + leverage 1, long only, inside a daily crypto session, with a stop on every
// entry sized from volatility and within eToro's bounds, and a cap per account on how much of
// the trading budget crypto may use. IsShare is unchanged: a coin is never a share.

// AssetClass is what an instrument, order or position is: a share or a crypto coin. The zero
// value reads as a share, so everything stored before crypto keeps its meaning.
type AssetClass string

// Asset classes.
const (
	AssetShare  AssetClass = "share"
	AssetCrypto AssetClass = "crypto"
)

// Crypto reports whether a is the crypto asset class.
func (a AssetClass) Crypto() bool { return a == AssetCrypto }

// Known reports whether a is a share (including the zero value) or crypto.
func (a AssetClass) Known() bool { return a == "" || a == AssetShare || a == AssetCrypto }

// Norm returns a with the zero value read as AssetShare.
func (a AssetClass) Norm() AssetClass {
	if a == "" {
		return AssetShare
	}
	return a
}

// CryptoExchangeID is eToro's exchange id of every crypto instrument (CU1, 2026-12-05).
const CryptoExchangeID int64 = 8

// AssetClassOf classifies an eToro instrument: crypto only when its type is "Crypto" (any
// case) AND it is on exchange 8 (CU1); anything else is AssetShare, which only means "not
// crypto" (IsShare still decides whether it may be traded as a share: an ETF, an index or a
// "Crypto" type on another exchange never is). Crypto here includes coin/fiat and coin/coin
// pairs such as BTCEUR or BTCXLM; IsCryptoCoin tells a coin from a pair.
func AssetClassOf(instrumentType string, exchangeID int64) AssetClass {
	if strings.EqualFold(strings.TrimSpace(instrumentType), "crypto") && exchangeID == CryptoExchangeID {
		return AssetCrypto
	}
	return AssetShare
}

// cryptoFiatQuotes are fiat codes a coin/fiat pair's symbol ends in (BTCEUR, BTCGBP, …).
var cryptoFiatQuotes = []string{"USD", "EUR", "GBP", "JPY", "AUD", "CAD", "CHF", "NZD", "SGD", "HKD", "ZAR"}

// cryptoCoinQuotes are coin codes a coin/coin pair's symbol may end in (BTCXLM, …), and
// stablecoins (USDT, USDC) used as a quote.
var cryptoCoinQuotes = []string{"BTC", "ETH", "XLM", "LTC", "XRP", "BNB", "ADA", "EOS", "TRX", "USDT", "USDC"}

// maxCoinSymbol is the longest symbol accepted as a coin.
const maxCoinSymbol = 10

// IsCryptoCoin reports whether an eToro instrument is a coin cactusTrade may trade (the coin
// itself, not a pair), and why not. It is conservative: when unsure it refuses. A coin must
//
//   - be crypto by AssetClassOf (type "Crypto" on exchange 8);
//   - have a display name without "/": eToro has no field that marks a pair (CU9,
//     2026-12-05), but every pair's name has one ("Bitcoin/Euro", "Bitcoin / Stellar "), a
//     coin's does not ("Bitcoin", "Solana"); an empty name is refused;
//   - have a symbol of 1–10 letters and digits only;
//   - and, as a second check, a symbol that does not end in a fiat code (USD, EUR, GBP, JPY,
//     AUD, CAD, CHF, …) or a quote coin's code (BTC, ETH, XLM, …, USDT, USDC) after a base of
//     its own: BTCEUR and BTCXLM are refused, BTC and ETH are not. This also refuses a few
//     coins whose own symbol ends in such a code (e.g. stablecoins like PYUSD, wrapped coins
//     like WBTC); that is accepted.
func IsCryptoCoin(instrumentType string, exchangeID int64, symbol, displayName string) (bool, string) {
	if AssetClassOf(instrumentType, exchangeID) != AssetCrypto {
		return false, "not a crypto instrument (type Crypto on eToro's crypto exchange)"
	}
	name := strings.TrimSpace(displayName)
	switch {
	case name == "":
		return false, "no display name: cannot tell a coin from a pair"
	case strings.Contains(name, "/"):
		return false, fmt.Sprintf("%q is a pair, not a coin", name)
	}
	s := strings.ToUpper(strings.TrimSpace(symbol))
	if s == "" || len(s) > maxCoinSymbol {
		return false, fmt.Sprintf("symbol %q is not a coin's symbol", symbol)
	}
	for _, r := range s {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false, fmt.Sprintf("symbol %q is not a coin's symbol", symbol)
		}
	}
	for _, list := range [][]string{cryptoFiatQuotes, cryptoCoinQuotes} {
		for _, q := range list {
			if len(s) > len(q) && strings.HasSuffix(s, q) {
				return false, fmt.Sprintf("symbol %q ends in %s: a pair, not a coin", symbol, q)
			}
		}
	}
	return true, ""
}

// Asset is the instrument's asset class (AssetClassOf its type and exchange).
func (i Instrument) Asset() AssetClass { return AssetClassOf(i.Type, i.ExchangeID) }

// IsCoin reports whether the instrument is a crypto coin cactusTrade may trade (IsCryptoCoin
// with its name as the display name), and why not.
func (i Instrument) IsCoin() (bool, string) {
	return IsCryptoCoin(i.Type, i.ExchangeID, i.Symbol, i.Name)
}

// MarketCrypto is the crypto "market": coins trade around the clock, cactusTrade trades them
// in a daily session (D88, 01:00–22:00 UTC every day; the calendar holds the hours).
const MarketCrypto Market = "CRYPTO"

// CryptoMarkets lists the crypto markets (Markets stays shares only).
var CryptoMarkets = []Market{MarketCrypto}

// MarketFor is the market of an eToro instrument: MarketCrypto for a coin (IsCryptoCoin); a
// crypto pair has no market (ok=false, never traded); anything else MarketForSymbol.
func MarketFor(instrumentType string, exchangeID int64, symbol, displayName string) (Market, bool) {
	if AssetClassOf(instrumentType, exchangeID) == AssetCrypto {
		if ok, _ := IsCryptoCoin(instrumentType, exchangeID, symbol, displayName); ok {
			return MarketCrypto, true
		}
		return "", false
	}
	return MarketForSymbol(symbol)
}

// StopRange is eToro's bounds on a stop-loss's distance from the entry rate, in basis points
// of the entry (eToro's minStopLossPercentage / maxStopLossPercentage × 100). Zero means no
// bound: the zero value bounds nothing (shares: min 0; CU6).
type StopRange struct {
	Min BasisPoints
	Max BasisPoints
}

// CryptoStopCeiling is the farthest a crypto stop may be from the entry (25 %), whatever
// eToro allows: a stop farther than this is refused, never widened to it.
const CryptoStopCeiling BasisPoints = 2_500

// cryptoStopMargin is how far beyond eToro's minimum a crypto stop is placed (0.5 %), so a
// small move of the rate between sizing and the fill does not take it inside the minimum.
const cryptoStopMargin BasisPoints = 50

// cryptoATRMultiple is the stop distance in ATRs, as a fraction (3/2 = 1.5 × ATR).
const (
	cryptoATRNum = 3
	cryptoATRDen = 2
)

// nonNeg is v as a uint64, with a negative v read as 0.
func nonNeg(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

// cmpMul compares a×b with c×d exactly in 128 bits (a negative factor reads as 0): −1, 0 or +1.
func cmpMul(a, b, c, d int64) int {
	h1, l1 := bits.Mul64(nonNeg(a), nonNeg(b))
	h2, l2 := bits.Mul64(nonNeg(c), nonNeg(d))
	switch {
	case h1 < h2 || (h1 == h2 && l1 < l2):
		return -1
	case h1 == h2 && l1 == l2:
		return 0
	}
	return 1
}

// StopWithinBounds reports whether stop is on the losing side of entry for direction d and
// its distance from entry is within the eligibility's bounds for d (Eligibility.StopFor), and
// why not. A zero Min or Max is no bound. The comparison is exact (no rounding).
func StopWithinBounds(entry, stop Micros, d Direction, el Eligibility) (bool, string) {
	if entry <= 0 || stop <= 0 {
		return false, "an entry needs a price and a stop"
	}
	var dist int64
	switch d {
	case Long:
		dist = int64(entry - stop)
	case Short:
		dist = int64(stop - entry)
	default:
		return false, "unknown direction"
	}
	if dist <= 0 {
		return false, "the stop is not on the losing side of the entry"
	}
	r := el.StopFor(d)
	if r.Min > 0 && cmpMul(dist, 10_000, int64(entry), int64(r.Min)) < 0 {
		return false, fmt.Sprintf("the stop is closer to the entry than eToro's minimum of %s", PercentText(r.Min))
	}
	if r.Max > 0 && cmpMul(dist, 10_000, int64(entry), int64(r.Max)) > 0 {
		return false, fmt.Sprintf("the stop is farther from the entry than eToro's maximum of %s", PercentText(r.Max))
	}
	return true, ""
}

// ATR is Wilder's average true range over n bars (oldest first), in micros, rounded up (a
// volatility is never understated): the first value is the mean of the first n true ranges,
// then ATR = (ATR × (n − 1) + TR) / n for each later bar. The true range of a bar is the
// largest of high − low, |high − previous close| and |low − previous close|, so it needs
// n + 1 bars. ok is false with fewer bars, n < 1, or a bar with a price ≤ 0 or high < low.
func ATR(bars []Candle, n int) (Micros, bool) {
	if n < 1 || len(bars) < n+1 {
		return 0, false
	}
	for _, b := range bars {
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 || b.High < b.Low {
			return 0, false
		}
	}
	tr := func(i int) int64 {
		b, prev := bars[i], bars[i-1].Close
		return max(int64(b.High-b.Low), absMicros(b.High-prev), absMicros(b.Low-prev))
	}
	var sum int64
	for i := 1; i <= n; i++ {
		v := tr(i)
		if sum > math.MaxInt64-v {
			return 0, false
		}
		sum += v
	}
	atr := ceilDiv(sum, int64(n))
	for i := n + 1; i < len(bars); i++ {
		hi, lo := bits.Mul64(uint64(atr), uint64(n-1))
		lo, c := bits.Add64(lo, nonNeg(tr(i)), 0)
		hi += c
		if hi >= uint64(n) {
			return 0, false
		}
		q, rem := bits.Div64(hi, lo, uint64(n))
		if rem != 0 {
			q++
		}
		if q > math.MaxInt64 {
			return 0, false
		}
		atr = int64(q)
	}
	return Micros(atr), true
}

func absMicros(m Micros) int64 {
	if m < 0 {
		return int64(-m)
	}
	return int64(m)
}

// ceilDiv is a / b rounded up for a ≥ 0 and b > 0.
func ceilDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 {
		q++
	}
	return q
}

// CryptoStop is the stop of a crypto long entered at entry (D90): the distance below entry is
// the larger of 1.5 × atr and entry × (eToro's minimum + 0.5 %), rounded up (never closer).
// It is refused when atr or entry is not positive, when the distance is beyond eToro's
// maximum for a long (when stated) or beyond CryptoStopCeiling (25 %), or when the stop would
// not be above 0. A stop it returns always passes StopWithinBounds for a long.
func CryptoStop(entry, atr Micros, el Eligibility) (Micros, error) {
	switch {
	case entry <= 0:
		return 0, Invalid("entry", "a crypto stop needs an entry price")
	case atr <= 0:
		return 0, Invalid("atr", "a crypto stop needs the coin's volatility (ATR)")
	}
	r := el.StopFor(Long)
	byATR := mulDivCeil(int64(atr), cryptoATRNum, cryptoATRDen)
	byMin := mulDivCeil(int64(entry), int64(r.Min+cryptoStopMargin), 10_000)
	dist := max(byATR, byMin)
	limit := CryptoStopCeiling
	if r.Max > 0 && r.Max < limit {
		limit = r.Max
	}
	if dist >= int64(entry) || cmpMul(dist, 10_000, int64(entry), int64(limit)) > 0 {
		return 0, Invalid("stopLoss", fmt.Sprintf("the coin moves too much: a stop %s below %s is beyond %s", Micros(dist), entry, PercentText(limit)))
	}
	return entry - Micros(dist), nil
}

// mulDivCeil returns a × b / c rounded up for a, b ≥ 0 and c > 0, saturating at MaxInt64.
func mulDivCeil(a, b, c int64) int64 {
	if a <= 0 || b <= 0 || c <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(c) {
		return math.MaxInt64
	}
	q, rem := bits.Div64(hi, lo, uint64(c))
	if rem != 0 {
		q++
	}
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

// CostTransactionFee is eToro's cost line for the transaction fee (CU7: about 1 % of a
// crypto trade).
const CostTransactionFee = "transactionFee"

// CryptoCostCheck is the cost gate (CostCheck) of a crypto long: eToro's what-if costs are
// for the open only, and a crypto trade pays the transaction fee again when it is closed
// (CU7), so every transactionFee line is counted twice. Without a transactionFee line the
// fee is unknown and the entry is refused (fail closed). Crypto is long only.
func CryptoCostCheck(size Cents, entry, takeProfit Micros, costs []CostItem, fx FXRates) (ok bool, gain, total Cents, why string) {
	both := make([]CostItem, 0, len(costs)+1)
	fee := false
	for _, c := range costs {
		both = append(both, c)
		if c.Type == CostTransactionFee {
			both, fee = append(both, c), true
		}
	}
	if !fee {
		return false, 0, 0, "eToro returned no transaction fee for the coin: its cost is unknown"
	}
	return CostCheck(size, Long, entry, takeProfit, both, fx)
}

// CryptoTarget moves a long's take-profit out with its stop (owner, 2026-12-06: "Why aren't we
// trading in crypto"): the crypto stop (CryptoStop) is wider than the strategy's, and a target
// set for the strategy's stop would ask a coin to risk 10 % or more for a 2 % gain, which the
// cost check and the reviewer refuse. The strategy's reward-to-risk is kept: the new target is
// entry + (tp − entry) × (entry − newStop) ÷ (entry − oldStop), rounded down (never flattering
// the cost check). The target is returned unchanged unless it is above the entry, both stops
// are below it and the new stop is the wider; the result saturates at the int64 range.
func CryptoTarget(entry, oldStop, newStop, tp Micros) Micros {
	if tp <= entry || oldStop <= 0 || oldStop >= entry || newStop <= 0 || newStop >= oldStop {
		return tp
	}
	gain := mulDivTrunc(int64(tp-entry), int64(entry-newStop), int64(entry-oldStop))
	if gain > math.MaxInt64-int64(entry) {
		return Micros(math.MaxInt64)
	}
	return entry + Micros(gain)
}
