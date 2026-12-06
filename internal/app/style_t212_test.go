package app

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// D97: the agent's style (aggressiveness, autonomy) and the risk presets on a Trading 212
// practice account, as on eToro; a real Trading 212 account stays refused (D41 g).

// TestAgentStyleTrading212: the style reads and changes on a Trading 212 practice account
// under SetRiskLimits' rules; the autonomy reads as Trading 212's policy (no research, only the
// owner's shares; full: start a practice agent and adapt the aggressiveness); a real Trading
// 212 account never becomes the account the style is read or changed for.
func TestAgentStyleTrading212(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	v, err := svc.AgentStyle(ctx, te.owner)
	if err != nil || v.AccountID != te.t212.ID || v.Platform != domain.PlatformTrading212 || !v.CanEdit ||
		v.Autonomy != domain.AutonomyMedium || v.Policy.Research != domain.ResearchOff || !v.Policy.OwnerSharesOnly {
		t.Fatalf("defaults = %+v %v", v, err)
	}
	viewer := te.user(t, "vic", domain.RoleViewer)
	if err := svc.ShareAccount(ctx, te.owner, te.t212.ID, "vic", domain.AccessView); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCurrentAccount(ctx, viewer, te.t212.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := svc.AgentStyle(ctx, viewer); err != nil || v.CanEdit || v.EditBlocked != msgLimitsNotOwner {
		t.Fatalf("viewer = %+v %v", v, err)
	}
	tests := []struct {
		name string
		p    Principal
		aggr domain.Aggressiveness
		aut  domain.Autonomy
		want error
	}{
		{"viewer", viewer, domain.AggressivenessHigh, "", domain.ErrForbidden},
		{"API key", apiKey(te.owner), domain.AggressivenessHigh, "", domain.ErrForbidden},
		{"unknown autonomy", te.owner, "", "total", domain.ErrInvalid},
		{"both", te.owner, domain.AggressivenessHigh, domain.AutonomyFull, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.SetAgentStyle(ctx, tc.p, tc.aggr, tc.aut); tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	v, _ = svc.AgentStyle(ctx, te.owner)
	want := domain.AutonomyPolicy{Research: domain.ResearchOff, ScanEvery: domain.ScanEveryDefault, OwnerSharesOnly: true, AutoStart: true, AdaptAggressiveness: true}
	if v.Aggressiveness != domain.AggressivenessHigh || v.Autonomy != domain.AutonomyFull || v.Policy != want {
		t.Fatalf("stored = %+v", v)
	}
	if audited(te.env, "agent.style_changed") != 1 {
		t.Fatal("the change was not audited")
	}
	// The Trading 212 tick uses the account's aggressiveness (and full autonomy's adjustment).
	if got := svc.effectiveAggressiveness(ctx, te.t212.Account); got != domain.AggressivenessHigh {
		t.Fatalf("effective = %s", got)
	}
	svc.foldRiskDay(ctx, te.t212.Account, "2026-12-01", true)
	if got := svc.effectiveAggressiveness(ctx, te.t212.Account); got != domain.AggressivenessMedium {
		t.Fatalf("after a daily-loss day = %s", got)
	}
	// Only while stopped, like the limits.
	_ = te.store.Settings().Set(ctx, agentStateKey(te.t212.ID), string(domain.AgentRunning), te.clock.Now())
	if _, err := svc.SetAgentStyle(ctx, te.owner, domain.AggressivenessLow, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("changed while running: %v", err)
	}
	// A real Trading 212 account is never the account of the style (D41 g).
	if _, err := svc.SetCurrentAccount(ctx, te.owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("SetCurrentAccount(real Trading 212): %v", err)
	}
	_ = te.store.Settings().Set(ctx, currentAccountKey(te.owner.UserID), te.t212Rl.ID, te.clock.Now())
	// A stale stored choice of it falls back to the owner's eToro account, never the real one.
	if v, err := svc.AgentStyle(ctx, te.owner); err != nil || v.AccountID != te.etoro.ID || v.Platform != domain.PlatformEtoro {
		t.Fatalf("style with a stored real Trading 212 choice = %+v %v", v, err)
	}
	if _, err := svc.agentAccount(ctx, te.owner, te.t212Rl.ID, domain.AccessView); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("agentAccount(real Trading 212): %v", err)
	}
}

// TestApplyRiskPresetTrading212: every preset applies on a Trading 212 practice account with no
// shorts and no crypto, keeps the budget, the minimum order value and the fractional switch,
// passes Trading 212's validation and is the preset the limits view names; the preset list
// shows the Trading 212 rows; a running agent refuses a preset.
func TestApplyRiskPresetTrading212(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	good := domain.DefaultRiskLimits
	good.MaxShort, good.TradingBudget, good.MinOrderValue = 0, 200_000, 5_000
	if _, err := svc.SetRiskLimits(ctx, te.owner, good); err != nil {
		t.Fatal(err)
	}
	list, err := svc.RiskPresets(ctx, te.owner)
	if err != nil || len(list.Presets) != len(domain.RiskPresets) || list.Clamped {
		t.Fatalf("presets = %+v %v", list, err)
	}
	for _, p := range list.Presets {
		if p.Limits.MaxShort != 0 || p.Limits.MaxCrypto != 0 || p.Summary == "" {
			t.Fatalf("%s on Trading 212 = %+v", p.Preset, p)
		}
	}
	for _, preset := range domain.RiskPresets {
		t.Run(string(preset), func(t *testing.T) {
			l, err := svc.ApplyRiskPreset(ctx, te.owner, preset)
			if err != nil {
				t.Fatal(err)
			}
			row, _ := domain.PresetFor(preset, domain.ModeDemo)
			if l.MaxShort != 0 || l.MaxCrypto != 0 || l.TradingBudget != good.TradingBudget || l.MinOrderValue != good.MinOrderValue ||
				l.T212Fractional || l.DailyLoss != row.DailyLoss || l.MaxOpenPositions != row.MaxOpenPositions {
				t.Fatalf("applied = %+v", l)
			}
			if err := l.ValidateForPlatform(domain.PlatformTrading212); err != nil {
				t.Fatal(err)
			}
			if v, _ := svc.RiskLimitsView(ctx, te.owner); v.Preset != preset || v.Limits != l {
				t.Fatalf("view = %+v", v)
			}
			if list, _ := svc.RiskPresets(ctx, te.owner); list.Current != preset {
				t.Fatalf("current = %s", list.Current)
			}
		})
	}
	_ = te.store.Settings().Set(ctx, agentStateKey(te.t212.ID), string(domain.AgentRunning), te.clock.Now())
	if _, err := svc.ApplyRiskPreset(ctx, te.owner, domain.PresetLow); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("applied while running: %v", err)
	}
}

// TestT212AutoStartPracticeOnly: full autonomy starts a stopped Trading 212 practice agent at
// the market open (once per day), never one at a lower level, a killed one, or a real Trading
// 212 account whatever is stored for it (D41 g); starting sends nothing to Trading 212.
func TestT212AutoStartPracticeOnly(t *testing.T) {
	type setup func(t *testing.T, ag *t212Agent)
	full := func(t *testing.T, ag *t212Agent) {
		t.Helper()
		if _, err := ag.svc.SetAgentStyle(ag.ctx, ag.owner, "", domain.AutonomyFull); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		set  setup
		want domain.AgentState
	}{
		{"full starts the practice agent", full, domain.AgentRunning},
		{"medium never starts itself", func(*testing.T, *t212Agent) {}, domain.AgentStopped},
		{"high never starts itself", func(t *testing.T, ag *t212Agent) {
			if _, err := ag.svc.SetAgentStyle(ag.ctx, ag.owner, "", domain.AutonomyHigh); err != nil {
				t.Fatal(err)
			}
		}, domain.AgentStopped},
		{"killed stays killed", func(t *testing.T, ag *t212Agent) {
			full(t, ag)
			if _, err := ag.svc.Kill(ag.ctx, ag.owner, ag.a.ID, "drill"); err != nil {
				t.Fatal(err)
			}
		}, domain.AgentKilled},
		{"not reconciled", func(t *testing.T, ag *t212Agent) {
			full(t, ag)
			ag.svc.rt.mu.Lock()
			delete(ag.svc.rt.reconciled, ag.a.ID)
			ag.svc.rt.mu.Unlock()
		}, domain.AgentStopped},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ag := newT212Agent(t)
			if _, err := ag.svc.StopAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
				t.Fatal(err)
			}
			tc.set(t, ag)
			// The real Trading 212 account has full autonomy stored (never settable through the
			// use cases): it must still never start.
			rl := ag.t212Rl.Account
			if err := ag.store.Settings().Set(ag.ctx, autonomyKey(rl.ID), string(domain.AutonomyFull), ag.clock.Now()); err != nil {
				t.Fatal(err)
			}
			intents := len(ag.sim.Intents)
			ag.svc.autoStartAll(ag.ctx, []domain.Account{ag.a, rl})
			if st := ag.svc.agentState(ag.ctx, ag.a.ID); st != tc.want {
				t.Fatalf("practice state = %s, want %s", st, tc.want)
			}
			if st := ag.svc.agentState(ag.ctx, rl.ID); st != domain.AgentStopped {
				t.Fatalf("real Trading 212 agent is %s", st)
			}
			if got, want := audited(ag.env, "agent.auto_start"), map[bool]int{true: 1, false: 0}[tc.want == domain.AgentRunning]; got != want {
				t.Fatalf("auto_start audited %d times, want %d", got, want)
			}
			if len(ag.sim.Intents) != intents || len(ag.sim.Violations) != 0 {
				t.Fatalf("a start sent orders: %v %v", ag.sim.Intents, ag.sim.Violations)
			}
			if tc.want != domain.AgentRunning {
				return
			}
			for _, e := range ag.store.AuditEntries() {
				if e.Action == "agent.auto_start" && (strings.Contains(e.Details, "$") || !strings.Contains(e.Details, "account currency")) {
					t.Fatalf("the budget is not in the account's currency: %q", e.Details)
				}
			}
			// Once per risk day: stopped again by the owner, it stays stopped.
			if _, err := ag.svc.StopAgent(ag.ctx, ag.owner, ag.a.ID); err != nil {
				t.Fatal(err)
			}
			ag.svc.autoStartAll(ag.ctx, []domain.Account{ag.a, rl})
			if st := ag.svc.agentState(ag.ctx, ag.a.ID); st != domain.AgentStopped {
				t.Fatalf("started twice in a day: %s", st)
			}
		})
	}
	// A demo account on a view-only platform (Saxo) with full autonomy stored is never even
	// tried: autoStartAll skips it before autoStart (the Agentable guard). StartAgent's checks
	// would refuse it too, so the log proves the guard: no attempt is logged for it.
	t.Run("view-only platform never tried", func(t *testing.T) {
		ag := newT212Agent(t)
		var logs bytes.Buffer
		ag.svc.d.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		saxo, err := ag.svc.CreateAccountOn(ag.ctx, ag.owner, domain.PlatformSaxo, "Saxo demo", domain.ModeDemo)
		if err != nil {
			t.Fatal(err)
		}
		if err := ag.store.Settings().Set(ag.ctx, autonomyKey(saxo.ID), string(domain.AutonomyFull), ag.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if !ag.svc.policyOf(ag.ctx, saxo.Account).AutoStart {
			t.Fatal("the stored full autonomy must ask for an auto-start (else this case tests nothing)")
		}
		ag.svc.autoStartAll(ag.ctx, []domain.Account{saxo.Account})
		if st := ag.svc.agentState(ag.ctx, saxo.ID); st != domain.AgentStopped {
			t.Fatalf("Saxo agent is %s", st)
		}
		if n := audited(ag.env, "agent.auto_start"); n != 0 {
			t.Fatalf("auto_start audited %d times", n)
		}
		if _, err := ag.store.Settings().Get(ag.ctx, autoStartKey(saxo.ID)); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a start day was stored: %v", err)
		}
		if strings.Contains(logs.String(), saxo.ID) {
			t.Fatalf("an auto-start was attempted on a view-only account: %s", logs.String())
		}
	})
}
