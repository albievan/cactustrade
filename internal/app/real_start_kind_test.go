package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// realStarts reports the share and crypto marks of the real account (96.19a).
func realStarts(ae *agentEnv, accountID string) (shares, crypto bool) {
	return ae.svc.rt.realStartedHere(realKey(accountID, domain.AgentShares)), ae.svc.rt.realStartedHere(realKey(accountID, domain.AgentCrypto))
}

// TestRealStartKeyedByKind (R97 96.19a): "started by a person in this process" (OD26) is kept
// per agent kind. A person's start of the share agent never lets the crypto pass of the same
// real account enter (its gate and its permit stay refused), and a crypto start never lets the
// share pass enter; the agent loop ticks the account when either was started by a person.
func TestRealStartKeyedByKind(t *testing.T) {
	tests := []struct {
		name          string
		shares, crypt bool // which marks are set
	}{
		{"share agent started by a person", true, false},
		{"crypto agent started by a person", false, true},
		{"both started", true, true},
		{"neither started", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae, g, cb := realEnv(t, true, true)
			real := g.real
			ae.svc.rt.setRealStarted(realKey(real.ID, domain.AgentShares), tt.shares)
			ae.svc.rt.setRealStarted(realKey(real.ID, domain.AgentCrypto), tt.crypt)
			for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
				if err := ae.svc.setAgentStateOf(ae.ctx, real.ID, k, domain.AgentRunning); err != nil {
					t.Fatal(err)
				}
			}
			// setAgentStateOf(running) keeps the marks; set them again to be sure of the case.
			ae.svc.rt.setRealStarted(realKey(real.ID, domain.AgentShares), tt.shares)
			ae.svc.rt.setRealStarted(realKey(real.ID, domain.AgentCrypto), tt.crypt)
			for _, c := range []struct {
				k       domain.AgentKind
				started bool
			}{{domain.AgentShares, tt.shares}, {domain.AgentCrypto, tt.crypt}} {
				why := ae.svc.agentGateKind(ae.ctx, real, c.k)
				od26 := strings.Contains(why, "OD26") && strings.Contains(why, agentNoun(c.k)+" was not started")
				if od26 == c.started || (c.started && why != "") {
					t.Fatalf("%s gate = %q (started %v)", c.k, why, c.started)
				}
				_, err := ae.svc.realEntryPermit(ae.ctx, real, c.k, ae.clock.Now())
				if (err == nil) != c.started || (err != nil && !errors.Is(err, domain.ErrNoRealPermit)) {
					t.Fatalf("%s permit err = %v (started %v)", c.k, err, c.started)
				}
				// The executor's own permit follows the order's asset class.
				_, err = ae.svc.mayOpen(ae.ctx, real, c.k.Asset())
				if (err == nil) != c.started {
					t.Fatalf("%s mayOpen err = %v (started %v)", c.k, err, c.started)
				}
			}
			if got := ae.svc.realStartedAny(real.ID); got != (tt.shares || tt.crypt) {
				t.Fatalf("realStartedAny = %v", got)
			}
			// The share pass of a tick enters only when the share agent was started by a person.
			tr, err := ae.svc.AgentTick(ae.ctx, real.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tt.shares != (tr.Entries > 0) {
				t.Fatalf("share pass with shares started %v: %+v", tt.shares, tr)
			}
			if !tt.shares && (cb.openCalls() != 0 || !strings.Contains(tr.Skipped, "OD26")) {
				t.Fatalf("an unstarted share agent: %+v, %d opens", tr, cb.openCalls())
			}
		})
	}
}

// TestRealStartMarksClearedOnDisarmAndKill (R97 96.19a): every event that must make a person
// start a real agent again clears that agent's mark: the account's kill, a real-gate disarm and
// the kill reset clear both; the crypto kill, and a pause or stop of the crypto agent, clear the
// crypto mark only; a pause or stop of the share agent the share mark only; a restart (a new
// process) starts with none.
func TestRealStartMarksClearedOnDisarmAndKill(t *testing.T) {
	tests := []struct {
		name          string
		event         func(t *testing.T, ae *agentEnv, g *gateEnv)
		shares, crypt bool // the marks left after the event
	}{
		{"account kill", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.Kill(ae.ctx, ae.admin, g.real.ID, "test"); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		{"drawdown trip", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if err := ae.svc.trip(ae.ctx, g.real, "test", ""); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		{"real-gate disarm", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.DisarmReal(ae.ctx, ae.admin, g.real.ID, "test"); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		{"kill reset", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.Kill(ae.ctx, ae.admin, g.real.ID, "test"); err != nil {
				t.Fatal(err)
			}
			// Marked again behind the kill's back: the reset must clear them all the same.
			ae.svc.rt.setRealStarted(realKey(g.real.ID, domain.AgentShares), true)
			ae.svc.rt.setRealStarted(realKey(g.real.ID, domain.AgentCrypto), true)
			if _, err := ae.svc.ResetKill(ae.ctx, ae.admin, g.real.ID, ResetPhrase(g.real.Name)); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		{"crypto kill", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.KillCrypto(ae.ctx, ae.admin, g.real.ID, "test"); err != nil {
				t.Fatal(err)
			}
		}, true, false},
		{"crypto agent paused", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.PauseAgentKind(ae.ctx, ae.admin, g.real.ID, domain.AgentCrypto); err != nil {
				t.Fatal(err)
			}
		}, true, false},
		{"crypto agent stopped", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.StopAgentKind(ae.ctx, ae.admin, g.real.ID, domain.AgentCrypto); err != nil {
				t.Fatal(err)
			}
		}, true, false},
		{"share agent stopped", func(t *testing.T, ae *agentEnv, g *gateEnv) {
			if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, g.real.ID); err != nil {
				t.Fatal(err)
			}
		}, false, true},
		{"restart", func(_ *testing.T, ae *agentEnv, _ *gateEnv) {
			ae.svc.rt = newRuntimeState() // a new process keeps nothing in memory
		}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae, g, cb := realEnv(t, true, true)
			for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
				if err := ae.svc.setAgentStateOf(ae.ctx, g.real.ID, k, domain.AgentRunning); err != nil {
					t.Fatal(err)
				}
				ae.svc.rt.setRealStarted(realKey(g.real.ID, k), true)
			}
			tt.event(t, ae, g)
			if sh, cr := realStarts(ae, g.real.ID); sh != tt.shares || cr != tt.crypt {
				t.Fatalf("marks after %s: shares %v, crypto %v; want %v, %v", tt.name, sh, cr, tt.shares, tt.crypt)
			}
			if cb.openCalls() != 0 {
				t.Fatalf("%d opens", cb.openCalls())
			}
		})
	}
}

// TestRealStartMarksClearedByDataReset (R97 96.19a): a data reset clears both "started by a
// person" marks of every real-money account (each agent must be started by a person again),
// even marks set behind the agents' backs.
func TestRealStartMarksClearedByDataReset(t *testing.T) {
	r := newResetEnv(t)
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		r.svc.rt.setRealStarted(realKey(r.real.ID, k), true)
	}
	if _, err := r.reset(t); err != nil {
		t.Fatal(err)
	}
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		if r.svc.rt.realStartedHere(realKey(r.real.ID, k)) {
			t.Fatalf("the %s mark survived the data reset", k)
		}
	}
}
