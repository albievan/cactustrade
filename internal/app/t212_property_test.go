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

// The Trading 212 sequence property test (PLAN R45.7): seeded random scenarios in which the
// supervisor and the agent run tick by tick against the simulated Trading 212 practice
// account, with random prices, fills, rejections, lost answers, 429s, stops firing, fills far
// from the eToro quote, LLM verdicts (garbage included), limits, kills and resets. Every order
// is checked when it reaches Trading 212, and the account after every tick.

const (
	t212PropScenarios  = 300
	t212PropTicks      = 200
	t212PropMinEntries = 300
)

type t212PropStats struct {
	entries, stopFailures, nonConforming, lost, stopHits, kills, trips, resets, partials int
	// ownerBuys: the owner bought shares of a ticker cactusTrade holds; partialSales: a sale
	// of ours filled only in part (D44: the next one never reaches the owner's shares).
	ownerBuys, partialSales int
	// ownerResolves: the owner resolved a stop or a sale of ours Trading 212 never listed as
	// not placed (re-review 2026-11-28: never abandoned without an answer).
	ownerResolves int
	// lagged: a filled order Trading 212 did not list in its history yet (T4, T5b; re-review
	// 2026-11-28: never taken for gone meanwhile).
	lagged int
}

func (p *t212PropStats) add(o t212PropStats) {
	p.entries += o.entries
	p.stopFailures += o.stopFailures
	p.nonConforming += o.nonConforming
	p.lost += o.lost
	p.stopHits += o.stopHits
	p.kills += o.kills
	p.trips += o.trips
	p.resets += o.resets
	p.partials += o.partials
	p.ownerBuys += o.ownerBuys
	p.partialSales += o.partialSales
	p.ownerResolves += o.ownerResolves
	p.lagged += o.lagged
}

func (p t212PropStats) unexercised() []string {
	var out []string
	for name, n := range map[string]int{
		"stop failures": p.stopFailures, "non-conforming fills": p.nonConforming, "lost answers": p.lost, "stops fired": p.stopHits,
		"kills": p.kills, "drawdown trips": p.trips, "resets": p.resets, "partial fills": p.partials,
		"owner buys in our tickers": p.ownerBuys, "partly filled sales": p.partialSales, "owner resolutions": p.ownerResolves,
		"history lag": p.lagged,
	} {
		if n == 0 {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func TestT212SequenceProperties(t *testing.T) {
	var (
		mu    sync.Mutex
		total t212PropStats
	)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range uint64(t212PropScenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				st := runT212Scenario(t, seed, t212PropTicks)
				mu.Lock()
				total.add(st)
				mu.Unlock()
			})
		}
	})
	t.Logf("exercised: %+v", total)
	switch missing := total.unexercised(); {
	case total.entries < t212PropMinEntries:
		t.Fatalf("only %d entries exercised, want at least %d", total.entries, t212PropMinEntries)
	case len(missing) > 0:
		t.Fatalf("never exercised: %s (%+v)", strings.Join(missing, ", "), total)
	}
}

// t212Scenario is one seeded scenario.
type t212Scenario struct {
	t      *testing.T
	seed   uint64
	tick   int
	r      *rand.Rand
	ag     *t212Agent
	ids    []domain.InstrumentID
	tick2  map[domain.InstrumentID]string // eToro instrument → Trading 212 ticker
	price  map[domain.InstrumentID]domain.Micros
	cands  map[domain.InstrumentID]*domain.Candidate
	stats  t212PropStats
	limits domain.RiskLimits
	// owner is what the owner bought by hand of tickers cactusTrade holds (never sold by
	// cactusTrade, D44); ownerCost its cost.
	owner     map[string]domain.Micros
	ownerCost map[string]domain.Cents
	// learn, when set, plays the scenario with a learning mode and track records (R85).
	learn *propLearn
}

func (s *t212Scenario) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Fatalf("seed %d tick %d (%s): %s", s.seed, s.tick, s.ag.clock.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

func runT212Scenario(t *testing.T, seed uint64, ticks int) t212PropStats {
	t.Helper()
	return runT212ScenarioWith(t, seed, ticks, nil)
}

// runT212ScenarioWith is runT212Scenario with learning (nil = the default mode, no records).
func runT212ScenarioWith(t *testing.T, seed uint64, ticks int, learn *propLearn) t212PropStats {
	t.Helper()
	ag := newT212Agent(t)
	// The scenarios pin the flat-at-close rule: the lever on "close it anyway" (D85). Holding
	// at a loss (D84, R94) is pinned by TestT212HoldsLosingLongs.
	if _, err := ag.svc.SetLongExits(ag.ctx, ag.owner, true); err != nil {
		t.Fatal(err)
	}
	s := &t212Scenario{
		t: t, seed: seed, r: rand.New(rand.NewPCG(seed, seed*104_729+3)), ag: ag,
		tick2: map[domain.InstrumentID]string{1: barc}, price: map[domain.InstrumentID]domain.Micros{}, cands: map[domain.InstrumentID]*domain.Candidate{},
		owner: map[string]domain.Micros{}, ownerCost: map[string]domain.Cents{}, learn: learn,
	}
	ag.addShares(t, 3)
	s.ids = []domain.InstrumentID{1, 100, 101, 102}
	for i, id := range s.ids[1:] {
		s.tick2[id] = "S" + string(rune('A'+i)) + "l_EQ"
	}
	for _, id := range s.ids {
		s.price[id] = domain.Micros(50_000_000 + s.r.Int64N(900_000_000))
	}
	if _, err := ag.svc.StopAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
		t.Fatal(err)
	}
	ag.sim.Cash = domain.Cents(200_000 + s.r.Int64N(5_000_000))
	// The owner's own shares (never touched): their price swings, now and then a crash that
	// takes the account past its drawdown limit.
	own := domain.Micros(100_000_000 + s.r.Int64N(2_000_000_000))
	ag.sim.Prices["OWNl_EQ"] = own
	ag.sim.Held["OWNl_EQ"] = domain.T212Position{Ticker: "OWNl_EQ", Quantity: 1_000_000_000, QuantityAvailable: 1_000_000_000, Cost: domain.Cents(int64(own) / 1_000)}
	if err := ag.svc.ShareAccount(ag.ctx, ag.owner, ag.a.ID, "admin", domain.AccessTrade); err != nil {
		t.Fatal(err)
	}
	if s.r.IntN(2) == 0 {
		r := &agentReviewer{answer: s.verdict}
		ag.svc.d.LLM = r
		pr, err := ag.svc.SaveLLMProfile(ag.ctx, ag.admin, domain.LLMProfile{Name: "Desk", LLMConfig: domain.LLMConfig{Provider: "openai", Model: "gpt"}}, sp("k"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ag.svc.SetLLMSettings(ag.ctx, ag.admin, domain.LLMSettings{Enabled: true, Active: pr.ID}); err != nil {
			t.Fatal(err)
		}
	}
	ag.svc.d.Sleep = func(ctx context.Context, d time.Duration) error {
		if d > 0 {
			ag.clock.Advance(d)
		}
		return ctx.Err()
	}
	ag.svc.evalOverride = func(id domain.InstrumentID, _ []domain.Candle) strategy.Decision {
		if c := s.cands[id]; c != nil {
			cp := *c
			return strategy.Decision{Candidate: &cp}
		}
		return strategy.Decision{Reason: "no signal (scenario)"}
	}
	ag.sim.OnPlace = s.checkPlace
	// Half the scenarios: Trading 212 lists a filled order in its history only 5-25 s after
	// its fill (a stop that fired, a sale, a buy), so for a while it is listed nowhere.
	var lag *t212HistoryLag
	if s.r.IntN(2) == 0 {
		lag = &t212HistoryLag{T212Broker: ag.sim, now: ag.clock.Now, lag: time.Duration(5+s.r.IntN(21)) * time.Second}
		ag.svc.d.T212 = lag
	}
	s.setLimits()
	if learn != nil {
		learn.store(t, ag.svc, ag.store, ag.a.ID, ag.clock.Now())
	}
	if _, err := ag.svc.StartAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
		t.Fatal(err)
	}
	for range ticks {
		s.step()
	}
	if lag != nil {
		s.stats.lagged = lag.hidden
	}
	s.stats.partials = ag.sim.Outcomes[fakes.T212PartialFill]
	s.stats.lost = ag.sim.Outcomes[fakes.T212LostApplied] + ag.sim.Outcomes[fakes.T212LostNotApplied] + ag.sim.Outcomes[fakes.T212RateLimited]
	for _, k := range ag.events(t) {
		switch k {
		case "order.stop_failed":
			s.stats.stopFailures++
		case "order.nonconforming":
			s.stats.nonConforming++
		case "position.stop_hit":
			s.stats.stopHits++
		case "order.partial_close":
			s.stats.partialSales++
		}
	}
	return s.stats
}

// t212HistoryLag is Trading 212 listing a filled order in its history only lag after its
// last fill (T4, T5b unverified): until then it is listed nowhere.
type t212HistoryLag struct {
	ports.T212Broker
	now    func() time.Time
	lag    time.Duration
	mu     sync.Mutex
	hidden int
}

func (h *t212HistoryLag) History(ctx context.Context, ticker, cursor string) (domain.T212HistoryPage, error) {
	hp, err := h.T212Broker.History(ctx, ticker, cursor)
	if err != nil {
		return hp, err
	}
	now := h.now()
	n := len(hp.Orders)
	hp.Orders = slices.DeleteFunc(hp.Orders, func(o domain.BrokerOrder) bool { return o.FilledQuantity > 0 && now.Sub(o.FilledAt) < h.lag })
	h.mu.Lock()
	h.hidden += n - len(hp.Orders)
	h.mu.Unlock()
	return hp, nil
}

// addShares adds n more LSE shares (eToro 100…, tickers SAl_EQ …) to the catalogue, the
// watchlist and the confirmed matches.
func (ag *t212Agent) addShares(t *testing.T, n int) {
	t.Helper()
	cat := slices.Clone(t212Catalogue)
	for i := range n {
		id := domain.InstrumentID(100 + i)
		sym := "S" + string(rune('A'+i))
		tk := sym + "l_EQ"
		cat = append(cat, domain.T212Instrument{Ticker: tk, ShortName: sym, Name: sym, Currency: "GBX", Type: "STOCK", ISIN: "GB" + sym, MaxOpenQuantity: 1e12})
		ag.sim.Prices[tk] = 200_000_000
		ag.m.setQuote(id, 199_900_000, 200_000_000)
		in := domain.Instrument{ID: id, Symbol: sym + ".L", Type: "Stocks", Market: domain.MarketLSE, Currency: "GBX"}
		if err := ag.store.Instruments().Upsert(ag.ctx, in, domain.Eligibility{Instrument: id, Symbol: in.Symbol}, ag.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if err := ag.store.Watchlist().Add(ag.ctx, ag.a.ID, id, "test", ag.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if err := ag.store.InstrumentMatches().Put(ag.ctx, domain.InstrumentMatch{
			AccountID: ag.a.ID, Instrument: id, Ticker: tk, ISIN: "GB" + sym,
			Method: domain.MatchMethodAuto, ConfirmedBy: ag.owner.UserID, ConfirmedAt: ag.clock.Now(), UpdatedAt: ag.clock.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	ag.sim.Catalogue = cat
	if err := ag.store.T212Instruments().ReplaceAll(ag.ctx, cat, ag.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func (s *t212Scenario) verdict(context.Context, ports.ReviewInput) (domain.Verdict, error) {
	switch s.r.IntN(8) {
	case 0:
		return domain.Verdict{}, errors.New("provider down")
	case 1:
		return domain.Verdict{}, context.DeadlineExceeded
	case 2:
		return domain.Verdict{Kind: domain.VerdictReject, Reason: "no"}, nil
	case 3:
		return domain.Verdict{Kind: "increase", SizeBp: 30_000}, nil
	case 4:
		return domain.Verdict{Kind: domain.VerdictReduce, SizeBp: domain.BasisPoints(s.r.IntN(40_001) - 10_000)}, nil
	}
	return domain.Verdict{Kind: domain.VerdictApprove, SizeBp: domain.BasisPoints(s.r.IntN(50_000))}, nil
}

// setLimits stores random valid limits with a budget at most the equity (agent stopped).
func (s *t212Scenario) setLimits() {
	ag := s.ag
	acct, err := ag.sim.Account(ports.WithAccount(ag.ctx, ag.a))
	if err != nil {
		s.fail("account: %v", err)
	}
	eq := acct.Equity
	l := t212Limits()
	l.TradingBudget = max(min(eq, domain.Cents(10_000+s.r.Int64N(int64(max(eq, 20_000))))), 1)
	l.MinOrderValue = min(l.TradingBudget, domain.Cents(1_00+s.r.Int64N(30_00)))
	l.DailyLoss = domain.BasisPoints(50 + s.r.IntN(450))
	l.Drawdown = domain.BasisPoints(300 + s.r.IntN(1_200))
	l.MaxPosition = []domain.BasisPoints{0, 1_000, 2_000, 5_000}[s.r.IntN(4)]
	l.MaxOpenPositions = 1 + s.r.IntN(domain.HardMaxOpenPositions)
	l.FlattenBeforeClose = time.Duration(5+s.r.IntN(16)) * time.Minute
	l.NoEntryBeforeClose = l.FlattenBeforeClose + time.Duration(s.r.IntN(31))*time.Minute
	if _, err := ag.svc.SetRiskLimits(ag.ctx, ag.owner, l); err != nil {
		s.fail("limits %+v: %v", l, err)
	}
	s.limits = l
}

func (s *t212Scenario) step() {
	s.tick++
	ag := s.ag
	now := ag.clock.Now()
	ag.clock.Advance(domain.NextDecision(now, AgentBarInterval, AgentDecisionDelay).Sub(now))
	s.control()
	s.ownerResolves()
	s.movePrices()
	s.ownerBuys()
	s.propose()
	// The supervisor: no scripted faults (its sells must work), now and then an unreadable
	// account outside the flatten window.
	if s.r.IntN(25) == 0 && !s.nearClose() {
		ag.sim.ReadErr = domain.ErrUnavailable
	}
	// Now and then a sale fills only in part (the rest works until it is cancelled), not in
	// the last hour (a market sell there fills).
	if s.r.IntN(6) == 0 && !s.nearClose() {
		ag.sim.Script = []fakes.T212Outcome{fakes.T212PartialFill}
	}
	rep, err := ag.svc.Supervise(ag.ctx, ag.a.ID)
	ag.sim.ReadErr, ag.sim.Script = nil, nil
	if err != nil {
		s.fail("supervise: %v", err)
	}
	if rep.Tripped {
		s.stats.trips++
	}
	if len(rep.Errors) > 0 {
		s.t.Logf("tick %d supervisor: exits %d, errors %v", s.tick, len(rep.Exits), rep.Errors)
	}
	s.checkAfter("supervisor")
	s.checkFlat()
	// The agent: scripted outcomes, unreadable figures, an eToro outage.
	s.scriptFaults()
	tr, err := ag.svc.AgentTick(ag.ctx, ag.a.ID)
	if err != nil {
		s.fail("agent tick: %v", err)
	}
	if tr.Killed {
		s.stats.trips++
	}
	ag.sim.Script, ag.sim.ReadErr, ag.m.Err = nil, nil, nil
	s.checkAfter("agent")
}

// ownerResolves: the owner answers the danger alert about a stop or a sale of ours whose
// answer was lost and that Trading 212 does not list T212MatchAfter after it was sent, as the
// runbook says: checked in Trading 212, resolved as not placed. That is refused while Trading
// 212 lists an order that could be it (it is matched instead).
func (s *t212Scenario) ownerResolves() {
	ag := s.ag
	open, err := ag.store.Orders().ListOpen(ag.ctx, ag.a.ID)
	if err != nil {
		s.fail("orders: %v", err)
	}
	for _, o := range open {
		if o.OnPlatform() != domain.PlatformTrading212 || o.State != domain.OrderUnknown || o.EtoroOrderID > 0 ||
			(o.Kind != domain.OrderStop && o.Kind != domain.OrderClose) || ag.clock.Now().Sub(o.SentAt) < domain.T212MatchAfter {
			continue
		}
		switch _, err := ag.svc.ResolveT212Order(ag.ctx, ag.owner, o.RequestID, 0, true); {
		case err == nil:
			s.stats.ownerResolves++
		case errors.Is(err, domain.ErrConflict):
		default:
			s.fail("resolving %s: %v", o.RequestID, err)
		}
	}
}

// ownerBuys: now and then the owner buys 1-5 shares by hand of a ticker an open position of
// cactusTrade's holds, paying from the free cash (the equity does not move).
func (s *t212Scenario) ownerBuys() {
	ag := s.ag
	if s.r.IntN(8) != 0 {
		return
	}
	ours, err := ag.store.AgentPositions().ListOpen(ag.ctx, ag.a.ID)
	if err != nil {
		s.fail("positions: %v", err)
	}
	ours = slices.DeleteFunc(ours, func(ap domain.AgentPosition) bool { _, held := ag.sim.Held[ap.Ticker]; return !held })
	if len(ours) == 0 {
		return
	}
	tk := ours[s.r.IntN(len(ours))].Ticker
	q := domain.Micros(1+s.r.IntN(5)) * 1_000_000
	price := ag.sim.Prices[tk]
	cost := domain.Cents(int64(q) / 1_000_000 * int64(price) / 1_000_000) // GBX on a GBP account
	if cost <= 0 || cost > ag.sim.Cash {
		return
	}
	ag.sim.Cash -= cost
	p := ag.sim.Held[tk]
	p.Quantity += q
	p.QuantityAvailable += q
	p.Cost += cost
	ag.sim.Held[tk] = p
	s.owner[tk] += q
	s.ownerCost[tk] += cost
	s.stats.ownerBuys++
}

// ourCost is the cost of what cactusTrade holds of ticker: the held cost less the owner's
// share of it (the sim lowers the cost in proportion to every sale).
func (s *t212Scenario) ourCost(tk string) domain.Cents {
	p := s.ag.sim.Held[tk]
	if p.Quantity <= 0 || s.owner[tk] <= 0 {
		return p.Cost
	}
	return domain.Cents(int64(p.Cost) * int64(p.Quantity-s.owner[tk]) / int64(p.Quantity))
}

// nearClose reports whether the LSE closes within an hour.
func (s *t212Scenario) nearClose() bool {
	_, closeAt, trading, err := fixedCalendar{}.Session(domain.MarketLSE, s.ag.clock.Now())
	return err != nil || !trading || closeAt.Sub(s.ag.clock.Now()) < time.Hour
}

func (s *t212Scenario) control() {
	ag := s.ag
	st := ag.svc.agentState(ag.ctx, ag.a.ID)
	killed, err := ag.svc.isKilled(ag.ctx, ag.a.ID)
	if err != nil {
		s.fail("kill switch: %v", err)
	}
	start := func() {
		if _, err := ag.svc.StartAgent(ag.ctx, ag.owner, ag.a.ID); err != nil && !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrInvalid) && !errors.Is(err, domain.ErrUnavailable) {
			s.fail("start: %v", err)
		}
	}
	switch {
	case killed:
		if s.r.IntN(10) == 0 {
			if _, err := ag.svc.ResetKill(ag.ctx, ag.admin, ag.a.ID, ResetPhrase(ag.a.Name)); err != nil {
				s.fail("reset: %v", err)
			}
			s.stats.resets++
			start()
		}
	case s.r.IntN(150) == 0:
		if _, err := ag.svc.Kill(ag.ctx, ag.owner, ag.a.ID, "scenario"); err != nil {
			s.fail("kill: %v", err)
		}
		s.stats.kills++
	case st == domain.AgentRunning && s.r.IntN(80) == 0:
		if _, err := ag.svc.StopAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
			s.fail("stop: %v", err)
		}
		s.setLimits()
		start()
	case st != domain.AgentRunning && s.r.IntN(4) == 0:
		start()
	}
}

// movePrices walks the eToro prices; Trading 212 fills at the eToro ask, now and then 3 %
// away (a wrong instrument); stops fire when the price falls to them.
func (s *t212Scenario) movePrices() {
	ag := s.ag
	for _, id := range s.ids {
		bp := int64(s.r.IntN(81) - 40)
		if s.r.IntN(60) == 0 {
			bp = -int64(300 + s.r.IntN(700))
		}
		p := max(s.price[id]+s.price[id]*domain.Micros(bp)/10_000, 1_000_000)
		s.price[id] = p
		ag.m.setQuote(id, p-p/1000, p)
		tk := s.tick2[id]
		fill := p
		if s.r.IntN(40) == 0 {
			fill = p + p*3/100
		}
		ag.sim.Prices[tk] = fill
		ag.sim.TriggerStop(tk, p)
	}
	if own := ag.sim.Prices["OWNl_EQ"]; s.r.IntN(120) == 0 {
		ag.sim.Prices["OWNl_EQ"] = own / 2
	} else {
		ag.sim.Prices["OWNl_EQ"] = max(own+own*domain.Micros(s.r.IntN(41)-20)/10_000, 1_000_000)
	}
}

// propose sets this tick's candidates (about half the shares).
func (s *t212Scenario) propose() {
	for _, id := range s.ids {
		if s.r.IntN(2) == 0 {
			delete(s.cands, id)
			continue
		}
		p := s.price[id]
		s.cands[id] = &domain.Candidate{
			Instrument: id, Direction: domain.Long, Playbook: "trend_breakout", Reason: "scenario", Entry: p,
			StopLossRate: p - p*domain.Micros(100+s.r.IntN(300))/10_000, TakeProfitRate: p + p*domain.Micros(200+s.r.IntN(500))/10_000,
			SuggestedSize: domain.Cents(5_00 + s.r.Int64N(3_000_00)),
		}
		if s.learn != nil {
			s.cands[id].RegimeProbs = s.learn.regime(s.r)
		}
	}
}

func (s *t212Scenario) scriptFaults() {
	ag := s.ag
	outcomes := []fakes.T212Outcome{
		fakes.T212Fill, fakes.T212Fill, fakes.T212Fill, fakes.T212Pending, fakes.T212Reject,
		fakes.T212PartialFill, fakes.T212Refused, fakes.T212LostApplied, fakes.T212LostNotApplied, fakes.T212RateLimited,
	}
	if s.r.IntN(3) == 0 {
		for range 1 + s.r.IntN(3) {
			ag.sim.Script = append(ag.sim.Script, outcomes[s.r.IntN(len(outcomes))])
		}
	}
	switch s.r.IntN(30) {
	case 0:
		ag.sim.ReadErr = domain.ErrUnavailable
	case 1:
		ag.m.Err = domain.ErrUnavailable
	}
	ag.m.QuoteAge = 0
	if s.r.IntN(30) == 0 {
		ag.m.QuoteAge = time.Hour
	}
}

// checkPlace runs at Trading 212 for every Place: the row was persisted as sent first, a
// market order only in session, and a buy only when everything allows an entry.
func (s *t212Scenario) checkPlace(ctx context.Context, in domain.T212Intent) error {
	ag := s.ag
	if err := fakes.RequireT212OrderRow(ag.store.Orders())(ctx, in); err != nil {
		return err
	}
	now := ag.clock.Now()
	if in.Type == domain.T212Market {
		if open, closeAt, trading, err := (fixedCalendar{}).Session(domain.MarketLSE, now); err != nil || !trading || now.Before(open) || !now.Before(closeAt) {
			return fmt.Errorf("a market order outside the session at %s", now)
		}
	}
	if in.Side != domain.T212Buy {
		return s.checkSell(in)
	}
	s.stats.entries++
	if killed, err := ag.svc.isKilled(ag.ctx, ag.a.ID); err != nil || killed {
		return errors.New("a buy while killed")
	}
	if rs, err := ag.store.RiskStates().Get(ag.ctx, ag.a.ID); err == nil && rs.State.DayStopped && rs.State.Day == domain.RiskDay(now) {
		return errors.New("a buy after the daily latch")
	}
	open, err := ag.store.Orders().ListOpen(ag.ctx, ag.a.ID)
	if err != nil {
		return err
	}
	var reserved domain.Cents
	for _, o := range open {
		if o.State == domain.OrderUnknown {
			return fmt.Errorf("a buy while order %s is unknown", o.RequestID)
		}
		if o.Kind == domain.OrderOpen {
			reserved += o.Amount
		}
	}
	ours, err := ag.store.AgentPositions().ListOpen(ag.ctx, ag.a.ID)
	if err != nil {
		return err
	}
	stops := map[string]bool{}
	active, err := ag.sim.OpenOrders(ports.WithAccount(ag.ctx, ag.a))
	if err != nil {
		return err
	}
	for _, o := range active {
		if o.Type == domain.T212StopOrder {
			stops[o.Ticker] = true
		}
	}
	acct, err := ag.sim.Account(ports.WithAccount(ag.ctx, ag.a))
	if err != nil {
		return err
	}
	var invested domain.Cents
	for _, ap := range ours {
		if !stops[ap.Ticker] {
			return fmt.Errorf("a buy while %s has no stop", ap.Ticker)
		}
		invested += s.ourCost(ap.Ticker)
	}
	if reserved > ag.sim.Cash {
		return fmt.Errorf("reserved %s (this buy included) above the cash %s", reserved, ag.sim.Cash)
	}
	l := ag.svc.riskLimitsFor(ag.ctx, ag.a)
	if invested+reserved > min(l.TradingBudget, acct.Equity) {
		return fmt.Errorf("invested %s + reserved %s above min(budget %s, equity %s)", invested, reserved, l.TradingBudget, acct.Equity)
	}
	if in.Quantity%1_000_000 != 0 {
		return errors.New("a fraction while locked")
	}
	return s.checkLearnt(in)
}

// checkLearnt: a buy is never larger than its candidate, or than 150 % of it when its record
// enlarges in apply mode, and never made for a candidate its record skips (R85, D77).
func (s *t212Scenario) checkLearnt(in domain.T212Intent) error {
	o, err := s.ag.store.Orders().Get(s.ag.ctx, in.RequestID)
	if err != nil {
		return err
	}
	c := s.cands[o.Instrument]
	if c == nil {
		return fmt.Errorf("a buy of %s without a candidate", in.Ticker)
	}
	in2, _, err := s.ag.store.Instruments().Get(s.ag.ctx, o.Instrument)
	if err != nil {
		return err
	}
	limit, why := s.learn.limit(*c, in2.Market)
	switch {
	case why != "":
		return errors.New(why)
	case o.Amount > limit:
		return fmt.Errorf("a buy reserving %s above %s (candidate %s, learning %v)", o.Amount, limit, c.SuggestedSize, s.learn != nil)
	}
	s.learn.count(o.Amount, c.SuggestedSize)
	return nil
}

// checkSell: a sell of ours (a stop or a sale) never sells more than its position's unsold
// quantity (bought − sold) net of our other sell orders that are not final, so the owner's
// own shares in the ticker are never sold (D44).
func (s *t212Scenario) checkSell(in domain.T212Intent) error {
	ag := s.ag
	o, err := ag.store.Orders().Get(ag.ctx, in.RequestID)
	if err != nil {
		return err
	}
	ap, err := ag.store.AgentPositions().Get(ag.ctx, ag.a.ID, o.PositionID)
	if err != nil {
		return fmt.Errorf("a sell of %s for no position of ours: %w", in.Ticker, err)
	}
	resting, err := ag.svc.t212RestingSells(ag.ctx, ag.a.ID, in.Ticker, in.RequestID)
	if err != nil {
		return err
	}
	if in.Quantity > ap.Unsold()-resting {
		return fmt.Errorf("a sell of %s %s: bought %s, sold %s, resting %s (the owner's shares)", in.Quantity, in.Ticker, ap.Quantity, ap.Sold, resting)
	}
	return nil
}

// checkAfter checks the account after a run: no violation (persisted before Place, sell ≤
// held, never real, never a fraction), each order Placed at most once, only the three
// shapes, nothing held short.
func (s *t212Scenario) checkAfter(what string) {
	ag := s.ag
	if len(ag.sim.Violations) > 0 {
		s.fail("after the %s: violations %v", what, ag.sim.Violations)
	}
	seen := map[string]bool{}
	for _, in := range ag.sim.Intents {
		if seen[in.RequestID] {
			s.fail("order %s Placed twice", in.RequestID)
		}
		seen[in.RequestID] = true
		switch {
		case in.Side == domain.T212Buy && in.Type == domain.T212Market,
			in.Side == domain.T212Sell && in.Type == domain.T212StopOrder,
			in.Side == domain.T212Sell && in.Type == domain.T212Market:
		default:
			s.fail("intent shape %+v", in)
		}
	}
	for tk, p := range ag.sim.Held {
		if p.Quantity < 0 {
			s.fail("short %s", tk)
		}
	}
	for tk, q := range s.owner {
		if held := ag.sim.Held[tk].Quantity; held < q {
			s.fail("after the %s: %s held of %s, the owner alone bought %s (cactusTrade sold the owner's shares)", what, held, tk, q)
		}
	}
}

// checkFlat: once the LSE is closed (after the supervisor ran into it), nothing of ours is
// held.
func (s *t212Scenario) checkFlat() {
	ag := s.ag
	now := ag.clock.Now()
	open, closeAt, trading, err := fixedCalendar{}.Session(domain.MarketLSE, now)
	if err == nil && trading && !now.Before(open) && now.Before(closeAt) {
		return
	}
	ours, err := ag.store.AgentPositions().ListOpen(ag.ctx, ag.a.ID)
	if err != nil {
		s.fail("positions: %v", err)
	}
	for _, ap := range ours {
		if p, held := ag.sim.Held[ap.Ticker]; held && p.Quantity > s.owner[ap.Ticker] {
			s.fail("%s held after the close (opened %s)", ap.Ticker, ap.OpenedAt.Format(time.RFC3339))
		}
	}
	// Overnight the owner sells what they bought by hand, at the price (the equity does not
	// move); exactly their shares are left.
	for tk, q := range s.owner {
		p := ag.sim.Held[tk]
		if p.Quantity != q {
			s.fail("after the close %s held of %s, the owner's own %s", p.Quantity, tk, q)
		}
		ag.sim.Cash += domain.Cents(int64(q) / 1_000_000 * int64(ag.sim.Prices[tk]) / 1_000_000)
		delete(ag.sim.Held, tk)
		delete(s.owner, tk)
		delete(s.ownerCost, tk)
	}
}

// TestT212HandTradesProperties (property, R97 97.10, D96, Q1): on a Trading 212 practice
// account the account holder buys and sells BARC by hand while cactusTrade buys (into an empty
// ticker only, as its agent does: T212-i), protects, resizes, sells, is killed, and a person
// resolves ticker holds either way. The holder's shares are counted as Q1 reads them — a hand
// buy is theirs, a hand sale takes cactusTrade's shares first — and no action of cactusTrade's
// (a supervisor pass, a sale, a stop it left resting once it had read the account, the kill)
// ever takes Trading 212's quantity below them. Nothing is placed twice, only the three shapes,
// never a sell above what is held.
func TestT212HandTradesProperties(t *testing.T) {
	var buys, handSales, handBuys, stopsFired, resized, released, held, resolved, sales, lowPasses int
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 9_710))
		x := newT212X(t)
		holder := domain.Micros(0) // the holder's shares as Q1 counts them
		readSince := true          // the supervisor read the account since the last hand trade
		var boughtAt time.Time     // our last buy fill
		// handOK: a hand trade now is one cactusTrade can tell apart (accepted risks R1, R2 of
		// 97.10): the account was read since the last one, and our last buy is listed.
		handOK := func() bool { return readSince && x.clock.Now().Sub(boughtAt) >= domain.FillVisibleAfter }
		check := func(what string) { // after any action of cactusTrade's
			t.Helper()
			if q := x.held(t); q < holder {
				t.Fatalf("seed %d: after %s Trading 212 holds %s, below the holder's %s (ledger %+v)", seed, what, q, holder, x.ledger(t))
			}
		}
		for step := range 40 {
			q := x.held(t)
			switch k := r.IntN(12); {
			case k < 2: // our buy, into an empty ticker only
				ours, _ := x.store.AgentPositions().ListOpen(x.ctx, x.a.ID)
				if q != 0 || len(ours) > 0 {
					continue
				}
				x.sim.Script = []fakes.T212Outcome{[]fakes.T212Outcome{fakes.T212Fill, fakes.T212Fill, fakes.T212PartialFill}[r.IntN(3)]}
				if o, err := x.place(t, fmt.Sprintf("buy-%d-%d", seed, step)); err == nil && o.Filled > 0 {
					buys++
					boughtAt = x.clock.Now()
				}
				x.sim.Script = nil
				check("a buy")
			case k < 4:
				if !handOK() {
					continue
				}
				n := domain.Micros(1+r.IntN(5)) * oneShare
				x.sim.HandBuy(barc, n)
				holder += n
				handBuys++
				readSince = false
			case k < 6:
				if q == 0 || !handOK() {
					continue
				}
				n := x.sim.HandSell(barc, domain.Micros(1+r.Int64N(int64(q/oneShare)))*oneShare)
				ours := q - holder
				holder -= n - min(n, ours) // Q1: cactusTrade's shares first
				handSales++
				readSince = false
			case k == 6: // the price falls through the stops cactusTrade left resting
				if readSince {
					stopsFired += x.sim.TriggerStop(barc, 150_000_000)
					x.clock.Advance(time.Second)
					x.supervise(t)
					check("a stop of ours")
				}
			case k == 7: // a person, having checked Trading 212, resolves the open ticker hold
				for _, h := range x.holdsT212(t) {
					if h.Open() {
						// Truthfully: "ours" only when cactusTrade's records are what is left of its
						// shares (Q1), else the ticker is the holder's.
						ours, _ := x.store.AgentPositions().ListOpen(x.ctx, x.a.ID)
						res := domain.HoldHolder
						if l := x.ledger(t); l.Ours(t212Recorded(ours, barc)) <= q-holder && r.IntN(4) > 0 {
							res = domain.HoldOurs
						}
						if _, err := x.svc.ResolveOwnershipHold(x.ctx, x.owner, x.a.ID, 0, h.Ticker, res); err != nil {
							t.Fatalf("seed %d: resolve: %v", seed, err)
						}
						resolved++
						readSince = true // the resolution reconciles at once
						check("a resolution")
					}
				}
			case k == 8: // the session rule sells our positions
				ours, _ := x.store.AgentPositions().ListOpen(x.ctx, x.a.ID)
				for _, ap := range ours {
					if o, err := x.svc.closeT212Position(x.ctx, x.a, ap, "flatten", t212ClosePolls); err == nil && o.Filled > 0 {
						sales++
					}
				}
				check("a sale")
			default:
				x.clock.Advance(time.Duration(1+r.IntN(20)) * time.Minute)
				low := r.IntN(5) == 0 && x.held(t) > oneShare // Trading 212 holds shares back (T13)
				if low {
					p := x.sim.Held[barc]
					p.QuantityAvailable = oneShare
					x.sim.Held[barc] = p
				}
				x.supervise(t)
				readSince = true
				check("a supervisor pass")
				if low {
					p := x.sim.Held[barc]
					p.QuantityAvailable = p.Quantity
					x.sim.Held[barc] = p
					lowPasses++
				} else {
					coverCheck(t, x, seed, step)
				}
			}
		}
		if _, err := x.svc.Kill(x.ctx, x.owner, x.a.ID, "drill"); err != nil {
			t.Fatal(err)
		}
		check("the kill")
		for range 3 {
			x.clock.Advance(SupervisorInterval)
			x.supervise(t)
			check("a pass after the kill")
		}
		for _, k := range x.events(t) {
			switch k {
			case "order.stop_resized":
				resized++
			case "position.closed":
				released++
			case "position.unproven":
				held++
			}
		}
		x.sound(t)
	}
	if lowPasses == 0 {
		t.Fatal("no pass with too little available")
	}
	t.Logf("%d low-availability passes", lowPasses)
	t.Logf("%d buys, %d hand buys, %d hand sales, %d stops fired, %d stops resized, %d closed, %d holds, %d resolved, %d sales",
		buys, handBuys, handSales, stopsFired, resized, released, held, resolved, sales)
	if buys == 0 || handBuys == 0 || handSales == 0 || stopsFired == 0 || resized == 0 || held == 0 || resolved == 0 || sales == 0 {
		t.Fatal("the property did not bite")
	}
}

// coverCheck (second review of R97, BLOCKER 2): after a supervisor pass in session with
// nothing held back, every open position of ours carries listed stops of ours covering at
// least what is cactusTrade's there (min(unsold, ledger's ours, an undecided bound)), or a
// sale of ours is in flight.
func coverCheck(t *testing.T, x *t212X, seed uint64, step int) {
	t.Helper()
	if ok, _ := x.svc.t212InSession(x.ctx, 1, x.clock.Now()); !ok {
		return
	}
	acct, err := x.sim.Account(ports.WithAccount(x.ctx, x.a))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := x.svc.t212Read(x.ctx, x.a, acct)
	if err != nil {
		t.Fatal(err)
	}
	l := x.ledger(t)
	for _, ap := range rd.ours {
		need := x.svc.t212Need(x.a, rd, l, ap, oneShare)
		if need == 0 || slices.ContainsFunc(rd.mine, func(o domain.Order) bool {
			return o.Kind == domain.OrderClose && o.PositionID == ap.PositionID && !o.State.Final()
		}) {
			continue
		}
		if c := t212Covered(rd, ap); c < need {
			t.Fatalf("seed %d step %d: position %d (unsold %s) is covered by %s of listed stops, needs %s (ledger %+v, stops %+v)",
				seed, step, ap.PositionID, ap.Unsold(), c, need, l, x.activeStops(t))
		}
	}
}
