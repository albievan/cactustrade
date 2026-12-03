package app

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The learning property test (PLAN 85.7, D77): seeded random track records, learning modes and
// account states. With learning, every order stays within 150 % of what learning off would
// send for the same state (and within 100 % unless the record enlarges), a candidate its
// record skips is never sent, and every limit of domain.AssessEntry holds on every tick: the
// sequence scenarios of the agent and of the Trading 212 agent (agent_property_test.go,
// t212_property_test.go) run with learning and check each order as it reaches the broker.

const (
	learnPropScenarios     = 120
	learnPropT212Scenarios = 60
	learnPropTicks         = 120
	learnPropPairs         = 300
)

// propLearn is a scenario's learning mode and records, and what they did.
type propLearn struct {
	mode    domain.LearnMode
	records []domain.TrackRecord
	// set by store
	st        ports.Store
	accountID string
	// counted while the scenario runs (one goroutine)
	sent, enlargedSent, enlargeActions, shrinkActions int
}

// learnRegimes are the regimes a candidate may log.
var learnRegimes = []domain.Regime{domain.RegimeTrending, domain.RegimeChoppy, domain.RegimeHighVol}

// newPropLearn draws a mode (apply most often) and records for every scope the scenarios'
// candidates can have: the instruments, the playbooks × regimes and direction × market.
func newPropLearn(r *rand.Rand, ids []domain.InstrumentID) *propLearn {
	pl := &propLearn{mode: domain.LearnApply}
	switch r.IntN(5) {
	case 0:
		pl.mode = domain.LearnOff
	case 1:
		pl.mode = domain.LearnObserve
	}
	var refs []domain.RecordRef
	for _, id := range ids {
		refs = append(refs, domain.LearnRefs(id, "", "", "", "")...)
	}
	for _, pb := range []string{"scenario", "trend_breakout"} {
		for _, rg := range learnRegimes {
			refs = append(refs, domain.RecordRef{Scope: domain.ScopePlaybookRegime, Key: pb + "/" + string(rg)})
		}
	}
	for _, d := range []domain.Direction{domain.Long, domain.Short} {
		for _, m := range domain.Markets {
			refs = append(refs, domain.RecordRef{Scope: domain.ScopeDirectionMarket, Key: string(d) + "/" + string(m)})
		}
	}
	for _, ref := range refs {
		if r.IntN(4) == 0 {
			continue // no record for this scope
		}
		n := r.Int64N(80)
		score := r.Int64N(20_000) - 6_000 // −0.6 R … +1.4 R
		pl.records = append(pl.records, domain.TrackRecord{Scope: ref.Scope, Key: ref.Key, N: n, Wins: r.Int64N(n + 1), SumRbp: score * (n + domain.LearnPriorK)})
	}
	return pl
}

// regime draws a candidate's regime probabilities (sometimes none).
func (pl *propLearn) regime(r *rand.Rand) map[domain.Regime]float64 {
	if r.IntN(4) == 0 {
		return nil
	}
	return map[domain.Regime]float64{learnRegimes[r.IntN(len(learnRegimes))]: 0.6, learnRegimes[r.IntN(len(learnRegimes))]: 0.3}
}

// store writes the mode and a knowledge version with the records for the account.
func (pl *propLearn) store(t *testing.T, svc *Service, st ports.Store, accountID string, now time.Time) {
	t.Helper()
	pl.st, pl.accountID = st, accountID
	ctx := context.Background()
	if err := st.Knowledge().PutSettings(ctx, domain.KnowledgeSettings{AccountID: accountID, Mode: pl.mode, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Knowledge().CreateVersion(ctx, domain.KnowledgeVersion{ID: svc.d.Random.ID(), AccountID: accountID, CreatedAt: now}, pl.records); err != nil {
		t.Fatal(err)
	}
}

// action is what the records do to candidate c on market m, computed here from the records.
func (pl *propLearn) action(c domain.Candidate, m domain.Market) domain.LearnAction {
	return domain.LearnDecide(pl.records, domain.LearnRefs(c.Instrument, c.Playbook, domain.LoggedRegime(c.RegimeProbs), c.Direction, m))
}

// limit is the most an order for candidate c may be: its suggested size, or that scaled by
// the record's factor in apply mode (at most 150 %). why is set when c may not be sent at all
// (its record skips it in apply mode). A nil propLearn is learning in its default mode.
func (pl *propLearn) limit(c domain.Candidate, m domain.Market) (domain.Cents, string) {
	if pl == nil || !pl.mode.Applies() {
		return c.SuggestedSize, ""
	}
	a := pl.action(c, m)
	switch {
	case a.Skip:
		return 0, fmt.Sprintf("a candidate its record skips was sent (%+v)", a)
	case a.FactorBp > domain.LearnMaxFactorBp || a.FactorBp < domain.LearnMinFactorBp:
		return 0, fmt.Sprintf("a factor out of range (%+v)", a)
	case a.FactorBp > domain.FullSize:
		pl.enlargeActions++
	case a.FactorBp < domain.FullSize:
		pl.shrinkActions++
	}
	lim := domain.ApplyFactor(c.SuggestedSize, a.FactorBp)
	if int64(lim)*int64(domain.FullSize) > int64(c.SuggestedSize)*int64(domain.LearnMaxFactorBp) {
		return 0, fmt.Sprintf("a limit $%s above 150 %% of $%s", lim, c.SuggestedSize)
	}
	return lim, ""
}

// count records an order of amount for a candidate of suggested.
func (pl *propLearn) count(amount, suggested domain.Cents) {
	if pl == nil {
		return
	}
	pl.sent++
	if amount > suggested {
		pl.enlargedSent++
	}
}

// skipped counts the account's decisions its records skipped.
func (pl *propLearn) skipped(t *testing.T) int {
	t.Helper()
	ds, err := pl.st.Decisions().List(context.Background(), pl.accountID, time.Time{}, domain.DecisionRejectedRecord, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	return len(ds)
}

// learnTotals sums what the scenarios exercised.
type learnTotals struct {
	mu                                                  sync.Mutex
	scenarios, sent, enlarged, enlarges, shrinks, skips int
	pairs, pairsEnlarged, pairsOnlyWithLearning         int
}

func (lt *learnTotals) add(pl *propLearn, skips int) {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	lt.scenarios++
	lt.sent += pl.sent
	lt.enlarged += pl.enlargedSent
	lt.enlarges += pl.enlargeActions
	lt.shrinks += pl.shrinkActions
	lt.skips += skips
}

func TestLearningWithinLimits(t *testing.T) {
	var eto, t212, pairs learnTotals
	t.Run("eToro sequences", func(t *testing.T) {
		for seed := range uint64(learnPropScenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				ids := make([]domain.InstrumentID, 0, len(propInstruments))
				for _, in := range propInstruments {
					ids = append(ids, in.id)
				}
				pl := newPropLearn(rand.New(rand.NewPCG(seed, 85_007)), ids)
				runPropScenarioWith(t, 50_000+seed, learnPropTicks, nil, pl)
				eto.add(pl, pl.skipped(t))
			})
		}
	})
	t.Run("Trading 212 sequences", func(t *testing.T) {
		for seed := range uint64(learnPropT212Scenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				pl := newPropLearn(rand.New(rand.NewPCG(seed, 85_212)), []domain.InstrumentID{1, 100, 101, 102})
				runT212ScenarioWith(t, 70_000+seed, learnPropTicks, pl)
				t212.add(pl, pl.skipped(t))
			})
		}
	})
	t.Run("same state, learning off and on", func(t *testing.T) {
		for seed := range uint64(learnPropPairs) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				enlarged, only := learnPair(t, seed)
				pairs.mu.Lock()
				defer pairs.mu.Unlock()
				pairs.pairs++
				if enlarged {
					pairs.pairsEnlarged++
				}
				if only {
					pairs.pairsOnlyWithLearning++
				}
			})
		}
	})
	t.Logf("eToro: %d scenarios, %d orders, %d enlarged, actions: %d enlarge, %d shrink, %d skips", eto.scenarios, eto.sent, eto.enlarged, eto.enlarges, eto.shrinks, eto.skips)
	t.Logf("Trading 212: %d scenarios, %d buys, %d enlarged, actions: %d enlarge, %d shrink, %d skips", t212.scenarios, t212.sent, t212.enlarged, t212.enlarges, t212.shrinks, t212.skips)
	t.Logf("pairs: %d, %d enlarged, %d entered only with learning", pairs.pairs, pairs.pairsEnlarged, pairs.pairsOnlyWithLearning)
	for name, n := range map[string]int{
		"eToro enlarged orders": eto.enlarged, "eToro shrinks": eto.shrinks, "eToro skips": eto.skips,
		"Trading 212 enlarged buys": t212.enlarged, "Trading 212 shrinks": t212.shrinks, "Trading 212 skips": t212.skips,
		"enlarged pairs": pairs.pairsEnlarged, "pairs entered only with learning": pairs.pairsOnlyWithLearning,
	} {
		if n == 0 && !t.Failed() {
			t.Errorf("never exercised: %s", name)
		}
	}
}

// learnPair plays one random state twice, learning off and in apply mode with random records,
// one tick each, and checks the order with learning against the one without: at most 150 %
// of it (at most 100 % when the record does not enlarge), never one its record skips, and every
// risk limit. A candidate learning off sends nothing for (a size below a minimum, costs) may be
// sent with learning: then at most 150 % of the size learning off asked for. It returns
// whether learning enlarged an order, and whether only learning sent one.
func learnPair(t *testing.T, seed uint64) (enlarged, only bool) {
	t.Helper()
	var (
		amounts   [2]domain.Cents
		requested domain.Cents // min(suggested, sizing): what learning off asks for
		sizing    domain.Cents // min(budget, equity): what the strategy sizes from
		act       domain.LearnAction
	)
	for i, mode := range []domain.LearnMode{domain.LearnOff, domain.LearnApply} {
		r := rand.New(rand.NewPCG(seed, seed*7_177+85))
		ae := newAgentEnv(t)
		if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
			t.Fatal(err)
		}
		ae.b.Cash = domain.Cents(5_000_00 + r.Int64N(200_000_00))
		if r.IntN(2) == 0 {
			amt := ae.b.Cash * domain.Cents(5+r.Int64N(50)) / 100
			ae.b.Cash -= amt
			ae.b.Positions = append(ae.b.Positions, domain.Position{
				ID: propForeignID, Instrument: propForeignIn, OpenRate: 50_000_000, Units: 1, Amount: amt, RealAsset: true, Long: true, Leverage: 1,
			})
		}
		pf := ae.b.Actual()
		eq := pf.Equity()
		ae.limits(t, func(l *domain.RiskLimits) {
			l.TradingBudget = min(eq, domain.Cents(1_000_00+r.Int64N(int64(eq))))
			l.MaxPosition = []domain.BasisPoints{0, 500, 1_000, 2_000, 5_000, 10_000}[r.IntN(6)]
			l.MaxShort = domain.BasisPoints(r.IntN(int(domain.HardMaxShort) + 1))
			l.DailyLoss = domain.BasisPoints(50 + r.IntN(450))
		})
		l := ae.svc.riskLimits(ae.ctx, ae.a.ID)
		c := domain.Candidate{Instrument: instNYSE, Direction: domain.Long, Playbook: "trend_breakout", Reason: "pair", Entry: 100_000_000}
		if r.IntN(3) == 0 {
			c.Direction = domain.Short
		}
		dist := domain.Micros(50_000 + r.Int64N(4_500_000))
		c.StopLossRate, c.TakeProfitRate = 100_000_000-dist, 100_000_000+3*dist
		if c.Direction == domain.Short {
			c.StopLossRate, c.TakeProfitRate = 100_000_000+dist, 100_000_000-3*dist
		}
		c.SuggestedSize = 1 + domain.Cents(r.Int64N(int64(l.TradingBudget)*2))
		pl := newPropLearn(r, []domain.InstrumentID{instNYSE})
		c.RegimeProbs = pl.regime(r)
		// Every fourth pair sits at the cost gate (review of 85.1–85.8, minor 7): the gross
		// gain at the target is 8 cents against the simulated broker's 10 cents of costs, so
		// learning off is refused by the costs, and records that enlarge every scope (+1 R
		// over 40 trades: 150 %) may take it over the gate. The order learning alone sends is
		// then checked like any other.
		nearCost := seed%4 == 0
		if nearCost {
			c.SuggestedSize = domain.Cents(8 * int64(c.Entry) / (3 * int64(dist)))
			pl.records = nil
			for _, ref := range domain.LearnRefs(c.Instrument, c.Playbook, domain.LoggedRegime(c.RegimeProbs), c.Direction, domain.MarketNYSE) {
				pl.records = append(pl.records, domain.TrackRecord{Scope: ref.Scope, Key: ref.Key, N: 40, Wins: 30, SumRbp: 10_000 * (40 + domain.LearnPriorK)})
			}
		}
		if r.IntN(2) == 0 && !nearCost {
			v, verr := (&propScenario{r: r}).verdict(context.Background(), ports.ReviewInput{})
			ae.reviewing(t, func(context.Context, ports.ReviewInput) (domain.Verdict, error) { return v, verr })
		}
		pl.mode = mode
		pl.store(t, ae.svc, ae.store, ae.a.ID, ae.clock.Now())
		ae.setCand(func(id domain.InstrumentID) *domain.Candidate {
			if id != c.Instrument {
				return nil
			}
			cp := c
			return &cp
		})
		if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
			t.Fatal(err)
		}
		ae.tick(t)
		ae.checkIntents(t)
		if len(ae.b.Intents) > 1 {
			t.Fatalf("seed %d %s: %d orders", seed, mode, len(ae.b.Intents))
		}
		if len(ae.b.Intents) == 1 {
			in := ae.b.Intents[0]
			amounts[i] = in.Amount
			budget := min(l.TradingBudget, eq)
			held := eq - pf.AvailableCash
			switch {
			case in.Amount > pf.AvailableCash:
				t.Fatalf("seed %d %s: $%s above the cash $%s", seed, mode, in.Amount, pf.AvailableCash)
			case in.Amount > budget-held:
				t.Fatalf("seed %d %s: $%s above the budget left $%s", seed, mode, in.Amount, budget-held)
			case l.MaxPosition > 0 && int64(in.Amount)*10_000 > int64(eq)*int64(l.MaxPosition):
				t.Fatalf("seed %d %s: $%s above the max position %d bp of $%s", seed, mode, in.Amount, l.MaxPosition, eq)
			case in.Direction == domain.Short && int64(in.Amount)*10_000 > int64(budget)*int64(min(l.MaxShort, domain.HardMaxShort)):
				t.Fatalf("seed %d %s: short $%s above %d bp of the budget $%s", seed, mode, in.Amount, l.MaxShort, budget)
			}
		}
		sizing = min(l.TradingBudget, eq)
		requested = min(c.SuggestedSize, sizing)
		act = domain.LearnDecide(pl.records, domain.LearnRefs(c.Instrument, c.Playbook, domain.LoggedRegime(c.RegimeProbs), c.Direction, domain.MarketNYSE))
	}
	off, on := amounts[0], amounts[1]
	switch {
	case act.Skip && on != 0:
		t.Fatalf("seed %d: skipped by its record (%+v) but sent $%s", seed, act, on)
	case int64(on)*int64(domain.FullSize) > int64(requested)*int64(domain.LearnMaxFactorBp):
		t.Fatalf("seed %d: $%s with learning is above 150 %% of the $%s requested without", seed, on, requested)
	case act.FactorBp <= domain.FullSize && on > off:
		t.Fatalf("seed %d: $%s with a non-enlarging record (%+v), $%s without", seed, on, act, off)
	case off > 0 && 2*int64(on) > 3*int64(off)+3:
		// 150 % of the amount without learning, plus the reviewer's proportional cut rounded
		// down once on each side (at most 1.5 cents).
		t.Fatalf("seed %d: $%s with learning, $%s without (%+v)", seed, on, off, act)
	case on > requested && on > domain.PlaybookCap(sizing, domain.DefaultAggressiveness.Params().MaxPosition):
		// An enlargement never passes the playbooks' own position cap (CapEnlargement).
		t.Fatalf("seed %d: $%s with learning is above the playbook cap of $%s", seed, on, sizing)
	}
	return on > off && off > 0, off == 0 && on > 0
}
