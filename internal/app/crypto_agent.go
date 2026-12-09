package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/strategy"
)

// The crypto pass (R96 96.11; owner's decisions D87–D94). It runs in the account's agent tick,
// after the share pass and under the same entry lock, while the crypto agent is running. For
// each coin on the crypto watchlist it takes the share pass's steps with these differences:
// the coin must be a coin (never a pair) eligible as the coin itself (real, long, x1); the
// strategy has shorts off and a short signal is skipped; the stop is the crypto stop from the
// coin's daily ATR within eToro's bounds (D90); the cost gate counts the transaction fee twice;
// the reviewer is told it is crypto; the risk engine applies the crypto cap and the per-trade
// risk; and the order carries the crypto asset class. The track records (R85) are not used for
// crypto yet (learning off for the pass). Every failure means "no crypto entry"; exits are the
// supervisor's and are not affected.

const (
	// cryptoATRPeriod is the ATR's period in daily bars (D90).
	cryptoATRPeriod = 14
	// cryptoDailyBars is how many daily bars are read for it (ATR(14) needs 15 closed ones).
	cryptoDailyBars = 30
	// cryptoDay is the daily bar the ATR is measured on.
	cryptoDay = 24 * time.Hour
)

// atrMemo is a coin's daily ATR as computed on one risk day.
type atrMemo struct {
	day domain.RiskDate
	atr domain.Micros
}

// cachedATR returns the coin's ATR computed on risk day day, if any.
func (r *runtimeState) cachedATR(id domain.InstrumentID, day domain.RiskDate) (domain.Micros, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.cryptoATR[id]
	if !ok || m.day != day {
		return 0, false
	}
	return m.atr, true
}

// storeATR remembers the coin's ATR for risk day day.
func (r *runtimeState) storeATR(id domain.InstrumentID, day domain.RiskDate, atr domain.Micros) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cryptoATR == nil {
		r.cryptoATR = map[domain.InstrumentID]atrMemo{}
	}
	r.cryptoATR[id] = atrMemo{day: day, atr: atr}
}

// cryptoTickGate says why the account's crypto agent may not enter now ("" = it may): an
// eToro account (never Trading 212), everything agentGateKind checks for the crypto agent (the
// account's kill switch included; on a real-money account, since D98, realEntryBlocked silent
// and the crypto agent itself started by a person in this process), no crypto kill and the
// lever on. Each real entry still takes a fresh permit for the crypto agent (decide,
// placeEntry). Any read error refuses (CLAUDE.md §2.6).
func (s *Service) cryptoTickGate(ctx context.Context, a domain.Account) string {
	if a.OnPlatform() == domain.PlatformTrading212 {
		return msgCryptoT212
	}
	if why := s.agentGateKind(ctx, a, domain.AgentCrypto); why != "" {
		return why
	}
	switch killed, err := s.cryptoKilled(ctx, a.ID); {
	case err != nil:
		return "the crypto kill cannot be read"
	case killed:
		return "the crypto agent is killed"
	}
	switch on, err := s.readCryptoLever(ctx, a.ID); {
	case err != nil:
		return "the crypto lever cannot be read"
	case !on:
		return "the crypto lever is off"
	}
	return ""
}

// cryptoPass is the crypto agent's round (R96 96.11), called by agentTickLocked under the
// account's entry lock. It returns why the kill switch must be tripped ("" = it need not).
func (s *Service) cryptoPass(ctx context.Context, a domain.Account, tr *AgentTrace) string {
	if ctx.Err() != nil {
		tr.CryptoSkipped = "cancelled"
		return ""
	}
	if tr.CryptoSkipped = s.cryptoTickGate(ctx, a); tr.CryptoSkipped != "" {
		return ""
	}
	l := s.riskLimits(ctx, a.ID)
	switch {
	case l.TradingBudget <= 0:
		tr.CryptoSkipped = "no trading budget is set"
		return ""
	case l.MaxCrypto <= 0:
		tr.CryptoSkipped = "the crypto cap is 0"
		return ""
	}
	coins, err := s.d.Store.CryptoWatchlist().List(ctx, a.ID)
	if err != nil {
		tr.CryptoSkipped = "reading the crypto watchlist failed"
		tr.Errors = append(tr.Errors, err.Error())
		return ""
	}
	if s.policyOf(ctx, a).OwnerSharesOnly {
		// Low autonomy (R28): only what a person put on the list is traded.
		coins = slices.DeleteFunc(coins, func(w domain.WatchItem) bool { return domain.IsAutoAdded(w.AddedBy) })
	}
	if len(coins) == 0 {
		tr.CryptoSkipped = "the crypto watchlist is empty"
		return ""
	}
	pf, err := s.d.Broker.Portfolio(ports.WithAccount(ctx, a))
	if err != nil {
		tr.CryptoSkipped = "reading the portfolio failed"
		tr.Errors = append(tr.Errors, err.Error())
		return ""
	}
	sizing := min(l.TradingBudget, pf.Equity())
	if sizing <= 0 {
		tr.CryptoSkipped = "no equity"
		return ""
	}
	cfg := s.cryptoStrategyConfig(ctx, a)
	ep := entryPass{kind: domain.AgentCrypto, riskPerTrade: s.riskPerTrade(ctx, a)}
	items := make([]universeItem, 0, len(coins))
	for _, w := range coins {
		items = append(items, universeItem{in: w.Instrument})
	}
	elig := s.refreshEligibility(ctx, domain.AccountView{Account: a, Access: domain.AccessOwner}, items)
	for _, w := range coins {
		if ctx.Err() != nil {
			tr.Errors = append(tr.Errors, "cancelled: "+ctx.Err().Error())
			return ""
		}
		// A pause, stop or kill of the crypto agent between two coins ends its round.
		if st := s.agentStateOf(ctx, a.ID, domain.AgentCrypto); st != domain.AgentRunning {
			tr.Errors = append(tr.Errors, "the crypto agent became "+string(st))
			return ""
		}
		it := InstrumentTrace{Kind: domain.AgentCrypto, Instrument: w.Instrument.ID, Symbol: w.Instrument.Symbol, Market: w.Instrument.Market}
		killWhy := s.considerCrypto(ctx, a, l, cfg, ep, w.Instrument, elig[w.Instrument.ID], pf, sizing, &it)
		tr.Instruments = append(tr.Instruments, it)
		if it.DecisionErr != "" {
			tr.Errors = append(tr.Errors, it.DecisionErr)
		}
		if it.Entered {
			tr.Entries++
		}
		if killWhy != "" {
			return killWhy
		}
	}
	return ""
}

// considerCrypto takes one coin through the entry steps and places the entry if every step
// passes. Once the strategy has proposed a long, exactly one decision is logged for it (PLAN
// 5.5). It returns why the kill switch must be tripped ("" = it need not).
func (s *Service) considerCrypto(ctx context.Context, a domain.Account, l domain.RiskLimits, cfg strategy.Config, ep entryPass, in domain.Instrument, el domain.Eligibility, pf domain.Portfolio, sizing domain.Cents, it *InstrumentTrace) string {
	bctx := ports.WithAccount(ctx, a)
	now := s.d.Clock.Now()
	// (0) A coin (never a pair, D87) on the CRYPTO market, eligible as the coin itself.
	if ok, why := in.IsCoin(); !ok {
		it.fail(StepSession, "not a coin cactusTrade trades: %s", why)
		return ""
	}
	switch {
	case in.Market != domain.MarketCrypto:
		it.fail(StepSession, "%s is not on the crypto market (%q)", in.Symbol, in.Market)
		return ""
	case el.Instrument != in.ID || !el.RealLong:
		it.fail(StepSession, "%s is not confirmed tradable as the coin itself (real, long, leverage 1): %s", in.Symbol, cmpOr(el.Reason, "no eligibility check"))
		return ""
	}
	// (1) The crypto session (D88, 01:00–22:00 UTC), not too close to its end.
	if _, ok := s.entrySession(in, now, l, it); !ok {
		return ""
	}
	for _, p := range pf.Positions {
		if p.Instrument == in.ID {
			it.fail(StepSession, "a position in %s is already open", in.Symbol)
			return ""
		}
	}
	// (2) Closed bars at the share pass's interval.
	bars, err := s.d.Market.Candles(bctx, in.ID, AgentBarInterval, agentBars)
	if err != nil {
		it.fail(StepCandles, "no price history: %v", err)
		return ""
	}
	bars = domain.ClosedBars(bars, AgentBarInterval, now)
	if !domain.BarsFresh(bars, AgentBarInterval, now) {
		it.fail(StepCandles, "the newest closed bar is missing or stale (%d bars)", len(bars))
		return ""
	}
	it.pass(StepCandles, fmt.Sprintf("%d closed bars", len(bars)))
	// (3) The strategy with shorts off; a short it proposes anyway is skipped (D87).
	d := s.evaluate(in.ID, bars, sizing, cfg)
	if d.Candidate != nil && d.Candidate.Direction != domain.Long {
		it.Direction = d.Candidate.Direction
		it.fail(StepSignal, "crypto is long only: a %s signal is skipped", d.Candidate.Direction)
		return ""
	}
	c, ok := checkSignal(d, in, l, it)
	if !ok {
		return ""
	}
	dl := &decisionLog{d: domain.Decision{
		ID: s.d.Random.ID(), AccountID: a.ID, At: now.UTC(), Signal: domain.SignalFromCandidate(c, in.Symbol),
	}, asset: domain.AssetCrypto}
	dl.d.Signal.Reason = "crypto: " + c.Reason
	killWhy := s.cryptoStopThenDecide(ctx, a, l, ep, in, el, c, sizing, bars, pf, dl, it)
	s.finishDecision(ctx, dl, it)
	return killWhy
}

// cryptoStopThenDecide replaces the strategy's stop with the crypto stop (D90: the larger of
// 1.5 × the coin's daily ATR(14) and eToro's minimum + 0.5 %, within eToro's bounds and 25 %)
// and runs the remaining steps (decide). A coin whose ATR or stop cannot be had is refused.
func (s *Service) cryptoStopThenDecide(ctx context.Context, a domain.Account, l domain.RiskLimits, ep entryPass, in domain.Instrument, el domain.Eligibility, c domain.Candidate, sizing domain.Cents, bars []domain.Candle, pf domain.Portfolio, dl *decisionLog, it *InstrumentTrace) string {
	atr, err := s.dailyATR(ports.WithAccount(ctx, a), in.ID, s.d.Clock.Now())
	if err != nil {
		it.fail(StepStop, "no daily volatility for %s: %v", in.Symbol, err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	stop, err := domain.CryptoStop(c.Entry, atr, el)
	if err != nil {
		it.fail(StepStop, "no crypto stop: %v", err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	if ok, why := domain.StopWithinBounds(c.Entry, stop, domain.Long, el); !ok {
		it.fail(StepStop, "the crypto stop %s is outside eToro's bounds: %s", stop, why)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	// The target moves out with the wider stop, keeping the strategy's reward-to-risk (R101).
	tp := domain.CryptoTarget(c.Entry, c.StopLossRate, stop, c.TakeProfitRate)
	it.pass(StepStop, fmt.Sprintf("stop %s (the strategy's %s), daily ATR(%d) %s, eToro's minimum %s; target %s (the strategy's %s, same reward-to-risk)",
		stop, c.StopLossRate, cryptoATRPeriod, atr, domain.PercentText(el.LongStop.Min), tp, c.TakeProfitRate))
	c.StopLossRate, c.TakeProfitRate = stop, tp
	dl.d.Signal.StopLoss, dl.d.Signal.TakeProfit = stop, tp
	return s.decide(ctx, a, l, learnTick{mode: domain.LearnOff}, in, el, c, sizing, bars, pf, dl, it, ep)
}

// dailyATR is the coin's ATR(14) of closed daily bars, computed once per risk day (cached in
// this process); a failed read or too little history is an error, never cached.
func (s *Service) dailyATR(bctx context.Context, id domain.InstrumentID, now time.Time) (domain.Micros, error) {
	day := domain.RiskDay(now)
	if atr, ok := s.rt.cachedATR(id, day); ok {
		return atr, nil
	}
	bars, err := s.d.Market.Candles(bctx, id, cryptoDay, cryptoDailyBars)
	if err != nil {
		return 0, err
	}
	bars = domain.ClosedBars(bars, cryptoDay, now)
	if !domain.BarsFresh(bars, cryptoDay, now) {
		return 0, errors.New("the newest closed daily bar is missing or stale")
	}
	atr, ok := domain.ATR(bars, cryptoATRPeriod)
	if !ok || atr <= 0 {
		return 0, fmt.Errorf("%d closed daily bars give no ATR(%d)", len(bars), cryptoATRPeriod)
	}
	s.rt.storeATR(id, day, atr)
	return atr, nil
}

// cryptoCostGate is step (4) for a coin (domain.CryptoCostCheck): eToro's costs, with the
// transaction fee counted for the open and the close, below the gross gain at the take-profit;
// a failed costs call or no fee line is a refusal.
func (s *Service) cryptoCostGate(bctx context.Context, c domain.Candidate, size domain.Cents, entry domain.Micros, it *InstrumentTrace) bool {
	costs, err := s.d.Broker.Costs(bctx, c.Instrument, domain.Long, size)
	if err != nil {
		return it.fail(StepCosts, "the costs could not be read: %v", err)
	}
	fx, err := s.fxRates(bctx, costs, FXMaxAge)
	if err != nil {
		return it.fail(StepCosts, "a cost line could not be converted to USD: %v", err)
	}
	ok, gain, total, why := domain.CryptoCostCheck(size, entry, c.TakeProfitRate, costs, fx)
	if !ok {
		return it.fail(StepCosts, "%s", why)
	}
	msg := fmt.Sprintf("costs $%s (the fee counted for the open and the close), gross gain at the target $%s (size $%s)", total, gain, size)
	for _, cur := range slices.Sorted(maps.Keys(fx)) {
		msg += fmt.Sprintf("; %s converted at eToro's %s USD", cur, fx[cur])
	}
	it.pass(StepCosts, msg)
	return true
}
