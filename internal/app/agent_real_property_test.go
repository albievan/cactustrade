package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// The sequence property test of PLAN 4.12, extended by 7.22 to a real-money account: seeded
// random scenarios in which an armed real account's supervisor and agent run tick by tick
// against the simulated broker while random events take a key away — a disarm, a kill, the
// deployment opt-in switched off, the gate expiring, a restore — and give it back later (a
// re-arm, a kill reset, the opt-in on again). The demo invariants are TestAgentSequence-
// Properties' own and run unchanged.
//
// Invariants: every real Open carries an entry permit valid for the account when it reaches
// the broker; no Open is made while a key is missing (after a disarm, kill, opt-in off,
// expiry or restore, until it is given back); no supervisor pass or kill ever opens; and
// exits continue — after a kill and from the flatten time on, every position of ours has a
// close sent, whatever the gate.
//
// R97 96.19a–b (D98): the account's crypto agent runs too (BTC on its crypto watchlist, the
// lever on, a crypto cap within the real ceiling). Each Open is checked against its own
// agent kind: a share Open only while the share agent runs and was started by a person since
// the last event that clears its mark, a coin Open likewise for the crypto agent and never
// while the crypto kill is on. Further events: the marks lost as in a restart (the stored
// states stay running), a person starting one agent only, the crypto kill (it closes every
// crypto position of ours and no share position), and a person stopping the crypto agent.

const (
	realPropScenarios = 40
	realPropTicks     = 90
)

// realPropStats counts what the scenarios exercised.
type realPropStats struct {
	entries, disarms, kills, optOffs, expiries, restores, recoveries, flattened int
	// R97 96.19a–b: coin entries, restarts (marks lost), single-kind starts, crypto kills.
	cryptoEntries, restarts, singleStarts, cryptoKills, coinExits int
}

func (p *realPropStats) add(o realPropStats) {
	p.entries += o.entries
	p.disarms += o.disarms
	p.kills += o.kills
	p.optOffs += o.optOffs
	p.expiries += o.expiries
	p.restores += o.restores
	p.recoveries += o.recoveries
	p.flattened += o.flattened
	p.cryptoEntries += o.cryptoEntries
	p.restarts += o.restarts
	p.singleStarts += o.singleStarts
	p.cryptoKills += o.cryptoKills
	p.coinExits += o.coinExits
}

func TestAgentSequencePropertiesReal(t *testing.T) {
	var (
		mu    sync.Mutex
		total realPropStats
	)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range uint64(realPropScenarios) {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				st := runRealPropScenario(t, seed)
				mu.Lock()
				total.add(st)
				mu.Unlock()
			})
		}
	})
	t.Logf("exercised: %+v", total)
	for name, n := range map[string]int{
		"entries": total.entries, "disarms": total.disarms, "kills": total.kills, "opt-in off": total.optOffs,
		"expiries": total.expiries, "restores": total.restores, "recoveries": total.recoveries, "flattens": total.flattened,
		"crypto entries": total.cryptoEntries, "restarts": total.restarts, "single-kind starts": total.singleStarts, "crypto kills": total.cryptoKills,
		"coin exits": total.coinExits,
	} {
		if n == 0 {
			t.Errorf("never exercised: %s (%+v)", name, total)
		}
	}
}

// realPropScenario is one seeded scenario on a real account.
type realPropScenario struct {
	t    *testing.T
	seed uint64
	tick int
	r    *rand.Rand
	ae   *agentEnv
	g    *gateEnv
	// The model: entries are allowed only while the gate is live (armed, not expired, not
	// older than a restore), the opt-in is on, the kill switch is off and the agent runs.
	live, optIn, killed bool
	// started: the agent of the kind was started by a person since its mark was last
	// cleared (96.19a); cryptoKilled: the crypto kill is on.
	started      map[domain.AgentKind]bool
	cryptoKilled bool
	// noOpens is set while a call that must never open runs (a supervisor pass, a kill).
	noOpens bool
	stats   realPropStats
}

func (s *realPropScenario) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Fatalf("seed %d tick %d (%s): %s", s.seed, s.tick, s.ae.clock.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// allowed is the model's say on an entry of the agent of kind k now.
func (s *realPropScenario) allowed(k domain.AgentKind) bool {
	ok := s.live && s.optIn && !s.killed && s.started[k] && s.ae.svc.agentStateOf(s.ae.ctx, s.g.real.ID, k) == domain.AgentRunning
	if k == domain.AgentCrypto {
		ok = ok && !s.cryptoKilled
	}
	return ok
}

// realPropBroker checks every real Open against the permit it carries and the model; coins
// carry eToro's transaction fee (cryptoBroker).
type realPropBroker struct {
	*cryptoBroker
	s *realPropScenario
}

func (b *realPropBroker) Open(ctx context.Context, in domain.OrderIntent) (domain.OrderStatus, error) {
	s := b.s
	a, _ := ports.AccountFrom(ctx)
	p, _ := ports.PermitFrom(ctx)
	switch {
	case a.ID != s.g.real.ID:
		s.fail("an open for %s", a.ID)
	case !p.AllowsEntry(a.ID, s.ae.clock.Now()):
		s.fail("a real open without a valid entry permit: %+v", p)
	case s.noOpens:
		s.fail("an open from an exit path")
	case !s.allowed(entryKind(in.Asset)):
		s.fail("a %s open while a key is missing (live %v, opt-in %v, killed %v, started %v, crypto killed %v)",
			entryKind(in.Asset), s.live, s.optIn, s.killed, s.started, s.cryptoKilled)
	case in.Asset.Crypto() && in.Direction != domain.Long:
		s.fail("a coin opened short: %+v", in)
	}
	s.stats.entries++
	if in.Asset.Crypto() {
		s.stats.cryptoEntries++
	}
	return b.cryptoBroker.Open(ctx, in)
}

func runRealPropScenario(t *testing.T, seed uint64) realPropStats {
	t.Helper()
	ae, g, _ := realEnv(t, false, true)
	s := &realPropScenario{t: t, seed: seed, r: rand.New(rand.NewPCG(seed, seed*104_729+19)), ae: ae, g: g, optIn: true, started: map[domain.AgentKind]bool{}}
	for _, in := range []struct {
		id  domain.InstrumentID
		sym string
	}{{104, "MSFT"}, {105, "NVDA"}} {
		inst := domain.Instrument{ID: in.id, Symbol: in.sym, Type: "Stocks", Market: domain.MarketNYSE}
		if err := ae.store.Instruments().Upsert(ae.ctx, inst, domain.Eligibility{Instrument: in.id}, ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if err := ae.store.Watchlist().Add(ae.ctx, g.real.ID, in.id, "test", ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
		ae.m.setQuote(in.id, 99_990_000, 100_000_000)
	}
	// The crypto agent (R97 96.19b): BTC on the crypto watchlist, the lever on.
	ae.coin(t, instBTC, "BTC", "Bitcoin")
	ae.m.setQuote(instBTC, 99_990_000, 100_000_000)
	if err := ae.store.CryptoWatchlist().Add(ae.ctx, g.real.ID, instBTC, "test", ae.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, g.real.ID, true); err != nil {
		t.Fatal(err)
	}
	l := domain.DefaultRealRiskLimits
	l.TradingBudget = 10_000_00
	l.MaxShort = []domain.BasisPoints{0, 1_000, domain.HardMaxShort}[s.r.IntN(3)]
	l.MaxCrypto = []domain.BasisPoints{500, 1_000, domain.RealMaxCrypto}[s.r.IntN(3)]
	g.setLimits(t, l)
	ae.b.OnOpen = fakes.AllHooks(fakes.RequireOrderRow(ae.store.Orders()), fakes.RequireDecision(ae.store.Decisions(), g.real.ID))
	ae.svc.d.Broker = &realPropBroker{cryptoBroker: &cryptoBroker{SimBroker: ae.b, feeBp: 100}, s: s}
	g.arm(t)
	s.live = true
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, g.real.ID, k); err != nil {
			t.Fatal(err)
		}
		s.started[k] = true
	}
	for range realPropTicks {
		s.step()
	}
	noViolations(t, ae.b)
	return s.stats
}

// step is one tick: the clock moves to the next bar close + 5 s, an event may happen, the
// candidates change, then the supervisor and the agent run, and the invariants are checked.
func (s *realPropScenario) step() {
	s.tick++
	ae := s.ae
	now := ae.clock.Now()
	ae.clock.Advance(domain.NextDecision(now, AgentBarInterval, AgentDecisionDelay).Sub(now))
	s.event()
	s.propose()
	s.noOpens = true
	rep, err := ae.svc.Supervise(ae.ctx, s.g.real.ID)
	s.noOpens = false
	if err != nil {
		s.fail("supervise: %v", err)
	}
	if rep.Tripped {
		s.killed, s.live = true, false
	}
	s.checkExits(rep)
	if _, err := ae.svc.AgentTick(ae.ctx, s.g.real.ID); err != nil {
		s.fail("agent tick: %v", err)
	}
}

// propose gives each watched instrument a random candidate (or none).
func (s *realPropScenario) propose() {
	cands := map[domain.InstrumentID]*domain.Candidate{}
	for _, id := range []domain.InstrumentID{instNYSE, 104, 105, instBTC} {
		switch s.r.IntN(4) {
		case 0, 1:
			cands[id] = longCand(id)
		case 2:
			cands[id] = shortCand(id)
		}
	}
	s.ae.setCand(func(id domain.InstrumentID) *domain.Candidate { return cands[id] })
}

// event takes a key away or gives the missing ones back, now and then.
func (s *realPropScenario) event() {
	ae, real := s.ae, s.g.real
	ctx := ae.ctx
	switch s.r.IntN(20) {
	case 0: // a disarm by a person: it clears both marks (96.19a)
		if _, err := ae.svc.DisarmReal(ctx, ae.admin, real.ID, "scenario"); err != nil {
			s.fail("disarm: %v", err)
		}
		s.live = false
		s.clearStarted()
		s.stats.disarms++
	case 1: // a kill: it disarms too (OD24) and flattens
		s.noOpens = true
		rep, err := ae.svc.Kill(ctx, ae.admin, real.ID, "scenario")
		s.noOpens = false
		if err != nil {
			s.fail("kill: %v", err)
		}
		if len(rep.Errors) > 0 {
			s.fail("kill errors: %v", rep.Errors)
		}
		s.killed, s.live = true, false
		s.clearStarted()
		s.stats.kills++
		s.requireClosesSent("after the kill", "")
	case 2: // the deployment opt-in off (the second key, OD28)
		ae.svc.cfg.RealTrading, s.optIn = false, false
		s.stats.optOffs++
	case 3: // the gate expires
		gate, err := ae.svc.storedGate(ctx, real.ID)
		if err != nil {
			s.fail("gate: %v", err)
		}
		if gate.State != domain.GateArmed || !gate.ArmedAt.Before(ae.clock.Now()) {
			return
		}
		gate.ExpiresAt = gate.ArmedAt.Add(time.Nanosecond)
		if _, err := ae.store.RealGates().Put(ctx, gate); err != nil {
			s.fail("expire: %v", err)
		}
		s.live = false
		s.stats.expiries++
	case 4: // a restore of the database
		if err := ae.store.Settings().Set(ctx, domain.SettingRestoreAt, ae.clock.Now().UTC().Format(time.RFC3339Nano), ae.clock.Now()); err != nil {
			s.fail("restore: %v", err)
		}
		s.live = false
		s.stats.restores++
	case 5, 6, 7: // everything given back: kill reset, opt-in on, re-armed, started
		s.recover()
	case 8: // a restart as far as the marks go: the stored states stay running (OD26)
		ae.svc.rt.clearRealStarts(real.ID)
		s.clearStarted()
		s.stats.restarts++
	case 9, 10: // a person starts one agent only
		k := []domain.AgentKind{domain.AgentShares, domain.AgentCrypto}[s.r.IntN(2)]
		if _, err := ae.svc.StartAgentKind(ctx, ae.admin, real.ID, k); err == nil {
			s.started[k] = true
			s.stats.singleStarts++
		}
	case 11: // the crypto kill: crypto only, the share agent and its mark untouched
		shares := s.unclosed(domain.AssetShare)
		s.noOpens = true
		rep, err := ae.svc.KillCrypto(ctx, ae.admin, real.ID, "scenario")
		s.noOpens = false
		if err != nil {
			s.fail("crypto kill: %v", err)
		}
		if len(rep.Errors) > 0 {
			s.fail("crypto kill errors: %v", rep.Errors)
		}
		s.cryptoKilled, s.started[domain.AgentCrypto] = true, false
		s.stats.cryptoKills++
		s.requireClosesSent("after the crypto kill", domain.AssetCrypto)
		if got := s.unclosed(domain.AssetShare); !slices.Equal(got, shares) {
			s.fail("the crypto kill closed a share position: unclosed before %v, after %v", shares, got)
		}
	case 12: // a person stops the crypto agent
		if _, err := ae.svc.StopAgentKind(ctx, ae.admin, real.ID, domain.AgentCrypto); err != nil && !errors.Is(err, domain.ErrConflict) {
			s.fail("crypto stop: %v", err)
		}
		s.started[domain.AgentCrypto] = false
	case 13, 14: // eToro closes the coin at its take-profit: the crypto pass may enter again
		b := ae.b
		keep := b.Positions[:0]
		for _, p := range b.Positions {
			if p.Instrument == instBTC {
				b.Cash += p.Amount
				s.stats.coinExits++
				continue
			}
			keep = append(keep, p)
		}
		b.Positions = keep
	}
}

// clearStarted clears the model's marks of both agents.
func (s *realPropScenario) clearStarted() {
	clear(s.started)
}

// recover gives every missing key back and starts the agent.
func (s *realPropScenario) recover() {
	ae, real := s.ae, s.g.real
	ctx := ae.ctx
	if s.live && s.optIn && !s.killed && !s.cryptoKilled && s.started[domain.AgentShares] && s.started[domain.AgentCrypto] {
		return
	}
	if s.cryptoKilled {
		if _, err := ae.svc.ResetCryptoKill(ctx, ae.admin, real.ID, CryptoResetPhrase(real.Name)); err != nil {
			s.fail("crypto reset: %v", err)
		}
		s.cryptoKilled = false
	}
	if s.killed {
		if _, err := ae.svc.ResetKill(ctx, ae.admin, real.ID, ResetPhrase(real.Name)); err != nil {
			s.fail("reset: %v", err)
		}
		s.killed = false
	}
	ae.svc.cfg.RealTrading, s.optIn = true, true
	if !s.live {
		if st := ae.svc.agentState(ctx, real.ID); st != domain.AgentStopped {
			if _, err := ae.svc.StopAgent(ctx, ae.admin, real.ID); err != nil {
				s.fail("stop: %v", err)
			}
		}
		locks := ae.svc.rt.agent(real.ID)
		locks.ctl.Lock()
		_, err := ae.svc.armLocked(ctx, ae.admin, real, ae.a.ID, domain.GateEvidence{Days: []domain.RiskDate{"2026-11-20"}, Count: 1, First: "2026-11-20", Last: "2026-11-20"})
		locks.ctl.Unlock()
		if err != nil {
			s.fail("re-arm: %v", err)
		}
		if live, _ := ae.svc.gateLive(ctx, mustGate(s)); !live {
			return // armed at the restore's own time: in force from the next tick
		}
		s.live = true
	}
	// A person starts both agents (a start of a running agent marks it again, OD26). Not
	// reconciled yet after a kill: an agent stays stopped (the model follows its state).
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		_, err := ae.svc.StartAgentKind(ctx, ae.admin, real.ID, k)
		switch {
		case err == nil:
			s.started[k] = true
		case !errors.Is(err, domain.ErrConflict):
			s.fail("start %s after recovery: %v", k, err)
		}
	}
	s.stats.recoveries++
}

func mustGate(s *realPropScenario) domain.RealGate {
	g, err := s.ae.svc.storedGate(s.ae.ctx, s.g.real.ID)
	if err != nil {
		s.fail("gate: %v", err)
	}
	return g
}

// checkExits: from NYSE's flatten time on, every share position of ours has a close sent,
// and from the crypto session's flatten time on every crypto one too (the pass rep sent them,
// whatever the gate).
func (s *realPropScenario) checkExits(rep SupervisorReport) {
	now := s.ae.clock.Now()
	flatten := domain.DefaultRealRiskLimits.FlattenBeforeClose
	_, closeAt, _, _ := testCalendar{}.Session(domain.MarketNYSE, now)
	if now.Before(closeAt.Add(-flatten)) {
		return
	}
	s.requireClosesSent("at the flatten time", domain.AssetShare)
	if _, cryptoClose, _, _ := (testCalendar{}).Session(domain.MarketCrypto, now); !now.Before(cryptoClose.Add(-flatten)) {
		s.requireClosesSent("at the crypto flatten time", "")
	}
	if rep.Closing > 0 {
		s.stats.flattened++
	}
}

// requireClosesSent fails when a position of ours of asset class asset ("" = any) on the
// real account has no close sent.
func (s *realPropScenario) requireClosesSent(when string, asset domain.AssetClass) {
	ps, err := s.ae.store.AgentPositions().ListOpen(s.ae.ctx, s.g.real.ID)
	if err != nil {
		s.fail("positions: %v", err)
	}
	if i := slices.IndexFunc(ps, func(p domain.AgentPosition) bool {
		return p.CloseRequestID == "" && (asset == "" || p.Asset.Norm() == asset.Norm())
	}); i >= 0 {
		s.fail("%s: position %d (%s) of ours has no close sent", when, ps[i].PositionID, ps[i].Asset)
	}
}

// unclosed lists the ids of the open positions of ours of asset class asset on the real
// account with no close sent, in the store's order.
func (s *realPropScenario) unclosed(asset domain.AssetClass) []int64 {
	ps, err := s.ae.store.AgentPositions().ListOpen(s.ae.ctx, s.g.real.ID)
	if err != nil {
		s.fail("positions: %v", err)
	}
	var out []int64
	for _, p := range ps {
		if p.CloseRequestID == "" && p.Asset.Norm() == asset.Norm() {
			out = append(out, p.PositionID)
		}
	}
	return out
}
