package strategy

import (
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// PlaybookPlan is one playbook's trading rule for a share, in plain words, and whether it may
// act on the share's latest regime probabilities at the account's thresholds (owner,
// 2026-12-08: "show the trading strategy for each of the stock items in the watch list").
// It decides nothing: Engine.Evaluate applies the same gates (volatility, P(regime) ≥
// EntryProb, shorts on) and then the price rule, on fresh bars, before every entry.
type PlaybookPlan struct {
	Name      string // the playbook's name, as in the decision log (trend_breakout, …)
	Title     string // its name for people
	Direction domain.Direction
	Regime    domain.Regime // the mood it trades in
	// Active: the gates pass on the latest probabilities, so the agent looks for the price
	// rule on this share now. Why says why not when it is false.
	Active bool
	Why    string
	Rule   string // the entry, stop and target rule with the account's numbers
}

// Plans is every playbook's plan for a share whose latest regime probabilities are probs, at
// cfg (the account's effective strategy config), in the order Engine.Evaluate tries them. No
// probabilities (not reviewed yet) = nothing active.
func Plans(probs map[domain.Regime]float64, cfg Config) []PlaybookPlan {
	c := cfg.withDefaults()
	pct := func(v float64) string { return fmt.Sprintf("%.0f %%", v*100) }
	stop := fmt.Sprintf("stop %g × the bar volatility from the entry (at least %s)", c.StopSigmas, fmt.Sprintf("%.1f %%", c.MinStopPct*100))
	plans := []PlaybookPlan{
		{
			Name: TrendBreakout{}.Name(), Title: "Trend breakout", Direction: domain.Long, Regime: domain.RegimeTrending,
			Rule: fmt.Sprintf("Buys the share when the price closes above the highest close of the previous %d bars while the trend is up; %s below; takes profit at %g × the stop distance above.",
				c.BreakoutBars, stop, c.RewardRisk),
		},
		{
			Name: MeanReversion{}.Name(), Title: "Dip buy (back to the average)", Direction: domain.Long, Regime: domain.RegimeChoppy,
			Rule: fmt.Sprintf("Buys the share when the price closes %g standard deviations below its %d-bar average; %s below; takes profit at the average.",
				c.ReversionZ, c.ReversionBars, stop),
		},
		{
			Name: TrendBreakdown{}.Name(), Title: "Trend breakdown (short)", Direction: domain.Short, Regime: domain.RegimeTrending,
			Rule: fmt.Sprintf("Shorts (CFD, leverage 1) when the price closes below the lowest close of the previous %d bars while the trend is down; %s above; takes profit at %g × the stop distance below; closed before the market closes.",
				c.BreakoutBars, stop, c.RewardRisk),
		},
		{
			Name: SpikeReversion{}.Name(), Title: "Spike short (back to the average)", Direction: domain.Short, Regime: domain.RegimeChoppy,
			Rule: fmt.Sprintf("Shorts (CFD, leverage 1) when the price closes %g standard deviations above its %d-bar average; %s above; takes profit at the average; closed before the market closes.",
				c.ReversionZ, c.ReversionBars, stop),
		},
	}
	moodName := map[domain.Regime]string{domain.RegimeTrending: "trending", domain.RegimeChoppy: "choppy"}
	for i := range plans {
		p := &plans[i]
		switch hv := probs[domain.RegimeHighVol]; {
		case len(probs) == 0:
			p.Why = "not reviewed yet: the regime model has not run on this share"
		case p.Direction == domain.Short && !c.Shorts:
			p.Why = "shorts are off on this account"
		case hv >= c.HighVolStop:
			p.Why = fmt.Sprintf("volatile: P(high volatility) %s, nothing is entered from %s", pct(hv), pct(c.HighVolStop))
		case probs[p.Regime] < c.EntryProb:
			p.Why = fmt.Sprintf("P(%s) %s, below the %s it needs", moodName[p.Regime], pct(probs[p.Regime]), pct(c.EntryProb))
		default:
			p.Active = true
		}
	}
	return plans
}

// EffectiveConfig is cfg with its defaults filled in (the thresholds the engine uses).
func EffectiveConfig(cfg Config) Config { return cfg.withDefaults() }

// SizingRule is how every playbook sizes an entry at cfg, in plain words.
func SizingRule(cfg Config) string {
	c := cfg.withDefaults()
	return fmt.Sprintf("Size: the loss at the stop is at most %.2g %% of the account value, and one entry is at most %.0f %% of it; the risk limits and the reviewer can only make it smaller.",
		c.RiskPerTrade*100, c.MaxPositionPct*100)
}
