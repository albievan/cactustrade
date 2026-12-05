package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
	"github.com/albievan/cactustrade/internal/strategy"
)

// The sequence property test (PLAN 4.12): seeded random scenarios in which the supervisor and
// the agent run tick by tick against the simulated eToro account, with random prices, fills,
// rejections, lost answers, 429s, LLM verdicts (garbage included), limits, shorts, kills and
// resets. Every order the agent sends is checked when it reaches the broker, and the account
// after every tick. A fake clock and a sleep that only moves it keep it fast and
// reproducible: a failure names its seed and tick.

const (
	propScenarios  = 300
	propTicks      = 200
	propMinEntries = 500
	propForeignID  = 424_242
	propForeignIn  = domain.InstrumentID(999)
)

// propInstruments are the shares of every scenario: NYSE, LSE and ASX.
var propInstruments = []struct {
	id  domain.InstrumentID
	sym string
}{
	{instNYSE, "AAPL"}, {instLSE, "BARC.L"}, {instASX, "CBA.ASX"}, {104, "MSFT"}, {105, "NVDA"}, {106, "BHP.ASX"},
}

// propStats counts what the scenarios exercised.
type propStats struct {
	entries, shorts, rateLimits, manualKills, trips, resets, latches, stopOuts, faults, limitChanges int
	// The eToro risks of the simulator (review M4): lookups answered 404 by the lookup lag,
	// opens sent while a fill of ours was missing from the portfolio (B1), fills reported
	// without executions, 429s that were processed, partial closes, and scenarios armed with
	// a broker that fills a repeated request id again (never triggered: opens are never
	// resent).
	laggedLookups, hiddenAtOpen, emptyFills, processed429s, partialCloses, duplicateArmed int
	// refNotFound counts lookups by request id answered 404 in scenarios played with eToro's
	// live lookup (live findings 2026-11-24: 404 by request id, found by order id).
	refNotFound int
	// heldLongs counts longs of ours seen open at a loss past their flatten time (D84).
	heldLongs int
	// The crypto scenarios (R96 96.11): crypto entries sent, crypto shorts the strategy
	// proposed (each must be skipped), crypto kills, crypto kill resets and crypto entries
	// sent in the same tick as a share entry.
	cryptoEntries, cryptoShortsProposed, cryptoKills, cryptoResets, mixedTicks int
}

func (p *propStats) add(o propStats) {
	p.entries += o.entries
	p.shorts += o.shorts
	p.rateLimits += o.rateLimits
	p.manualKills += o.manualKills
	p.trips += o.trips
	p.resets += o.resets
	p.latches += o.latches
	p.stopOuts += o.stopOuts
	p.faults += o.faults
	p.limitChanges += o.limitChanges
	p.laggedLookups += o.laggedLookups
	p.hiddenAtOpen += o.hiddenAtOpen
	p.emptyFills += o.emptyFills
	p.processed429s += o.processed429s
	p.partialCloses += o.partialCloses
	p.duplicateArmed += o.duplicateArmed
	p.refNotFound += o.refNotFound
	p.heldLongs += o.heldLongs
	p.cryptoEntries += o.cryptoEntries
	p.cryptoShortsProposed += o.cryptoShortsProposed
	p.cryptoKills += o.cryptoKills
	p.cryptoResets += o.cryptoResets
	p.mixedTicks += o.mixedTicks
}

// unexercised names the behaviours no scenario exercised.
func (p propStats) unexercised() []string {
	var out []string
	for name, n := range map[string]int{
		"shorts": p.shorts, "429s": p.rateLimits, "manual kills": p.manualKills, "drawdown trips": p.trips,
		"resets": p.resets, "daily latches": p.latches, "stop-outs": p.stopOuts, "longs held at a loss (D84)": p.heldLongs, "unreadable portfolios": p.faults,
		"limit changes": p.limitChanges, "lookup lag": p.laggedLookups, "portfolio lag at an open": p.hiddenAtOpen,
		"fills without executions": p.emptyFills, "processed 429s": p.processed429s, "partial closes": p.partialCloses,
		"duplicate-filling broker": p.duplicateArmed, "lookups by request id answered 404": p.refNotFound,
	} {
		if n == 0 {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func TestAgentSequenceProperties(t *testing.T) {
	var (
		mu    sync.Mutex
		total propStats
	)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range uint64(propScenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				st := runPropScenario(t, seed, propTicks)
				mu.Lock()
				total.add(st)
				mu.Unlock()
			})
		}
	})
	t.Logf("exercised: %+v", total)
	switch missing := total.unexercised(); {
	case total.entries < propMinEntries:
		t.Fatalf("only %d entries exercised, want at least %d", total.entries, propMinEntries)
	case len(missing) > 0:
		t.Fatalf("never exercised: %s (%+v)", strings.Join(missing, ", "), total)
	}
}

// propCryptoScenarios and propMinCryptoEntries size the crypto run (R96 96.11).
const (
	propCryptoScenarios  = 150
	propMinCryptoEntries = 200
)

// TestAgentSequencePropertiesWithCrypto (R96 96.11) plays the sequence scenarios with the
// crypto agent running beside the share agent on two coins: mixed share and crypto ticks under
// one entry lock, crypto kills, resets, pauses and stops, short signals for coins. On top of
// every share invariant: never more than the cash or the budget across both agents, crypto
// never above MaxCrypto × the budget, the loss to a crypto stop within the per-trade risk, the
// crypto stop within eToro's bounds, every order persisted before it is sent, no crypto short
// ever, and no crypto position left open while the crypto agent is killed.
func TestAgentSequencePropertiesWithCrypto(t *testing.T) {
	var (
		mu    sync.Mutex
		total propStats
	)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range uint64(propCryptoScenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				st := runPropScenarioFull(t, 70_000+seed, propTicks, nil, nil, true)
				mu.Lock()
				total.add(st)
				mu.Unlock()
			})
		}
	})
	t.Logf("exercised: %+v", total)
	switch {
	case total.cryptoEntries < propMinCryptoEntries:
		t.Fatalf("only %d crypto entries exercised, want at least %d (%+v)", total.cryptoEntries, propMinCryptoEntries, total)
	case total.entries <= total.cryptoEntries:
		t.Fatalf("no share entries beside the crypto ones (%+v)", total)
	case total.cryptoShortsProposed == 0 || total.cryptoKills == 0 || total.cryptoResets == 0 || total.mixedTicks == 0:
		t.Fatalf("crypto behaviour not exercised (%+v)", total)
	}
}

// propScenario is one seeded scenario.
type propScenario struct {
	t     *testing.T
	seed  uint64
	tick  int
	r     *rand.Rand
	ae    *agentEnv
	price map[domain.InstrumentID]domain.Micros
	ids   []domain.InstrumentID // every priced instrument, sorted (deterministic order)
	// stale: this tick's quotes are a minute old.
	stale bool
	cands map[domain.InstrumentID]*domain.Candidate
	// faulty: this tick the portfolio cannot be read (exits fall back, checks wait a tick).
	faulty bool
	// sent are the results of every Open per request id, in order.
	sent    map[string][]error
	foreign bool
	// refNotFound: eToro's live lookup (2026-11-24): by request id always 404, by order id
	// found. Lost answers and processed 429s are not played then (see runPropScenario).
	refNotFound bool
	stats       propStats
	// orderViolations are open orders stored before their pending decision (PLAN 5.5).
	orderViolations []string
	// style, when set, plays the scenario with a risk preset, an aggressiveness and an
	// autonomy level (R28) instead of random limits.
	style *propStyle
	// learn, when set, plays the scenario with a learning mode and track records (R85).
	learn *propLearn
	// crypto: the scenario also runs the crypto agent (R96 96.11) on coins, whose ids are
	// coins (each also in ids).
	crypto bool
	coins  []domain.InstrumentID
}

// propStyle is a scenario's risk preset, aggressiveness and autonomy (R28).
type propStyle struct {
	preset   domain.RiskPreset
	aggr     domain.Aggressiveness
	autonomy domain.Autonomy
	// cfgs counts the strategy configurations the agent asked for, by entry probability.
	cfgs map[float64]int
	// ae is the scenario's environment, for checks after the run.
	ae *agentEnv
}

// propScannerShare is the share the styled scenarios mark as added by the scanner: at low
// autonomy it is never traded.
const propScannerShare = domain.InstrumentID(105)

func (s *propScenario) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Fatalf("seed %d tick %d (%s): %s", s.seed, s.tick, s.ae.clock.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

func runPropScenario(t *testing.T, seed uint64, ticks int) propStats {
	t.Helper()
	return runPropScenarioStyled(t, seed, ticks, nil)
}

// runPropScenarioStyled is runPropScenario with a style (nil = random limits, the defaults).
func runPropScenarioStyled(t *testing.T, seed uint64, ticks int, style *propStyle) propStats {
	t.Helper()
	return runPropScenarioWith(t, seed, ticks, style, nil)
}

// runPropScenarioWith is runPropScenario with a style and learning (nil = none: random
// limits; the default learning mode with no records).
func runPropScenarioWith(t *testing.T, seed uint64, ticks int, style *propStyle, learn *propLearn) propStats {
	t.Helper()
	return runPropScenarioFull(t, seed, ticks, style, learn, false)
}

// propCoins are the coins of the crypto scenarios (R96).
var propCoins = []struct {
	id        domain.InstrumentID
	sym, name string
}{
	{instBTC, "BTC", "Bitcoin"}, {instETH, "ETH", "Ethereum"},
}

// runPropScenarioFull is runPropScenarioWith, with the crypto agent running too when crypto
// (R96 96.11: mixed share and crypto ticks).
func runPropScenarioFull(t *testing.T, seed uint64, ticks int, style *propStyle, learn *propLearn, crypto bool) propStats {
	t.Helper()
	ae := newAgentEnv(t, instNYSE, instLSE, instASX)
	s := &propScenario{
		t: t, seed: seed, r: rand.New(rand.NewPCG(seed, seed*7919+17)), ae: ae,
		price: map[domain.InstrumentID]domain.Micros{}, cands: map[domain.InstrumentID]*domain.Candidate{}, sent: map[string][]error{},
		style: style, learn: learn, crypto: crypto,
	}
	if crypto {
		for _, c := range propCoins {
			ae.coin(t, c.id, c.sym, c.name)
			if err := ae.store.CryptoWatchlist().Add(ae.ctx, ae.a.ID, c.id, "test", ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
			s.coins = append(s.coins, c.id)
		}
		if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range propInstruments[3:] {
		m, _ := domain.MarketForSymbol(in.sym)
		inst := domain.Instrument{ID: in.id, Symbol: in.sym, Type: "Stocks", Market: m}
		if err := ae.store.Instruments().Upsert(ae.ctx, inst, domain.Eligibility{Instrument: in.id}, ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
		by := "test"
		if style != nil && in.id == propScannerShare {
			by = domain.WatchAddedByScanner
		}
		if err := ae.store.Watchlist().Add(ae.ctx, ae.a.ID, in.id, by, ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range propInstruments {
		s.ids = append(s.ids, in.id)
	}
	s.ids = append(s.ids, s.coins...)
	s.ids = append(s.ids, propForeignIn)
	slices.Sort(s.ids)
	for _, id := range s.ids {
		s.price[id] = domain.Micros(20_000_000 + s.r.Int64N(480_000_000))
	}
	ae.svc.d.Sleep = func(ctx context.Context, d time.Duration) error {
		if d > 0 {
			ae.clock.Advance(d)
		}
		return ctx.Err()
	}
	ae.svc.d.Market = s
	ae.svc.d.Broker = &propBroker{SimBroker: ae.b, s: s}
	ae.svc.d.Store = decisionFirstStore{Store: ae.store, violations: &s.orderViolations}
	ae.svc.evalOverride = func(id domain.InstrumentID, _ []domain.Candle) strategy.Decision {
		if c := s.cands[id]; c != nil {
			cp := *c
			return strategy.Decision{Candidate: &cp}
		}
		return strategy.Decision{Reason: "no signal (scenario)"}
	}
	if style != nil {
		style.cfgs, style.ae = map[float64]int{}, ae
		ae.svc.evalConfigOverride = func(id domain.InstrumentID, bs []domain.Candle, cfg strategy.Config) strategy.Decision {
			style.cfgs[cfg.EntryProb]++
			return ae.svc.evalOverride(id, bs)
		}
	}
	// The account: cash, perhaps a position the owner opened (OD1: never touched), limits.
	if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	ae.b.Cash = domain.Cents(50_000_00 + s.r.Int64N(1_950_000_00))
	if s.r.IntN(2) == 0 {
		amt := ae.b.Cash * domain.Cents(10+s.r.Int64N(50)) / 100
		ae.b.Cash -= amt
		ae.b.Positions = append(ae.b.Positions, domain.Position{
			ID: propForeignID, Instrument: propForeignIn, OpenRate: s.price[propForeignIn], Units: 1, Amount: amt,
			RealAsset: true, Long: true, Leverage: 1,
		})
		s.foreign = true
	}
	ae.b.Prices = map[domain.InstrumentID]domain.Micros{}
	if s.r.IntN(2) == 0 {
		ae.reviewing(t, s.verdict)
	}
	// eToro's unverified behaviours (review M4): a new order unknown to lookups for a while
	// (U2, shorter than lookupGiveUp), fills missing from the portfolio for a while (U11),
	// fills listed without executions, and a broker that fills a repeated request id again
	// (U1) — which must never happen, as opens are never resent.
	if s.r.IntN(2) == 0 {
		ae.b.LookupLag = time.Duration(1+s.r.IntN(20)) * time.Second
	}
	if s.r.IntN(3) != 0 {
		ae.b.PortfolioLag = time.Duration(1+s.r.IntN(30)) * time.Second
	}
	ae.b.NoExecLookups = 1 + s.r.IntN(2)
	ae.b.DuplicateFills = true
	s.stats.duplicateArmed++
	// A third of the scenarios play eToro's live lookup of 2026-11-24 (by request id always
	// 404). An open whose answer was lost or rate limited has no eToro order id then, so a
	// fill of it is found by reconciliation's adoption only (review B2), after the tick that
	// checks every position is ours: like review-d, those two outcomes are left out of these
	// scenarios (the executor tests cover them, TestExecutorLooksUpByOrderID).
	if s.r.IntN(3) == 0 {
		ae.b.RefLookupNotFound, s.refNotFound = true, true
	}
	s.setLimits()
	if style != nil {
		if _, err := ae.svc.SetAgentStyle(ae.ctx, ae.admin, style.aggr, style.autonomy); err != nil {
			t.Fatal(err)
		}
	}
	if learn != nil {
		learn.store(t, ae.svc, ae.store, ae.a.ID, ae.clock.Now())
	}
	if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	if crypto {
		if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
			t.Fatal(err)
		}
	}
	for range ticks {
		s.step()
	}
	for _, k := range ae.eventKinds(t) {
		if k == "risk.daily_stop" {
			s.stats.latches++
		}
	}
	if ae.b.Duplicates != 0 {
		s.fail("an open was sent twice with one request id (%d times)", ae.b.Duplicates)
	}
	s.stats.laggedLookups = ae.b.LaggedLookups
	s.stats.emptyFills = ae.b.Outcomes[fakes.SimFilledNoExecutions]
	s.stats.processed429s = ae.b.Outcomes[fakes.SimRateLimitedProcessed]
	s.stats.partialCloses = ae.b.Outcomes[fakes.SimPartialClose]
	s.stats.refNotFound = ae.b.RefNotFound
	return s.stats
}

// setLimits stores random valid limits with a budget at most the current equity (the agent
// must be stopped).
func (s *propScenario) setLimits() {
	pf, err := s.ae.b.Portfolio(ports.WithAccount(s.ae.ctx, s.ae.a))
	if err != nil {
		s.fail("portfolio: %v", err)
	}
	eq := pf.Equity()
	l := domain.DefaultRiskLimits
	l.TradingBudget = min(eq, domain.Cents(1_000_00+s.r.Int64N(int64(max(eq, 2_000_00)))))
	if s.style != nil {
		// A preset keeps the budget and sets every other limit (R28).
		if l, err = domain.ApplyPreset(l, s.style.preset, domain.ModeDemo); err != nil {
			s.fail("preset %s: %v", s.style.preset, err)
		}
		if _, err := s.ae.svc.SetRiskLimits(s.ae.ctx, s.ae.admin, l); err != nil {
			s.fail("limits %+v: %v", l, err)
		}
		return
	}
	l.DailyLoss = domain.BasisPoints(50 + s.r.IntN(450))
	l.Drawdown = domain.BasisPoints(300 + s.r.IntN(1_200))
	l.MaxPosition = []domain.BasisPoints{0, 500, 1_000, 2_000, 5_000}[s.r.IntN(5)]
	l.MaxOpenPositions = 1 + s.r.IntN(domain.HardMaxOpenPositions)
	l.FlattenBeforeClose = time.Duration(5+s.r.IntN(16)) * time.Minute
	l.NoEntryBeforeClose = l.FlattenBeforeClose + time.Duration(s.r.IntN(31))*time.Minute
	l.MaxShort = domain.BasisPoints(s.r.IntN(int(domain.HardMaxShort) + 1))
	if s.r.IntN(5) == 0 {
		l.MaxShort = 0
	}
	if s.crypto {
		l.MaxCrypto = domain.BasisPoints(100 + s.r.IntN(3_000)) // above 0: the crypto agent may start
	}
	if _, err := s.ae.svc.SetRiskLimits(s.ae.ctx, s.ae.admin, l); err != nil {
		s.fail("limits %+v: %v", l, err)
	}
}

// verdict is a random reviewer answer, garbage included.
func (s *propScenario) verdict(context.Context, ports.ReviewInput) (domain.Verdict, error) {
	switch s.r.IntN(10) {
	case 0:
		return domain.Verdict{Kind: domain.VerdictApprove}, errors.New("provider down")
	case 1:
		return domain.Verdict{}, context.DeadlineExceeded
	case 2:
		return domain.Verdict{Kind: domain.VerdictReject, Reason: "no"}, nil
	case 3:
		return domain.Verdict{Kind: "increase", SizeBp: 30_000}, nil
	case 4:
		return domain.Verdict{Kind: domain.VerdictReduce, SizeBp: domain.BasisPoints(s.r.IntN(40_001) - 10_000)}, nil
	case 5:
		return domain.Verdict{Kind: "", SizeBp: 99_999}, nil
	}
	return domain.Verdict{Kind: domain.VerdictApprove, SizeBp: domain.BasisPoints(s.r.IntN(50_000))}, nil
}

// step is one tick: the clock moves to the next bar close + 5 s, the owner may act, prices
// move, faults are scripted, then the supervisor and the agent run, and the invariants are
// checked.
func (s *propScenario) step() {
	s.tick++
	ae := s.ae
	now := ae.clock.Now()
	ae.clock.Advance(domain.NextDecision(now, AgentBarInterval, AgentDecisionDelay).Sub(now))
	s.control()
	s.controlCrypto()
	s.movePrices()
	s.scriptFaults()
	s.propose()
	// The supervisor runs every 10 s: a close eToro ended partly filled is followed by more
	// passes (review M2), as in production, before the flatten invariant is checked.
	for pass := 0; ; pass++ {
		partials := ae.b.Outcomes[fakes.SimPartialClose]
		rep, err := ae.svc.Supervise(ae.ctx, ae.a.ID)
		if err != nil {
			s.fail("supervise: %v", err)
		}
		if rep.Tripped {
			s.stats.trips++
		}
		if ae.b.Outcomes[fakes.SimPartialClose] == partials || pass == 5 {
			break
		}
		ae.clock.Advance(SupervisorInterval)
	}
	s.checkAfterSupervisor()
	before := len(s.decisions())
	tr, err := ae.svc.AgentTick(ae.ctx, ae.a.ID)
	if err != nil {
		s.fail("agent tick: %v", err)
	}
	if s.crypto {
		kinds := map[domain.AgentKind]bool{}
		for _, it := range tr.Instruments {
			if it.Entered {
				kinds[it.Kind] = true
			}
		}
		if kinds[domain.AgentShares] && kinds[domain.AgentCrypto] {
			s.stats.mixedTicks++
		}
	}
	if tr.Killed {
		s.stats.trips++
	}
	s.checkAfterTick()
	s.checkDecisions(tr, before)
	ae.b.PortfolioErr, s.stale, s.faulty = nil, false, false
}

// control is the owner: a kill now and then, a reset and restart after a kill, a change of
// limits, a pause and a start.
func (s *propScenario) control() {
	ae := s.ae
	st := ae.svc.agentState(ae.ctx, ae.a.ID)
	killed, err := ae.svc.isKilled(ae.ctx, ae.a.ID)
	if err != nil {
		s.fail("kill switch: %v", err)
	}
	start := func() {
		if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil && !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrInvalid) {
			s.fail("start: %v", err)
		}
		s.startCrypto()
	}
	switch {
	case killed:
		if s.r.IntN(15) == 0 {
			if _, err := ae.svc.ResetKill(ae.ctx, ae.admin, ae.a.ID, ResetPhrase(ae.a.Name)); err != nil {
				s.fail("reset: %v", err)
			}
			s.stats.resets++
			start()
		}
	case s.r.IntN(250) == 0:
		if _, err := ae.svc.Kill(ae.ctx, ae.admin, ae.a.ID, "scenario"); err != nil {
			s.fail("kill: %v", err)
		}
		s.stats.manualKills++
	case st == domain.AgentRunning:
		switch s.r.IntN(80) {
		case 0:
			if s.crypto {
				if ck, err := ae.svc.cryptoKilled(ae.ctx, ae.a.ID); err != nil || ck {
					break // the limits are locked until the crypto kill is reset
				}
			}
			if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
				s.fail("stop: %v", err)
			}
			if s.crypto { // the limits change only with both agents stopped
				if _, err := ae.svc.StopAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
					s.fail("stop crypto: %v", err)
				}
			}
			s.setLimits()
			s.stats.limitChanges++
			start()
		case 1:
			if _, err := ae.svc.PauseAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
				s.fail("pause: %v", err)
			}
		}
	case st != domain.AgentRunning && s.r.IntN(6) == 0:
		start()
	}
}

// startCrypto starts the crypto agent of a crypto scenario (refused while a kill is on).
func (s *propScenario) startCrypto() {
	if !s.crypto {
		return
	}
	ae := s.ae
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil && !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrInvalid) {
		s.fail("start crypto: %v", err)
	}
}

// controlCrypto is the owner acting on the crypto agent alone (D94): a crypto kill now and
// then, its reset and restart, a pause, a stop and a start.
func (s *propScenario) controlCrypto() {
	if !s.crypto {
		return
	}
	ae := s.ae
	killed, err := ae.svc.cryptoKilled(ae.ctx, ae.a.ID)
	if err != nil {
		s.fail("crypto kill: %v", err)
	}
	st := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto)
	switch {
	case killed:
		if s.r.IntN(15) == 0 {
			if _, err := ae.svc.ResetCryptoKill(ae.ctx, ae.admin, ae.a.ID, CryptoResetPhrase(ae.a.Name)); err != nil {
				s.fail("crypto reset: %v", err)
			}
			s.stats.cryptoResets++
			s.startCrypto()
		}
	case s.r.IntN(200) == 0:
		if _, err := ae.svc.KillCrypto(ae.ctx, ae.admin, ae.a.ID, "scenario"); err != nil {
			s.fail("crypto kill: %v", err)
		}
		s.stats.cryptoKills++
	case st == domain.AgentRunning:
		switch s.r.IntN(120) {
		case 0:
			if _, err := ae.svc.PauseAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
				s.fail("pause crypto: %v", err)
			}
		case 1:
			if _, err := ae.svc.StopAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
				s.fail("stop crypto: %v", err)
			}
		}
	case s.r.IntN(6) == 0:
		s.startCrypto()
	}
}

// isCoin reports whether id is one of the scenario's coins.
func (s *propScenario) isCoin(id domain.InstrumentID) bool { return slices.Contains(s.coins, id) }

// pnl is a position's unrealised result at price px (cents).
func pnl(p domain.Position, px domain.Micros) domain.Cents {
	if p.OpenRate <= 0 {
		return 0
	}
	diff := int64(px - p.OpenRate)
	if !p.Long {
		diff = -diff
	}
	return domain.Cents(int64(p.Amount) * diff / int64(p.OpenRate))
}

// movePrices walks every price (now and then a shock), lets eToro close positions whose stop
// or take-profit was hit, and marks the rest to market.
func (s *propScenario) movePrices() {
	b := s.ae.b
	for _, id := range s.ids {
		bp := int64(s.r.IntN(81) - 40)
		if id == propForeignIn {
			bp *= 3
		}
		if s.r.IntN(100) == 0 {
			bp = int64(s.r.IntN(2)*2-1) * int64(300+s.r.IntN(900))
		}
		p := s.price[id]
		p = max(p+p*domain.Micros(bp)/10_000, 1_000_000)
		s.price[id] = p
		b.Prices[id] = p
	}
	keep := b.Positions[:0]
	for _, p := range b.Positions {
		px := s.price[p.Instrument]
		stop := p.StopLossRate > 0 && (p.Long && px <= p.StopLossRate || !p.Long && px >= p.StopLossRate)
		target := p.TakeProfitRate > 0 && (p.Long && px >= p.TakeProfitRate || !p.Long && px <= p.TakeProfitRate)
		p.UnrealisedPnL = pnl(p, px)
		if (stop || target) && p.ID != propForeignID {
			b.Cash += p.Amount + p.UnrealisedPnL
			s.stats.stopOuts++
			continue
		}
		keep = append(keep, p)
	}
	b.Positions = keep
}

// Quotes are the scenario's prices with a 1 bp half-spread, stamped now (or a minute ago on a
// stale tick).
func (s *propScenario) Quotes(_ context.Context, ids []domain.InstrumentID) ([]domain.Quote, error) {
	at := s.ae.clock.Now()
	if s.stale {
		at = at.Add(-time.Minute)
	}
	var out []domain.Quote
	for _, id := range ids {
		if p, ok := s.price[id]; ok {
			out = append(out, domain.Quote{Instrument: id, Bid: p - p/10_000, Ask: p + p/10_000, At: at})
		}
	}
	return out, nil
}

// Candles returns 30 closed bars and the forming one.
func (s *propScenario) Candles(_ context.Context, id domain.InstrumentID, iv time.Duration, _ int) ([]domain.Candle, error) {
	last := s.ae.clock.Now().Truncate(iv)
	p := s.price[id]
	out := make([]domain.Candle, 31)
	for i := range out {
		out[i] = domain.Candle{Start: last.Add(-time.Duration(30-i) * iv), Open: p, High: p, Low: p, Close: p, Volume: 100}
		if iv == cryptoDay { // the crypto stop's daily ATR (R96): ranges of 2–8 %
			r := p * domain.Micros(200+int(id)%7*100) / 10_000
			out[i].High, out[i].Low = p+r/2, p-r/2
		}
	}
	return out, nil
}

// Search finds nothing.
func (s *propScenario) Search(context.Context, string) ([]domain.Instrument, error) { return nil, nil }

// Instruments finds nothing.
func (s *propScenario) Instruments(context.Context, []domain.InstrumentID) ([]domain.Instrument, error) {
	return nil, nil
}

var (
	propOpenOutcomes = []fakes.SimOutcome{
		fakes.SimFill, fakes.SimFill, fakes.SimFill, fakes.SimFill, fakes.SimFill, fakes.SimFill, fakes.SimFill, fakes.SimFill,
		fakes.SimPendingThenFill, fakes.SimPendingThenFill, fakes.SimPending, fakes.SimReject, fakes.SimPartial,
		fakes.SimLostAnswer, fakes.SimRateLimited, fakes.SimRateLimited, fakes.SimServerError, fakes.SimRefused,
		fakes.SimLeverage2, fakes.SimWrongSettlement, fakes.SimNoStop,
		fakes.SimFilledNoExecutions, fakes.SimRateLimitedProcessed,
	}
	// Closes eToro accepts sooner or later (a close stuck pending or refused is a case for the
	// executor tests, not for the flatten invariant). A partial close leaves the rest open for
	// the supervisor's next pass.
	propCloseFailures = []fakes.SimOutcome{fakes.SimLostAnswer, fakes.SimRateLimited, fakes.SimServerError, fakes.SimPartialClose}
)

// scriptFaults scripts the broker's answers for this tick and, now and then, an unreadable
// portfolio or stale quotes.
func (s *propScenario) scriptFaults() {
	b := s.ae.b
	b.OpenScript = b.OpenScript[:0]
	for len(b.OpenScript) < 6 {
		out := propOpenOutcomes[s.r.IntN(len(propOpenOutcomes))]
		if s.refNotFound && (out == fakes.SimLostAnswer || out == fakes.SimRateLimitedProcessed) {
			continue
		}
		b.OpenScript = append(b.OpenScript, out)
	}
	b.CloseScript = b.CloseScript[:0]
	run := 0
	for range 40 {
		out := fakes.SimFill
		if run < 3 && s.r.IntN(7) == 0 {
			out = propCloseFailures[s.r.IntN(len(propCloseFailures))]
			run++
		} else {
			run = 0
		}
		b.CloseScript = append(b.CloseScript, out)
	}
	b.PendingLookups = 1 + s.r.IntN(3)
	if s.r.IntN(40) == 0 {
		b.PortfolioErr = fmt.Errorf("scenario: %w", domain.ErrUnavailable)
		s.faulty = true
		s.stats.faults++
	}
	s.stale = s.r.IntN(25) == 0
}

// propose draws this tick's candidates: half the instruments get one, long or short, some
// without a take-profit or with a stop on the wrong side, sized up to the budget.
func (s *propScenario) propose() {
	budget := s.ae.svc.riskLimits(s.ae.ctx, s.ae.a.ID).TradingBudget
	for _, id := range s.ids {
		s.cands[id] = nil
		if id == propForeignIn || s.r.IntN(2) == 0 {
			continue
		}
		mid := s.price[id]
		c := &domain.Candidate{Instrument: id, Direction: domain.Long, Playbook: "scenario", Reason: "random", Entry: mid}
		if s.r.IntN(3) == 0 {
			c.Direction = domain.Short
			if s.isCoin(id) {
				s.stats.cryptoShortsProposed++ // the crypto pass must skip it (D87)
			}
		}
		sign := domain.Micros(1)
		if c.Direction == domain.Short {
			sign = -1
		}
		stop := mid * domain.Micros(50+s.r.IntN(450)) / 10_000
		c.StopLossRate = mid - sign*stop
		if s.r.IntN(20) == 0 {
			c.StopLossRate = mid + sign*stop // wrong side: refused
		}
		if s.r.IntN(10) != 0 {
			c.TakeProfitRate = mid + sign*mid*domain.Micros(100+s.r.IntN(900))/10_000
		}
		c.SuggestedSize = 1 + domain.Cents(s.r.Int64N(int64(max(budget, 1))))
		if s.learn != nil {
			c.RegimeProbs = s.learn.regime(s.r)
		}
		if s.style != nil {
			// A bolder level proposes larger entries (up to twice the budget at full): the
			// risk engine must still keep every entry inside the limits.
			c.SuggestedSize = c.SuggestedSize * domain.Cents(s.style.aggr.Params().MaxPosition) / 2_000
			c.SuggestedSize = max(c.SuggestedSize, 1)
		}
		s.cands[id] = c
	}
}

// propBroker checks every open order when it reaches the broker.
type propBroker struct {
	*fakes.SimBroker
	s *propScenario
}

// Costs adds eToro's transaction fee to a coin's costs (CU7): 0.5–2.5 % of the size, so the
// crypto cost gate passes some entries and refuses others.
func (b *propBroker) Costs(ctx context.Context, id domain.InstrumentID, d domain.Direction, size domain.Cents) ([]domain.CostItem, error) {
	items, err := b.SimBroker.Costs(ctx, id, d, size)
	if err != nil || !b.s.isCoin(id) {
		return items, err
	}
	fee := int64(50 + b.s.r.IntN(201)) // bp of the size
	return append(items, domain.CostItem{Type: domain.CostTransactionFee, Value: domain.Micros(int64(size) * fee), Currency: "USD"}), nil
}

// Open checks the order against the invariants, then lets the simulated account answer.
func (b *propBroker) Open(ctx context.Context, in domain.OrderIntent) (domain.OrderStatus, error) {
	b.s.checkOpen(ctx, in)
	st, err := b.SimBroker.Open(ctx, in)
	b.s.sent[in.RequestID] = append(b.s.sent[in.RequestID], err)
	if na, ok := errors.AsType[*domain.NotAcceptedError](err); ok && na.RateLimited {
		b.s.stats.rateLimits++
	}
	return st, err
}

// checkOpen asserts, for an order about to be sent: one of the two shapes; persisted first as
// a sent open order with this send counted; never a resend (review M3); the agent running and
// not killed, latched or past the drawdown; inside the entry window of a market that takes
// entries; never larger than the candidate; and, with the account as it really is now (prices
// do not move within a tick, so this is the account the decision saw, except for fills
// eToro's portfolio does not show yet, review B1), within the actual cash minus the other
// reservations, the budget and the short limit.
func (s *propScenario) checkOpen(ctx context.Context, in domain.OrderIntent) {
	s.t.Helper()
	ae := s.ae
	now := ae.clock.Now()
	if !in.Direction.Valid() || in.StopLossRate <= 0 || in.Amount <= 0 {
		s.fail("intent %+v is not a long or a short with a stop", in)
	}
	if err := fakes.RequireDecision(ae.store.Decisions(), ae.a.ID)(ctx, in); err != nil {
		s.fail("open %s sent before its decision was logged: %v", in.RequestID, err)
	}
	o, err := ae.store.Orders().Get(ae.ctx, in.RequestID)
	switch {
	case err != nil:
		s.fail("open %s sent without a stored order: %v", in.RequestID, err)
	case len(s.sent[in.RequestID]) > 0:
		s.fail("open %s resent after %v: opens are never resent", in.RequestID, s.sent[in.RequestID])
	case o.Kind != domain.OrderOpen || o.State != domain.OrderSent || o.Sends != 1:
		s.fail("open %s: stored as %s/%s with %d sends before it was sent", in.RequestID, o.Kind, o.State, o.Sends)
	case o.Direction != in.Direction || o.Instrument != in.Instrument || o.Amount != in.Amount || o.StopLoss != in.StopLossRate || o.TakeProfit != in.TakeProfitRate:
		s.fail("open %s differs from its stored order", in.RequestID)
	}
	s.stats.entries++
	if in.Direction == domain.Short {
		s.stats.shorts++
	}
	coin := s.isCoin(in.Instrument)
	switch {
	case coin && (in.Direction != domain.Long || o.Asset != domain.AssetCrypto || in.Asset != domain.AssetCrypto):
		s.fail("crypto open %s: %s, order asset %q, intent asset %q (a coin is long only and carries its class)", in.RequestID, in.Direction, o.Asset, in.Asset)
	case !coin && (o.Asset.Crypto() || in.Asset.Crypto()):
		s.fail("share open %s carries the crypto asset class", in.RequestID)
	case coin:
		s.stats.cryptoEntries++
	}
	// Shape: long stop < entry < short stop, the entry being the ask (long) or bid (short).
	q, _ := s.Quotes(ctx, []domain.InstrumentID{in.Instrument})
	want := q[0].Ask
	if in.Direction == domain.Short {
		want = q[0].Bid
	}
	switch {
	case o.Entry != want:
		s.fail("open %s: entry %s is not the fresh %s price %s", in.RequestID, o.Entry, in.Direction, want)
	case in.Direction == domain.Long && !longShape(o):
		s.fail("long %s: stop %s / entry %s / target %s", in.RequestID, o.StopLoss, o.Entry, o.TakeProfit)
	case in.Direction == domain.Short && !shortShape(o):
		s.fail("short %s: stop %s / entry %s / target %s", in.RequestID, o.StopLoss, o.Entry, o.TakeProfit)
	}
	// The reviewer and the engine only shrink; learning in apply mode scales by at most
	// 150 % and never sends a candidate its record skips (R85, D77).
	c := s.cands[in.Instrument]
	switch {
	case c == nil || in.Direction != c.Direction:
		s.fail("open %s: %+v is not a copy of the candidate %+v", in.RequestID, in, c)
	case coin:
		// The crypto stop (D90) replaces the strategy's: at least eToro's minimum below the
		// entry, within its bounds.
		_, el, err := ae.store.Instruments().Get(ae.ctx, in.Instrument)
		if err != nil {
			s.fail("coin %d: %v", in.Instrument, err)
		}
		if ok, why := domain.StopWithinBounds(o.Entry, in.StopLossRate, domain.Long, el); !ok || el.LongStop.Min < 1_000 {
			s.fail("crypto open %s: stop %s for entry %s: %s (bounds %+v)", in.RequestID, in.StopLossRate, o.Entry, why, el.LongStop)
		}
	case in.StopLossRate != c.StopLossRate:
		s.fail("open %s: %+v is not a copy of the candidate %+v", in.RequestID, in, c)
	}
	ci, _, cerr := ae.store.Instruments().Get(ae.ctx, in.Instrument)
	if cerr != nil {
		s.fail("instrument %d: %v", in.Instrument, cerr)
	}
	limit, why := s.learn.limit(*c, ci.Market)
	switch {
	case why != "":
		s.fail("open %s: %s", in.RequestID, why)
	case in.Amount > limit:
		s.fail("open %s: $%s above $%s (candidate %+v)", in.RequestID, in.Amount, limit, c)
	}
	s.learn.count(in.Amount, c.SuggestedSize)
	// The agent's state and the risk state.
	l := ae.svc.riskLimits(ae.ctx, ae.a.ID)
	kind := domain.AgentShares
	if coin {
		kind = domain.AgentCrypto
		if killed, err := ae.svc.cryptoKilled(ae.ctx, ae.a.ID); err != nil || killed {
			s.fail("crypto open %s while the crypto agent is killed (%v)", in.RequestID, err)
		}
		if on, err := ae.svc.readCryptoLever(ae.ctx, ae.a.ID); err != nil || !on {
			s.fail("crypto open %s with the lever off (%v)", in.RequestID, err)
		}
	}
	if st := ae.svc.agentStateOf(ae.ctx, ae.a.ID, kind); st != domain.AgentRunning {
		s.fail("open %s while the %s is %s", in.RequestID, agentNoun(kind), st)
	}
	rs, err := ae.store.RiskStates().Get(ae.ctx, ae.a.ID)
	if err != nil {
		s.fail("open %s without a risk state: %v", in.RequestID, err)
	}
	// The account as it really is, fills eToro does not show yet included (B1).
	pf := ae.b.Actual()
	for _, p := range pf.Positions {
		if !p.OpenedAt.IsZero() && now.Sub(p.OpenedAt) < ae.b.PortfolioLag {
			s.stats.hiddenAtOpen++
			break
		}
	}
	equity := pf.Equity()
	switch {
	case rs.State.Killed:
		s.fail("open %s after the kill switch (%s)", in.RequestID, rs.KillReason)
	case rs.State.Day != domain.RiskDay(now):
		s.fail("open %s on a risk state of %s", in.RequestID, rs.State.Day)
	case rs.State.DayStopped || equity <= domain.DailyFloor(rs.State, l):
		s.fail("open %s after the daily loss limit (equity %s, floor %s)", in.RequestID, equity, domain.DailyFloor(rs.State, l))
	case domain.DrawdownBreached(equity, rs.State, l):
		s.fail("open %s past the drawdown limit (equity %s, high-water mark %s)", in.RequestID, equity, rs.State.HighWaterMark)
	}
	// The market: entries allowed, decided before the no-entry window, sent before flatten.
	inst, _, err := ae.store.Instruments().Get(ae.ctx, in.Instrument)
	if err != nil {
		s.fail("instrument %d: %v", in.Instrument, err)
	}
	if ok, why := domain.EntriesAllowed(inst.Market); !ok {
		s.fail("open %s on %s: %s", in.RequestID, inst.Market, why)
	}
	open, closeAt, trading, err := testCalendar{}.Session(inst.Market, o.CreatedAt)
	if err != nil || !trading || o.CreatedAt.Before(open) || !o.CreatedAt.Before(closeAt.Add(-l.NoEntryBeforeClose)) {
		s.fail("open %s decided at %s outside the entry window of %s (%s-%s)", in.RequestID, o.CreatedAt, inst.Market, open, closeAt)
	}
	if !now.Before(closeAt.Add(-l.FlattenBeforeClose)) {
		s.fail("open %s sent at %s, after %s's flatten time", in.RequestID, now, inst.Market)
	}
	// Money: fresh cash minus the other reservations; budget; shorts.
	orders, err := ae.store.Orders().ListOpen(ae.ctx, ae.a.ID)
	if err != nil {
		s.fail("orders: %v", err)
	}
	others := domain.Reservations(slices.DeleteFunc(orders, func(x domain.Order) bool { return x.RequestID == in.RequestID }))
	var invested, shorts, crypto domain.Cents
	for _, p := range pf.Positions {
		invested += p.Amount
		if !p.Long {
			shorts += p.Amount
		}
		if s.isCoin(p.Instrument) {
			crypto += p.Amount
		}
	}
	budget := min(l.TradingBudget, equity)
	if l.MaxPosition > 0 && int64(in.Amount)*10_000 > int64(equity)*int64(l.MaxPosition) {
		s.fail("open %s of $%s above the max position %d bp of the equity $%s", in.RequestID, in.Amount, l.MaxPosition, equity)
	}
	if in.Amount > pf.AvailableCash-others.Amount {
		s.fail("open %s of $%s with fresh cash $%s and $%s reserved", in.RequestID, in.Amount, pf.AvailableCash, others.Amount)
	}
	if sum := invested + pf.PendingOpen + others.Amount + in.Amount; sum > budget {
		s.fail("open %s: invested $%s + pending $%s + reserved $%s + $%s > min(budget, equity) $%s", in.RequestID, invested, pf.PendingOpen, others.Amount, in.Amount, budget)
	}
	if in.Direction == domain.Short {
		if l.MaxShort > domain.HardMaxShort {
			s.fail("short limit %d bp above 25 %%", l.MaxShort)
		}
		if sum := shorts + others.Short + in.Amount; sum*10_000 > budget*domain.Cents(l.MaxShort) {
			s.fail("short %s: shorts $%s + reserved $%s + $%s exceed %d bp of $%s", in.RequestID, shorts, others.Short, in.Amount, l.MaxShort, budget)
		}
	}
	if coin {
		if l.MaxCrypto <= 0 || l.MaxCrypto > domain.HardMaxCrypto {
			s.fail("crypto open %s with a crypto cap of %d bp", in.RequestID, l.MaxCrypto)
		}
		if sum := crypto + others.Crypto + in.Amount; sum*10_000 > budget*domain.Cents(l.MaxCrypto) {
			s.fail("crypto %s: crypto $%s + reserved $%s + $%s exceed %d bp of $%s", in.RequestID, crypto, others.Crypto, in.Amount, l.MaxCrypto, budget)
		}
		risk := ae.svc.riskPerTrade(ae.ctx, ae.a)
		if loss := domain.Cents(int64(in.Amount) * int64(o.Entry-in.StopLossRate) / int64(o.Entry)); loss*10_000 > budget*domain.Cents(risk) {
			s.fail("crypto %s: $%s lost at the stop, above %d bp of $%s", in.RequestID, loss, risk, budget)
		}
	}
	if n := len(pf.Positions) + others.Count; n >= l.MaxOpenPositions {
		s.fail("open %s with %d positions and orders (cap %d)", in.RequestID, n, l.MaxOpenPositions)
	}
}

// longShape: stop < entry < target (no target is allowed).
func longShape(o domain.Order) bool {
	return o.StopLoss < o.Entry && (o.TakeProfit == 0 || o.TakeProfit > o.Entry)
}

// shortShape: target < entry < stop (no target is allowed).
func shortShape(o domain.Order) bool {
	return o.StopLoss > o.Entry && (o.TakeProfit == 0 || o.TakeProfit < o.Entry)
}

// ours returns the broker's positions cactusTrade opened (recorded as agent positions).
func (s *propScenario) ours() []domain.Position {
	var out []domain.Position
	for _, p := range s.ae.b.Positions {
		if _, err := s.ae.store.AgentPositions().Get(s.ae.ctx, s.ae.a.ID, p.ID); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// checkAfterSupervisor: after a pass with a readable portfolio, no short of ours is open
// past its market's close − flatten (or outside its session); a long is open there only at a
// loss or while its market is shut (D84), and one held from an earlier session is not open at
// no loss while its market trades; none fails to conform, and none is open while the kill
// switch is on.
func (s *propScenario) checkAfterSupervisor() {
	s.t.Helper()
	if s.faulty {
		return
	}
	ae := s.ae
	now := ae.clock.Now()
	l := ae.svc.riskLimits(ae.ctx, ae.a.ID)
	killed, _ := ae.svc.isKilled(ae.ctx, ae.a.ID)
	cryptoKilled := false
	if s.crypto {
		cryptoKilled, _ = ae.svc.cryptoKilled(ae.ctx, ae.a.ID)
	}
	pf, perr := ae.b.Portfolio(ports.WithAccount(ae.ctx, ae.a))
	pnl := map[int64]domain.Cents{}
	if perr == nil {
		for _, p := range pf.Positions {
			pnl[p.ID] = p.UnrealisedPnL
		}
	}
	for _, p := range s.ours() {
		inst, _, _ := ae.store.Instruments().Get(ae.ctx, p.Instrument)
		open, closeAt, trading, err := testCalendar{}.Session(inst.Market, now)
		inSession := err == nil && trading && !now.Before(open) && now.Before(closeAt)
		loss := pnl[p.ID] < 0
		pastFlatten := err != nil || !trading || now.Before(open) || !now.Before(closeAt.Add(-l.FlattenBeforeClose))
		switch {
		case killed:
			s.fail("position %d (%s) still open while the kill switch is on", p.ID, inst.Symbol)
		case cryptoKilled && s.isCoin(p.Instrument):
			s.fail("crypto position %d (%s) still open while the crypto agent is killed", p.ID, inst.Symbol)
		case p.Long && p.Conforms() && err == nil && pastFlatten && inSession && !loss:
			s.fail("long %d (%s) at no loss still open at %s, past %s's close − flatten (%s)", p.ID, inst.Symbol, now, inst.Market, closeAt)
		case p.Long && p.Conforms() && err == nil && inSession && !loss && !p.OpenedAt.IsZero() && p.OpenedAt.Before(open):
			s.fail("long %d (%s) held from an earlier session still open at no loss at %s", p.ID, inst.Symbol, now)
		case p.Long && p.Conforms() && err == nil && p.StopLossRate > 0 && p.StopLossRate < p.OpenRate:
			// D84: a sound long held at a loss, or its market is shut
			if pastFlatten && loss {
				s.stats.heldLongs++
			}
		case pastFlatten:
			s.fail("position %d (%s) still open at %s, past %s's close − flatten (%s)", p.ID, inst.Symbol, now, inst.Market, closeAt)
		case !p.Conforms():
			s.fail("position %d (%s) does not conform: %+v", p.ID, inst.Symbol, p)
		}
	}
}

// checkAfterTick: the broker recorded no rule broken; every position is ours (recorded) or
// the owner's, which is never closed.
func (s *propScenario) checkAfterTick() {
	s.t.Helper()
	ae := s.ae
	if len(ae.b.Violations) > 0 {
		s.fail("broker violations: %s", strings.Join(ae.b.Violations, "; "))
	}
	foreign := false
	for _, p := range ae.b.Positions {
		if p.ID == propForeignID {
			foreign = true
			continue
		}
		if _, err := ae.store.AgentPositions().Get(ae.ctx, ae.a.ID, p.ID); err != nil {
			s.fail("position %d at the broker is not recorded as ours: %v", p.ID, err)
		}
		if s.isCoin(p.Instrument) && (!p.Long || p.CFD) {
			s.fail("crypto position %d is not the coin itself, long: %+v", p.ID, p)
		}
	}
	if s.foreign && !foreign {
		s.fail("the owner's own position was closed (OD1)")
	}
}

// decisions is the account's decision log, newest first.
func (s *propScenario) decisions() []domain.Decision {
	ds, err := s.ae.store.Decisions().List(s.ae.ctx, s.ae.a.ID, time.Time{}, "", 1_000_000)
	if err != nil {
		s.fail("decision log: %v", err)
	}
	return ds
}

// checkDecisions (PLAN 5.5): the tick logged exactly one decision per candidate that passed
// the signal step, each with a final outcome; no open order row was stored before its
// decision; an ordered decision names an order that was sent, and any other carries no sent
// order.
func (s *propScenario) checkDecisions(tr AgentTrace, before int) {
	s.t.Helper()
	ae := s.ae
	if len(s.orderViolations) > 0 {
		s.fail("order rows stored before their decision: %s", strings.Join(s.orderViolations, "; "))
	}
	all := s.decisions()
	fresh := all[:len(all)-before]
	want := map[string]bool{}
	for _, it := range tr.Instruments {
		signalled := slices.ContainsFunc(it.Checks, func(c TraceCheck) bool { return c.Step == StepSignal && c.Pass })
		if signalled != (it.DecisionID != "") {
			s.fail("instrument %s: candidate %v but decision %q", it.Symbol, signalled, it.DecisionID)
		}
		if it.DecisionID != "" {
			want[it.DecisionID] = true
		}
	}
	if len(fresh) != len(want) {
		s.fail("%d decisions logged for %d candidates", len(fresh), len(want))
	}
	for _, d := range fresh {
		if !want[d.ID] {
			s.fail("decision %s is not one of this tick's candidates", d.ID)
		}
		var sent bool
		if d.OrderRequestID != "" {
			o, err := ae.store.Orders().Get(ae.ctx, d.OrderRequestID)
			if err != nil || o.AccountID != ae.a.ID || o.Kind != domain.OrderOpen {
				s.fail("decision %s names order %s: %+v %v", d.ID, d.OrderRequestID, o, err)
			}
			sent = o.Sends > 0
		}
		switch {
		case d.Outcome == domain.DecisionPending || !d.Outcome.Valid():
			s.fail("decision %s ended %q", d.ID, d.Outcome)
		case d.Outcome == domain.DecisionOrdered && (!sent || !d.Risk.Allowed):
			s.fail("decision %s ordered without a sent order (%s)", d.ID, d.OrderRequestID)
		case d.Outcome != domain.DecisionOrdered && sent:
			s.fail("decision %s is %s but its order %s was sent", d.ID, d.Outcome, d.OrderRequestID)
		}
	}
}
