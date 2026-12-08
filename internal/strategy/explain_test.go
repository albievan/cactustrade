package strategy

import (
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestPlans (R108): every playbook is listed in the engine's order, with its rule and the
// account's numbers; it is active exactly when Engine.Evaluate's gates pass.
func TestPlans(t *testing.T) {
	cfg := Config{Shorts: true}
	names := func(ps []PlaybookPlan) []string {
		out := make([]string, len(ps))
		for i, p := range ps {
			out[i] = p.Name
		}
		return out
	}
	active := func(ps []PlaybookPlan) map[string]bool {
		out := map[string]bool{}
		for _, p := range ps {
			if p.Active {
				out[p.Name] = true
			} else if p.Why == "" {
				t.Errorf("%s inactive without a reason", p.Name)
			}
			if p.Rule == "" || p.Title == "" {
				t.Errorf("%s has no rule or title", p.Name)
			}
		}
		return out
	}
	ps := Plans(map[domain.Regime]float64{domain.RegimeTrending: 0.7, domain.RegimeChoppy: 0.2, domain.RegimeHighVol: 0.1}, cfg)
	want := []string{}
	for _, p := range Playbooks {
		want = append(want, p.Name())
	}
	if strings.Join(names(ps), ",") != strings.Join(want, ",") {
		t.Fatalf("order %v, want %v", names(ps), want)
	}
	if a := active(ps); !a["trend_breakout"] || !a["trend_breakdown_short"] || a["mean_reversion"] || a["spike_reversion_short"] {
		t.Fatalf("trending: %v", a)
	}
	if !strings.Contains(ps[0].Rule, "previous 20 bars") || !strings.Contains(ps[0].Rule, "2 × the stop distance") {
		t.Fatalf("rule: %s", ps[0].Rule)
	}
	if !strings.Contains(ps[1].Why, "P(choppy) 20 %, below the 60 %") {
		t.Fatalf("why: %s", ps[1].Why)
	}
	// volatile: nothing; shorts off: no short; not reviewed: nothing
	if a := active(Plans(map[domain.Regime]float64{domain.RegimeTrending: 0.6, domain.RegimeHighVol: 0.4}, cfg)); len(a) != 0 {
		t.Fatalf("volatile: %v", a)
	}
	off := Plans(map[domain.Regime]float64{domain.RegimeChoppy: 0.9, domain.RegimeHighVol: 0.05}, Config{})
	if a := active(off); !a["mean_reversion"] || a["spike_reversion_short"] || off[3].Why != "shorts are off on this account" {
		t.Fatalf("shorts off: %v %q", a, off[3].Why)
	}
	if a := active(Plans(nil, cfg)); len(a) != 0 {
		t.Fatalf("not reviewed: %v", a)
	}
	if s := SizingRule(cfg); !strings.Contains(s, "0.5 %") || !strings.Contains(s, "20 %") {
		t.Fatalf("sizing: %s", s)
	}
}

// TestPlansAgreeWithMayDo: a plan is active only for a stance MayDo allows.
func TestPlansAgreeWithMayDo(t *testing.T) {
	for _, probs := range []map[domain.Regime]float64{
		nil,
		{domain.RegimeTrending: 0.9, domain.RegimeHighVol: 0.05},
		{domain.RegimeChoppy: 0.9, domain.RegimeHighVol: 0.05},
		{domain.RegimeTrending: 0.5, domain.RegimeChoppy: 0.45, domain.RegimeHighVol: 0.05},
		{domain.RegimeHighVol: 0.8},
	} {
		st, _ := MayDo(probs, Config{Shorts: true})
		for _, p := range Plans(probs, Config{Shorts: true}) {
			ok := st == StanceBoth || (st == StanceTrend && p.Regime == domain.RegimeTrending) || (st == StanceReversion && p.Regime == domain.RegimeChoppy)
			if p.Active != ok {
				t.Errorf("probs %v stance %s: %s active=%v", probs, st, p.Name, p.Active)
			}
		}
	}
}
