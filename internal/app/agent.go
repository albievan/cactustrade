package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/strategy"
)

// The agent (PLAN 4.10) opens positions: at each bar close it walks the account's watchlist,
// asks the strategy for a candidate, checks costs and the LLM reviewer, re-reads cash and the
// price, applies the risk engine and hands an allowed entry to the executor. It never closes
// anything (the supervisor does, D21) and every failure means "no entry" (fail closed).

// Agent timing (OD3, D26).
const (
	// AgentBarInterval is the bar the agent decides on: 5-minute bars.
	AgentBarInterval = 5 * time.Minute
	// AgentDecisionDelay is how long after a bar close the agent decides, so the bar is
	// complete at eToro.
	AgentDecisionDelay = 5 * time.Second
	// agentBars is how many bars the strategy gets (~5 NYSE sessions).
	agentBars = 400
	// agentTickTimeout bounds one account's tick: an entry is followed for up to 2 minutes.
	agentTickTimeout = 4 * time.Minute
	// agentReviewTimeout is the reviewer's time limit when its profile sets none.
	agentReviewTimeout = 60 * time.Second
)

// TraceStep names one step of an entry decision.
type TraceStep string

// The steps of an entry decision, in order (PLAN 4.10).
const (
	StepSession      TraceStep = "session"      // the instrument's market takes entries and is in session
	StepCandles      TraceStep = "candles"      // closed 5-minute bars, the forming one dropped
	StepSignal       TraceStep = "signal"       // the strategy proposes a candidate
	StepStop         TraceStep = "stop"         // crypto only (R96): the stop from the coin's daily ATR, within eToro's bounds
	StepRecord       TraceStep = "record"       // the track record (R85): observe or apply, skip or a size factor
	StepCosts        TraceStep = "costs"        // eToro's costs below the gross gain at the target (OD8)
	StepReview       TraceStep = "review"       // the LLM reviewer's verdict (OD7)
	StepPrices       TraceStep = "prices"       // fresh portfolio and quote
	StepReservations TraceStep = "reservations" // cash held by our unfinished orders
	StepRisk         TraceStep = "risk"         // domain.AssessEntry
	StepOrder        TraceStep = "order"        // the executor placed it
)

// TraceCheck is the outcome of one step.
type TraceCheck struct {
	Step   TraceStep
	Pass   bool
	Detail string
}

// InstrumentTrace is one instrument's way through an agent tick.
type InstrumentTrace struct {
	// Kind is the agent that considered it: the share agent, or the crypto agent (R96).
	Kind       domain.AgentKind
	Instrument domain.InstrumentID
	Symbol     string
	Market     domain.Market
	Direction  domain.Direction
	Checks     []TraceCheck
	// Entered: an order was placed (RequestID, Amount and OrderState say how it ended).
	Entered    bool
	RequestID  string
	Amount     domain.Cents
	OrderState domain.OrderState
	// DecisionID is the decision logged for the candidate ("" = no candidate); DecisionErr
	// says why it could not be stored with its outcome.
	DecisionID  string
	DecisionErr string
}

func (t *InstrumentTrace) pass(step TraceStep, detail string) {
	t.Checks = append(t.Checks, TraceCheck{Step: step, Pass: true, Detail: detail})
}

// fail records a failed step and returns false, so a caller can `return t.fail(...)`.
func (t *InstrumentTrace) fail(step TraceStep, format string, args ...any) bool {
	t.Checks = append(t.Checks, TraceCheck{Step: step, Detail: fmt.Sprintf(format, args...)})
	return false
}

// AgentTrace is what one agent tick did, step by step. Each candidate's way through the
// steps is also persisted as a domain.Decision (PLAN 5.5).
type AgentTrace struct {
	AccountID string
	At        time.Time
	// Skipped says why the tick did nothing ("" = it ran): not running, not reconciled,
	// killed, real mode, no calendar, no lease, no budget…
	Skipped string
	// CryptoSkipped says why the crypto pass (R96, D94) did nothing ("" = it ran, or the
	// crypto agent is not running). Its instruments are in Instruments with Kind crypto.
	CryptoSkipped string
	// CryptoPass: the crypto pass ran (the crypto agent read running after the share pass);
	// CryptoErrors is how many of Errors it added (the trading light keeps the two apart).
	CryptoPass   bool
	CryptoErrors int
	Instruments  []InstrumentTrace
	// Entries counts the orders placed.
	Entries int
	// Killed: the risk engine found the drawdown limit breached and the kill switch was
	// tripped.
	Killed bool
	Errors []string
	// Learning says how the track records ordered the watchlist (apply) or would have
	// (observe); "" = they changed nothing (R85).
	Learning string
}

// AgentLoop runs the agent of every eToro account whose agent is running (a real-money one
// only while real entries may be made there, PLAN 7.22), at each bar
// close plus AgentDecisionDelay, until ctx ends. Each account ticks in its own goroutine with
// a timeout; an account whose previous tick still runs is skipped. It returns when ctx ends
// and every tick has finished.
func (s *Service) AgentLoop(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		now := s.d.Clock.Now()
		if s.d.Sleep(ctx, domain.NextDecision(now, AgentBarInterval, AgentDecisionDelay).Sub(now)) != nil {
			return
		}
		s.agentTickAll(ctx, &wg)
	}
}

// agentTickAll starts one tick per account whose share agent or crypto agent (R96, D94) is
// running and that is not still ticking: every demo account, and a real-money one only while
// realEntryBlocked says nothing (S9, PLAN 7.22; AgentTick checks it again, and each entry
// takes a fresh permit). One tick runs both passes under the account's entry lock.
func (s *Service) agentTickAll(ctx context.Context, wg *sync.WaitGroup) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		s.d.Log.ErrorContext(ctx, "agent: listing accounts failed", "err", err)
		return
	}
	// Full autonomy starts stopped demo agents at the first market open of a day (R28).
	s.autoStartAll(ctx, as)
	for _, a := range as {
		switch {
		case !a.Agentable() || a.Mode != domain.ModeDemo && a.Mode != domain.ModeReal:
			continue // a Trading 212 practice account ticks too (R45.7); a real one never
		case a.Mode == domain.ModeReal && (!s.realStartedAny(a.ID) || s.realEntryBlocked(ctx, a) != ""):
			continue // ticks when a person started the share OR the crypto agent here; each pass gates on its own (96.19a)
		case !s.anyAgentRunning(ctx, a) || !s.rt.claimTick(a.ID):
			continue
		}
		wg.Go(func() {
			defer s.rt.releaseTick(a.ID)
			actx := ports.WithAccount(ctx, a) // log lines name the account and mode (PLAN 7.2)
			cctx, cancel := context.WithTimeout(actx, agentTickTimeout)
			defer cancel()
			tr, err := s.AgentTick(cctx, a.ID)
			switch {
			case err != nil:
				s.d.Log.ErrorContext(actx, "agent tick failed", "account", a.ID, "err", err)
			case len(tr.Errors) > 0:
				s.d.Log.WarnContext(actx, "agent tick had errors", "account", a.ID, "errors", tr.Errors)
			}
		})
	}
}

// anyAgentRunning reports whether the account's share agent, or on eToro its crypto agent, is
// running.
func (s *Service) anyAgentRunning(ctx context.Context, a domain.Account) bool {
	if s.agentState(ctx, a.ID) == domain.AgentRunning {
		return true
	}
	return a.OnPlatform() != domain.PlatformTrading212 && s.agentStateOf(ctx, a.ID, domain.AgentCrypto) == domain.AgentRunning
}

func (r *runtimeState) claimTick(accountID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ticking[accountID] {
		return false
	}
	r.ticking[accountID] = true
	return true
}

func (r *runtimeState) releaseTick(accountID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.ticking, accountID)
}

// AgentTick runs one decision round of an account's agent. It does nothing unless the
// account is an eToro demo account, or a real-money one on which real entries may be made
// (agentGate), whose agent is running, not killed, reconciled, with a
// market calendar (D25), a trading budget and this process holding its lease. One tick runs
// at a time per account; Kill cancels a running one. The trace says what each step decided.
func (s *Service) AgentTick(ctx context.Context, accountID string) (AgentTrace, error) {
	tr := AgentTrace{AccountID: accountID, At: s.d.Clock.Now().UTC()}
	a, err := s.d.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return tr, fmt.Errorf("app.AgentTick: %w", err)
	}
	ctx = ports.WithAccount(ctx, a) // log lines name the account and mode (PLAN 7.2)
	var killWhy string
	if a.OnPlatform() == domain.PlatformTrading212 {
		killWhy = s.t212TickLocked(ctx, a, &tr) // its own path (T212-b); a real account is refused there
	} else {
		killWhy = s.agentTickLocked(ctx, a, &tr)
	}
	if killWhy != "" {
		// Tripped outside the entry lock: Kill holds the control lock and waits for it.
		if err := s.trip(ctx, a, killWhy, s.rt.takeKillDetail(a.ID)); err != nil {
			tr.Errors = append(tr.Errors, "persisting the kill: "+err.Error())
		}
		tr.Killed = true
	}
	s.health.round(tr) // the trading light (R56)
	// After everything was stored and the kill tripped; the bus never blocks (R26).
	s.publishTick(tr)
	return tr, nil
}

// agentTickLocked is the tick under the account's entry lock: the share pass, then the crypto
// pass when the crypto agent is running (R96 96.11). Both passes run under the same lock, so
// two agents never pass the cash and budget checks against the same cash (CLAUDE.md §2.2,
// §2.4). It returns why the kill switch must be tripped ("" = it need not).
func (s *Service) agentTickLocked(ctx context.Context, a domain.Account, tr *AgentTrace) string {
	locks := s.rt.agent(a.ID)
	if !locks.entry.TryLock() {
		tr.Skipped = "the previous tick is still running"
		return ""
	}
	defer locks.entry.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	s.rt.setEntryCancel(a.ID, cancel)
	defer func() {
		s.rt.setEntryCancel(a.ID, nil)
		cancel()
	}()
	if killWhy := s.sharePass(ctx, a, tr); killWhy != "" {
		return killWhy
	}
	if s.agentStateOf(ctx, a.ID, domain.AgentCrypto) != domain.AgentRunning {
		return ""
	}
	tr.CryptoPass = true
	n := len(tr.Errors)
	// The crypto pass has its own child context: the crypto kill cancels it alone (review
	// 2026-12-05), the account's kill the whole tick.
	cctx, ccancel := context.WithCancel(ctx)
	s.rt.setCryptoCancel(a.ID, ccancel)
	defer func() {
		s.rt.setCryptoCancel(a.ID, nil)
		ccancel()
	}()
	killWhy := s.cryptoPass(cctx, a, tr)
	tr.CryptoErrors = len(tr.Errors) - n
	return killWhy
}

// sharePass is the share agent's round (PLAN 4.10), unchanged by crypto. It returns why the
// kill switch must be tripped ("" = it need not).
func (s *Service) sharePass(ctx context.Context, a domain.Account, tr *AgentTrace) string {
	if tr.Skipped = s.agentGate(ctx, a); tr.Skipped != "" {
		return ""
	}
	l := s.riskLimits(ctx, a.ID)
	if l.TradingBudget <= 0 {
		tr.Skipped = "no trading budget is set"
		return ""
	}
	wl, err := s.d.Store.Watchlist().List(ctx, a.ID)
	if err != nil {
		tr.Skipped = "reading the watchlist failed"
		tr.Errors = append(tr.Errors, err.Error())
		return ""
	}
	if len(wl) == 0 {
		tr.Skipped = "the watchlist is empty"
		return ""
	}
	pol := s.policyOf(ctx, a)
	if pol.OwnerSharesOnly {
		// Low autonomy (R28): only the shares a person put on the watchlist are traded.
		wl = slices.DeleteFunc(wl, func(w domain.WatchItem) bool { return domain.IsAutoAdded(w.AddedBy) })
		if len(wl) == 0 {
			tr.Skipped = "no share on the watchlist was added by a person (low autonomy trades only those)"
			return ""
		}
	}
	// What the account learnt after the close (R85), read once per tick.
	lt := s.readLearning(ctx, a.ID)
	lt.maxPosition = s.effectiveAggressiveness(ctx, a).Params().MaxPosition // as strategyConfig
	if why := lt.blocksEntries(); why != "" {
		tr.Skipped = why
		return ""
	}
	wl = lt.rank(wl, tr)
	cfg := s.strategyConfig(ctx, a, l)
	s.markRan(ctx, a, domain.RiskDay(s.d.Clock.Now()))
	pf, err := s.d.Broker.Portfolio(ports.WithAccount(ctx, a))
	if err != nil {
		tr.Skipped = "reading the portfolio failed"
		tr.Errors = append(tr.Errors, err.Error())
		return ""
	}
	sizing := min(l.TradingBudget, pf.Equity())
	if sizing <= 0 {
		tr.Skipped = "no equity"
		return ""
	}
	items := make([]universeItem, 0, len(wl))
	for _, w := range wl {
		items = append(items, universeItem{in: w.Instrument})
	}
	elig := s.refreshEligibility(ctx, domain.AccountView{Account: a, Access: domain.AccessOwner}, items)
	for _, w := range wl {
		if ctx.Err() != nil {
			tr.Errors = append(tr.Errors, "cancelled: "+ctx.Err().Error())
			return ""
		}
		// A pause, stop or kill between two instruments ends the round.
		if st := s.agentState(ctx, a.ID); st != domain.AgentRunning {
			tr.Errors = append(tr.Errors, "the agent became "+string(st))
			return ""
		}
		it := InstrumentTrace{Kind: domain.AgentShares, Instrument: w.Instrument.ID, Symbol: w.Instrument.Symbol, Market: w.Instrument.Market}
		killWhy := s.consider(ctx, a, l, cfg, lt, w.Instrument, elig[w.Instrument.ID], pf, sizing, &it)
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

// agentGate says why the account's share agent may not enter now ("" = it may).
func (s *Service) agentGate(ctx context.Context, a domain.Account) string {
	return s.agentGateKind(ctx, a, domain.AgentShares)
}

// agentGateKind says why the account's agent of kind k may not enter now ("" = it may): the
// account's own conditions (tradable, a mode, the clients, real-money rules, a calendar, the
// account's kill switch, reconciled, the lease) and the agent of kind k running.
func (s *Service) agentGateKind(ctx context.Context, a domain.Account, k domain.AgentKind) string {
	switch {
	case !a.Tradable():
		return "view-only account"
	case a.Mode != domain.ModeDemo && a.Mode != domain.ModeReal:
		return "real mode is gated (phase 7): the account has no trading mode"
	case s.d.Broker == nil || s.d.Market == nil:
		return "the eToro client is not configured"
	}
	if a.Mode == domain.ModeReal {
		if why := s.realEntryBlocked(ctx, a); why != "" { // read once (review m2)
			return "real mode is gated (phase 7): " + why
		}
		if !s.rt.realStartedHere(realKey(a.ID, k)) { // this kind's own start (96.19a)
			return "real mode: the " + agentNoun(k) + " was not started by a person since this process started (OD26)"
		}
	}
	if s.d.Calendar == nil {
		return "no market calendar: entries need one (D25)"
	}
	if st := s.agentStateOf(ctx, a.ID, k); st != domain.AgentRunning {
		return "the " + agentNoun(k) + " is " + string(st)
	}
	switch killed, err := s.isKilled(ctx, a.ID); {
	case err != nil:
		return "the kill switch cannot be read"
	case killed:
		return "the kill switch is on"
	}
	if rc := s.Reconciled(a.ID); !rc.OK {
		return "the account is not reconciled: " + rc.Reason
	}
	if why := s.entryHoldBlock(ctx, a.ID); why != "" {
		return why // D96: a person must say whose a held position is first
	}
	return s.leaseProblem(ctx, a.ID)
}

// consider takes one watchlist instrument through the entry steps and places the entry if
// every step passes. Once the strategy has proposed a valid candidate, exactly one decision
// is logged for it (PLAN 5.5). It returns why the kill switch must be tripped ("" = it need
// not).
func (s *Service) consider(ctx context.Context, a domain.Account, l domain.RiskLimits, cfg strategy.Config, lt learnTick, in domain.Instrument, el domain.Eligibility, pf domain.Portfolio, sizing domain.Cents, it *InstrumentTrace) string {
	bctx := ports.WithAccount(ctx, a)
	now := s.d.Clock.Now()
	// (0) Never a coin: crypto is the crypto agent's alone (D94; review 2026-12-05), even when
	// one is found on the share watchlist (domain.EntriesAllowed allows the CRYPTO market).
	if in.Market == domain.MarketCrypto || in.Asset() == domain.AssetCrypto {
		it.fail(StepSession, "%s is crypto: only the crypto agent trades it", in.Symbol)
		return ""
	}
	// (1) The instrument's own market is in session, and not too close to its end.
	if _, ok := s.entrySession(in, now, l, it); !ok {
		return ""
	}
	for _, p := range pf.Positions {
		if p.Instrument == in.ID {
			it.fail(StepSession, "a position in %s is already open", in.Symbol)
			return ""
		}
	}
	// (2) Closed 5-minute bars only (U5: the newest may still be forming).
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
	// (3) The strategy, sized by min(budget, equity); shorts only when allowed.
	c, ok := s.signal(in, bars, sizing, l, cfg, it)
	if !ok {
		return ""
	}
	dl := &decisionLog{d: domain.Decision{
		ID: s.d.Random.ID(), AccountID: a.ID, At: now.UTC(), Signal: domain.SignalFromCandidate(c, in.Symbol),
	}}
	killWhy := s.decide(ctx, a, l, lt, in, el, c, sizing, bars, pf, dl, it, entryPass{kind: domain.AgentShares})
	s.finishDecision(ctx, dl, it)
	return killWhy
}

// entryPass is what differs between the share pass and the crypto pass in decide: the
// agent's kind and, for crypto, the per-trade risk (D90). The share pass's zero value of
// riskPerTrade is never read.
type entryPass struct {
	kind         domain.AgentKind
	riskPerTrade domain.BasisPoints
}

// crypto reports whether this is the crypto pass.
func (p entryPass) crypto() bool { return p.kind == domain.AgentCrypto }

// asset is the asset class the pass's entries carry: crypto, or the zero value (a share, as
// before R96).
func (p entryPass) asset() domain.AssetClass {
	if p.crypto() {
		return domain.AssetCrypto
	}
	return ""
}

// decisionLog is the decision being made about one candidate. stored: it was written as
// pending before the order row (and is updated, not added, at the end).
type decisionLog struct {
	d      domain.Decision
	stored bool
	// learn is what the track record did or would have done (R85; "" = learning is off). It
	// follows the stored risk reason, so the decision log shows it.
	learn string
	// asset is the asset class of the candidate (R114: the live activity log's crypto filter).
	asset domain.AssetClass
}

// end sets the outcome; why is added to the risk reason when the risk engine said nothing
// (a refusal before it, or why an allowed entry was not sent).
func (dl *decisionLog) end(o domain.DecisionOutcome, why string) {
	dl.d.Outcome = o
	switch {
	case why == "":
	case dl.d.Risk.Reason == "":
		dl.d.Risk.Reason = why
	default:
		dl.d.Risk.Reason += "; " + why
	}
}

// lastDetail is the detail of the trace's last check.
func lastDetail(it *InstrumentTrace) string {
	if len(it.Checks) == 0 {
		return ""
	}
	return it.Checks[len(it.Checks)-1].Detail
}

// finishDecision stores the decision with its outcome: an update of the pending row, or a
// new row. A failed write is reported in the trace; the entry itself was already decided (a
// decision that could not be written as pending never led to an order). The write is not
// cancelled with ctx (a kill must not lose the record of an order already sent).
func (s *Service) finishDecision(ctx context.Context, dl *decisionLog, it *InstrumentTrace) {
	if dl.d.Outcome == "" || dl.d.Outcome == domain.DecisionPending {
		dl.end(domain.DecisionOrderFailed, "the decision ended without an outcome")
	}
	// What learning did follows the risk engine's reason (review of 85.1–85.8): the stored
	// reason is cut at domain.MaxDecisionReason bytes (Clip), and the cut must fall on the record's
	// text, never on the risk engine's.
	if dl.learn != "" {
		if dl.d.Risk.Reason == "" {
			dl.d.Risk.Reason = "record: " + dl.learn
		} else {
			dl.d.Risk.Reason += "; record: " + dl.learn
		}
	}
	wctx := context.WithoutCancel(ctx)
	it.DecisionID = dl.d.ID
	err := errors.New("not stored")
	if !dl.stored {
		err = s.d.Store.Decisions().Add(wctx, dl.d)
	}
	if dl.stored || errors.Is(err, domain.ErrConflict) {
		err = s.d.Store.Decisions().Update(wctx, dl.d)
	}
	if err != nil {
		it.DecisionErr = fmt.Sprintf("storing decision %s (%s) failed: %v", dl.d.ID, dl.d.Outcome, err)
		s.d.Log.ErrorContext(ctx, "storing a decision failed", "account", dl.d.AccountID, "decision", dl.d.ID, "outcome", dl.d.Outcome, "err", err)
	}
	// After the write (attempted), like an event: a live viewer sees the decision even when
	// the database refused it; the decision log has it once stored (R26).
	s.publishDecision(dl.d, it.OrderState, dl.asset)
}

// decide runs steps (4)–(9) for a candidate and records each answer in dl. It returns why
// the kill switch must be tripped ("" = it need not).
func (s *Service) decide(ctx context.Context, a domain.Account, l domain.RiskLimits, lt learnTick, in domain.Instrument, el domain.Eligibility, c domain.Candidate, sizing domain.Cents, bars []domain.Candle, pf domain.Portfolio, dl *decisionLog, it *InstrumentTrace, ep entryPass) string {
	bctx := ports.WithAccount(ctx, a)
	size := min(c.SuggestedSize, sizing)
	// (3b) The track record (R85): in apply mode it may skip the candidate or scale its size
	// by 50–150 %; everything after (costs, the reviewer, fresh prices, reservations and the
	// risk engine) sees the scaled size and is unchanged (D77).
	size, ok := recordStep(lt, in, c, size, sizing, dl, it)
	if !ok {
		dl.end(domain.DecisionRejectedRecord, "") // the decision log shows dl.learn
		return ""
	}
	// (4) Costs below the gross gain at the take-profit (OD8); a coin's fee counted twice.
	if !s.costGateFor(bctx, ep, c, size, c.Entry, it) {
		dl.end(domain.DecisionRejectedCost, lastDetail(it))
		return ""
	}
	// (5) The LLM reviewer, when reviewing is on (OD7): it can only shrink or reject.
	size, ok = s.agentReviewAsset(ctx, a, lt, in, c, size, bars, pf, dl, it, ep.asset())
	if !ok {
		dl.end(domain.DecisionRejectedReviewer, "")
		return ""
	}
	// (6) Fresh cash and a fresh price; the stop must still be on the losing side.
	fresh, q, entry, ok := s.freshPrices(bctx, c, l, it)
	if !ok {
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	// The steps before (bars, costs, the reviewer) may have taken a while: the decision is
	// made at the time of the fresh figures (review M1), and the session is looked up again.
	now := s.d.Clock.Now()
	sess, ok := s.sessionNow(in, now, it)
	if !ok {
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	// (7) Our unfinished orders hold cash and block their instruments (D24), and so do fills
	// the portfolio does not show yet (review B1).
	res, err := s.reservations(ctx, a.ID, fresh, now)
	if err != nil {
		it.fail(StepReservations, "reading our orders failed: %v", err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	// Open crypto positions count against the crypto cap through the asset class cactusTrade
	// stored with them, or for positions held by hand their instrument's (eToro's portfolio
	// does not say; R96 96.10, review 2026-12-05).
	if fresh, err = s.withOwnAssets(ctx, a, fresh, ep.crypto()); err != nil {
		it.fail(StepReservations, "%v", err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	it.pass(StepReservations, fmt.Sprintf("$%s reserved by %d order(s)", res.Amount, res.Count))
	// (8) The risk engine, on the fresh equity folded into today's risk state.
	rs, err := s.observe(ctx, a, fresh, l, now)
	if err != nil {
		it.fail(StepRisk, "storing the risk state failed: %v", err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	blocked, err := s.isBlocked(ctx, a.ID, in.ID)
	if err != nil {
		it.fail(StepRisk, "reading the instrument blocks failed: %v", err)
		dl.end(domain.DecisionRejectedRisk, lastDetail(it))
		return ""
	}
	// A real-money entry is assessed with a permit taken now (PLAN 7.22); the executor takes
	// another, fresh one right before the send.
	var permit domain.RealPermit
	if a.Mode == domain.ModeReal {
		if permit, err = s.realEntryPermit(ctx, a, ep.kind, now); err != nil {
			it.fail(StepRisk, "%v", err)
			dl.end(domain.DecisionRejectedRisk, lastDetail(it))
			return ""
		}
	}
	rin := res.Apply(domain.RiskInput{
		Now: now, Mode: a.Mode, AccountID: a.ID, Permit: permit, SessionOpen: sess.Open, SessionClose: sess.Close, Trading: sess.Trading,
		Portfolio: fresh, Instrument: in.ID, Direction: c.Direction, Eligibility: el,
		Entry: entry, QuoteAt: q.At, StopLoss: c.StopLossRate, Requested: size, Limits: l, State: rs.State,
		Reconciled: s.Reconciled(a.ID).OK, Blocked: blocked,
	})
	if ep.crypto() {
		// A coin (R96): long only, the crypto cap, the loss to the stop within the per-trade
		// risk, eToro's stop bounds (domain.AssessEntry).
		rin.Asset, rin.RiskPerTrade = domain.AssetCrypto, ep.riskPerTrade
	}
	dec := domain.AssessEntry(rin)
	if dec.Kill || !dec.Allowed {
		if dec.Kill {
			// The plain-English facts (R102): the kill reason is the one line, the detail the figures.
			t := drawdownTrip(now, "USD", rin.Portfolio.Split(), rs, l)
			s.rt.noteKillDetail(a.ID, t.Detail())
			dec.Reason = t.Reason()
		}
		it.fail(StepRisk, "%s", dec.Reason)
		dl.d.Risk = domain.DecisionRisk{Reason: dec.Reason}
		dl.end(domain.DecisionRejectedRisk, "")
		if dec.Kill {
			return dec.Reason
		}
		return ""
	}
	dl.d.Risk = domain.DecisionRisk{Allowed: true, Size: dec.Size, Reason: cmpOr(dec.Reason, fmt.Sprintf("allowed $%s of $%s requested", dec.Size, size))}
	// The cost gate again when the engine shrank the size: fixed fees weigh more.
	if dec.Size < size && !s.costGateFor(bctx, ep, c, dec.Size, entry, it) {
		dl.end(domain.DecisionRejectedCost, lastDetail(it))
		return ""
	}
	it.pass(StepRisk, fmt.Sprintf("allowed $%s of $%s requested", dec.Size, size))
	// (9) The executor: the decision first (pending, with the request id), then the order
	// row, then the send (PLAN 5.5; CLAUDE.md §2.7).
	if st := s.agentStateOf(ctx, a.ID, ep.kind); st != domain.AgentRunning {
		it.fail(StepOrder, "the %s became %s", agentNoun(ep.kind), st)
		dl.end(domain.DecisionOrderFailed, "not sent: the "+agentNoun(ep.kind)+" became "+string(st))
		return ""
	}
	dl.d.Outcome, dl.d.OrderRequestID = domain.DecisionPending, s.d.Random.ID()
	if err := s.d.Store.Decisions().Add(ctx, dl.d); err != nil {
		it.fail(StepOrder, "storing the decision failed, nothing sent: %v", err)
		dl.d.OrderRequestID = ""
		dl.end(domain.DecisionOrderFailed, "not sent: the decision could not be stored first")
		return ""
	}
	dl.stored = true
	o, err := s.placeEntry(ctx, a, entryRequest{
		Direction: c.Direction, Instrument: in.ID, Amount: dec.Size, Entry: entry,
		StopLoss: c.StopLossRate, TakeProfit: c.TakeProfitRate, PortfolioAt: fresh.AsOf, RequestID: dl.d.OrderRequestID,
		Asset: ep.asset(),
	}, l)
	it.RequestID, it.OrderState, it.Amount = o.RequestID, o.State, o.Amount
	it.Entered = o.RequestID != "" && o.Sends > 0
	dl.d.OrderRequestID = o.RequestID // "" when no order row was stored
	if it.Entered {
		dl.end(domain.DecisionOrdered, "")
	} else {
		why := "not sent"
		if err != nil {
			why += ": " + err.Error()
		}
		dl.end(domain.DecisionOrderFailed, why)
	}
	if err != nil {
		it.fail(StepOrder, "%v", err)
		return ""
	}
	it.pass(StepOrder, fmt.Sprintf("%s $%s, order %s is %s", c.Direction, o.Amount, o.RequestID, o.State))
	return ""
}

// entrySession checks step (1): the instrument's market takes entries (OD9) and is in
// session now, before the no-entry window at its end.
func (s *Service) entrySession(in domain.Instrument, now time.Time, l domain.RiskLimits, it *InstrumentTrace) (domain.MarketSession, bool) {
	if ok, why := domain.EntriesAllowed(in.Market); !ok {
		return domain.MarketSession{}, it.fail(StepSession, "%s", why)
	}
	open, closeAt, trading, err := s.d.Calendar.Session(in.Market, now)
	switch {
	case err != nil:
		return domain.MarketSession{}, it.fail(StepSession, "calendar: %v", err)
	case !trading || now.Before(open) || !now.Before(closeAt):
		return domain.MarketSession{}, it.fail(StepSession, "%s is not in session", in.Market)
	case !now.Before(closeAt.Add(-l.NoEntryBeforeClose)):
		return domain.MarketSession{}, it.fail(StepSession, "%s closes within %s", in.Market, l.NoEntryBeforeClose)
	}
	it.pass(StepSession, fmt.Sprintf("%s in session until %s", in.Market, closeAt.Format(time.RFC3339)))
	return domain.MarketSession{Known: true, Trading: trading, Open: open, Close: closeAt}, true
}

// sessionNow looks the instrument's session up again at now (the entry window itself is
// checked by domain.AssessEntry).
func (s *Service) sessionNow(in domain.Instrument, now time.Time, it *InstrumentTrace) (domain.MarketSession, bool) {
	open, closeAt, trading, err := s.d.Calendar.Session(in.Market, now)
	if err != nil {
		return domain.MarketSession{}, it.fail(StepRisk, "calendar: %v", err)
	}
	return domain.MarketSession{Known: true, Trading: trading, Open: open, Close: closeAt}, true
}

// recentOrders is how many of an account's latest orders are searched for fills the
// portfolio may not show yet (far more than eToro's execution quota allows in
// FillVisibleAfter).
const recentOrders = 200

// reservations is what the account's own orders hold back at now against the portfolio pf:
// every unfinished open order, plus every fill pf does not show yet (review B1).
func (s *Service) reservations(ctx context.Context, accountID string, pf domain.Portfolio, now time.Time) (domain.Reservation, error) {
	open, err := s.d.Store.Orders().ListOpen(ctx, accountID)
	if err != nil {
		return domain.Reservation{}, err
	}
	recent, err := s.d.Store.Orders().List(ctx, accountID, recentOrders)
	if err != nil {
		return domain.Reservation{}, err
	}
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, accountID)
	if err != nil {
		return domain.Reservation{}, err
	}
	return domain.Reservations(open).WithUnseenFills(recent, ours, pf, now), nil
}

// signal runs step (3): the strategy's candidate, checked for shape.
func (s *Service) signal(in domain.Instrument, bars []domain.Candle, sizing domain.Cents, l domain.RiskLimits, cfg strategy.Config, it *InstrumentTrace) (domain.Candidate, bool) {
	return checkSignal(s.evaluate(in.ID, bars, sizing, cfg), in, l, it)
}

// checkSignal checks the strategy's decision d for instrument in: a candidate of the right
// shape (step 3).
func checkSignal(d strategy.Decision, in domain.Instrument, l domain.RiskLimits, it *InstrumentTrace) (domain.Candidate, bool) {
	if d.Candidate == nil {
		return domain.Candidate{}, it.fail(StepSignal, "no signal: %s", d.Reason)
	}
	c := *d.Candidate
	it.Direction = c.Direction
	switch {
	case c.Instrument != in.ID:
		return c, it.fail(StepSignal, "the candidate is for instrument %d", c.Instrument)
	case !c.Direction.Valid():
		return c, it.fail(StepSignal, "unknown direction %q", c.Direction)
	case c.Direction == domain.Short && l.MaxShort <= 0:
		return c, it.fail(StepSignal, "shorts are off for this account (short limit 0)")
	case c.SuggestedSize <= 0 || c.Entry <= 0 || c.StopLossRate <= 0:
		return c, it.fail(StepSignal, "the candidate has no size, entry or stop")
	case c.Direction == domain.Long && c.StopLossRate >= c.Entry, c.Direction == domain.Short && c.StopLossRate <= c.Entry:
		return c, it.fail(StepSignal, "the stop %s is not on the losing side of the entry %s", c.StopLossRate, c.Entry)
	}
	it.pass(StepSignal, c.Playbook+": "+c.Reason)
	return c, true
}

// costGateFor is the cost gate of the pass: costGate for a share, cryptoCostGate for a coin.
func (s *Service) costGateFor(bctx context.Context, ep entryPass, c domain.Candidate, size domain.Cents, entry domain.Micros, it *InstrumentTrace) bool {
	if ep.crypto() {
		return s.cryptoCostGate(bctx, c, size, entry, it)
	}
	return s.costGate(bctx, c, size, entry, it)
}

// costGate runs step (4) for size at entry: eToro's costs must stay below the gross gain at
// the take-profit; a failed costs call is a refusal (OD8). Cost lines in AUD or GBX/GBP are
// converted to USD with eToro's own rate, no older than FXMaxAge.
func (s *Service) costGate(bctx context.Context, c domain.Candidate, size domain.Cents, entry domain.Micros, it *InstrumentTrace) bool {
	costs, err := s.d.Broker.Costs(bctx, c.Instrument, c.Direction, size)
	if err != nil {
		return it.fail(StepCosts, "the costs could not be read: %v", err)
	}
	fx, err := s.fxRates(bctx, costs, FXMaxAge)
	if err != nil {
		return it.fail(StepCosts, "a cost line could not be converted to USD: %v", err)
	}
	ok, gain, total, why := domain.CostCheck(size, c.Direction, entry, c.TakeProfitRate, costs, fx)
	if !ok {
		return it.fail(StepCosts, "%s", why)
	}
	msg := fmt.Sprintf("costs $%s, gross gain at the target $%s (size $%s)", total, gain, size)
	for _, cur := range slices.Sorted(maps.Keys(fx)) {
		msg += fmt.Sprintf("; %s converted at eToro's %s USD", cur, fx[cur])
	}
	it.pass(StepCosts, msg)
	return true
}

// agentReview runs step (5). With reviewing off the size passes unchanged. With it on, any
// error, timeout or unusable answer is a rejection (OD7), and the verdict can only shrink
// the size (domain.ApplyVerdict). Every call is logged (PLAN 5.5); a call that cannot be
// logged is a rejection too.
//
// In apply mode the reviewer also sees the untrusted context (85.13, D81): the share's track
// record and up to five recent notes, inside the delimited block; notes that cannot be read
// then reject the trade (D78, fail closed). Observe and off send no context (D76: observe
// changes no order); observe only notes in the trace what would have been shown.
func (s *Service) agentReview(ctx context.Context, a domain.Account, lt learnTick, in domain.Instrument, c domain.Candidate, size domain.Cents, bars []domain.Candle, pf domain.Portfolio, dl *decisionLog, it *InstrumentTrace) (domain.Cents, bool) {
	return s.agentReviewAsset(ctx, a, lt, in, c, size, bars, pf, dl, it, "")
}

// agentReviewAsset is agentReview for a candidate of asset class asset: a crypto candidate is
// named so in the reviewer's prompt (R96); the zero value is a share, as before.
func (s *Service) agentReviewAsset(ctx context.Context, a domain.Account, lt learnTick, in domain.Instrument, c domain.Candidate, size domain.Cents, bars []domain.Candle, pf domain.Portfolio, dl *decisionLog, it *InstrumentTrace, asset domain.AssetClass) (domain.Cents, bool) {
	reject := func(format string, args ...any) (domain.Cents, bool) {
		it.fail(StepReview, format, args...)
		dl.d.Verdict.Kind, dl.d.Verdict.SizeBp, dl.d.Verdict.Reason = domain.VerdictReject, 0, lastDetail(it)
		return 0, false
	}
	pr, key, on, err := s.reviewerFor(ctx, "")
	switch {
	case !on:
		it.pass(StepReview, "reviewing is off")
		dl.d.Verdict.Reason = "reviewing is off"
		return size, true
	case err != nil:
		return reject("the reviewer is unusable: %v", err)
	case s.d.LLM == nil:
		return reject("reviewing is on but no reviewer is available")
	}
	if err := pr.Validate(); err != nil {
		return reject("the reviewer's setup is invalid: %v", err)
	}
	instructions, err := s.reviewerInstructions(ctx)
	if err != nil {
		return reject("the reviewer is unusable: %v", err)
	}
	timeout := time.Duration(pr.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = agentReviewTimeout
	}
	recent := bars
	if len(recent) > 30 {
		recent = recent[len(recent)-30:]
	}
	var today domain.Cents
	if rs, err := s.d.Store.RiskStates().Get(ctx, a.ID); err == nil && rs.State.StartOfDayEquity > 0 {
		today = pf.Equity() - rs.State.StartOfDayEquity
	}
	rc, cerr := s.reviewContext(ctx, lt, in, c)
	if cerr != nil {
		// Only apply builds a context to send (D76), so only apply gets here.
		return reject("the knowledge notes cannot be read in apply mode: no entry (D78): %v", cerr)
	}
	contextNote := s.observedContext(ctx, lt, in, c)
	c.SuggestedSize = size
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := s.d.Clock.Now()
	v, call, err := s.d.LLM.Review(rctx, pr.LLMConfig, key, ports.ReviewInput{
		Instructions: instructions, Candidate: c, RecentCandles: recent, Positions: slices.Clone(pf.Positions), TodayPnL: today,
		Context: rc, Asset: asset,
	})
	if err == nil && rctx.Err() != nil {
		err = rctx.Err() // an answer after the time limit is not used
	}
	if err != nil && call.Error == "" {
		call.Error = err.Error()
	}
	if lerr := s.logCall(ctx, &call, a.ID, domain.LLMPurposeAgent, pr, start); lerr != nil {
		return reject("%v: rejected", lerr)
	}
	dl.d.Verdict.LLMCallID = call.ID
	if err != nil {
		return reject("no usable answer from %s: %v", pr.Name, err)
	}
	cv := domain.ClampVerdict(v)
	after := domain.ApplyVerdict(size, v)
	dl.d.Verdict.Kind, dl.d.Verdict.SizeBp, dl.d.Verdict.Reason = cv.Kind, cv.SizeBp, cv.Reason
	if after <= 0 {
		it.fail(StepReview, "%s rejected it: %s", pr.Name, cv.Reason)
		dl.d.Verdict.Kind, dl.d.Verdict.SizeBp = domain.VerdictReject, 0
		return 0, false
	}
	it.pass(StepReview, fmt.Sprintf("%s: %s, $%s of $%s%s", pr.Name, cv.Kind, after, size, contextNote))
	return after, true
}

// freshPrices runs step (6): a fresh portfolio and quote; the entry is the ask for a long and
// the bid for a short. The stop must still be on the losing side and the take-profit on the
// winning side of that price.
func (s *Service) freshPrices(bctx context.Context, c domain.Candidate, l domain.RiskLimits, it *InstrumentTrace) (domain.Portfolio, domain.Quote, domain.Micros, bool) {
	pf, err := s.d.Broker.Portfolio(bctx)
	if err != nil {
		return pf, domain.Quote{}, 0, it.fail(StepPrices, "reading the portfolio failed: %v", err)
	}
	qs, err := s.d.Market.Quotes(bctx, []domain.InstrumentID{c.Instrument})
	if err != nil {
		return pf, domain.Quote{}, 0, it.fail(StepPrices, "reading the price failed: %v", err)
	}
	i := slices.IndexFunc(qs, func(q domain.Quote) bool { return q.Instrument == c.Instrument })
	if i < 0 {
		return pf, domain.Quote{}, 0, it.fail(StepPrices, "no price")
	}
	q := qs[i]
	entry := q.Ask
	if c.Direction == domain.Short {
		entry = q.Bid
	}
	now := s.d.Clock.Now()
	switch {
	case q.Delayed:
		return pf, q, 0, it.fail(StepPrices, "the price is delayed")
	case q.At.IsZero() || now.Sub(q.At) > l.MaxQuoteAge || q.At.After(now.Add(time.Second)):
		return pf, q, 0, it.fail(StepPrices, "the price is stale (%s)", q.At.Format(time.RFC3339))
	case entry <= 0:
		return pf, q, 0, it.fail(StepPrices, "no bid/ask")
	case c.Direction == domain.Long && c.StopLossRate >= entry, c.Direction == domain.Short && c.StopLossRate <= entry:
		return pf, q, 0, it.fail(StepPrices, "the price %s has passed the stop %s", entry, c.StopLossRate)
	case c.TakeProfitRate > 0 && (c.Direction == domain.Long && c.TakeProfitRate <= entry || c.Direction == domain.Short && c.TakeProfitRate >= entry):
		return pf, q, 0, it.fail(StepPrices, "the price %s has passed the take-profit %s", entry, c.TakeProfitRate)
	}
	it.pass(StepPrices, fmt.Sprintf("entry %s, cash $%s", entry, pf.AvailableCash))
	return pf, q, entry, true
}

// isBlocked reports whether the instrument is blocked for the account.
func (s *Service) isBlocked(ctx context.Context, accountID string, id domain.InstrumentID) (bool, error) {
	bs, err := s.d.Store.InstrumentBlocks().List(ctx, accountID)
	if err != nil {
		return true, err
	}
	return slices.ContainsFunc(bs, func(b domain.InstrumentBlock) bool { return b.Instrument == id }), nil
}
