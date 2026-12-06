package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// realCryptoEnv is a real-money eToro account with every real-money condition of a crypto
// entry met (R97 96.19b, D98): the owner's consent (consentFor), CACTUSTRADE_REAL_TRADING on,
// the gate armed, reconciled, real limits with a budget and a 10 % crypto cap (within the real
// ceiling of 20 %), the crypto lever on, BTC on its crypto watchlist with eToro's stop bounds,
// a 1 % fee each way, and the crypto agent started by a person in this process. The share
// agent is stopped, so every Open is the crypto pass's. rec records every account change.
type realCryptoEnv struct {
	*agentEnv
	g   *gateEnv
	rec *permitRecorder
	// target is the account ticked (the real eToro account unless a row says otherwise).
	target string
}

func newRealCryptoEnv(t *testing.T) *realCryptoEnv {
	t.Helper()
	ae, g, _ := realEnv(t, false, true)
	ae.coin(t, instBTC, "BTC", "Bitcoin")
	ae.m.setQuote(instBTC, 99_990_000, 100_000_000)
	if err := ae.store.CryptoWatchlist().Add(ae.ctx, g.real.ID, instBTC, "test", ae.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, g.real.ID, true); err != nil {
		t.Fatal(err)
	}
	l := domain.DefaultRealRiskLimits
	l.TradingBudget, l.MaxCrypto = 1_000_00, 1_000
	g.setLimits(t, l)
	g.arm(t)
	rec := &permitRecorder{Broker: &cryptoBroker{SimBroker: ae.b, feeBp: 100}, clock: ae.clock}
	ae.svc.d.Broker = rec
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, g.real.ID, domain.AgentCrypto); err != nil {
		t.Fatalf("starting the real crypto agent with every condition: %v", err)
	}
	if ae.svc.agentState(ae.ctx, g.real.ID) == domain.AgentRunning {
		t.Fatal("the share agent runs")
	}
	return &realCryptoEnv{agentEnv: ae, g: g, rec: rec, target: g.real.ID}
}

// tickReal runs one agent tick on the real account (an error is returned, not fatal: a
// refused account may answer with one).
func (re *realCryptoEnv) tickReal() (AgentTrace, error) {
	return re.svc.AgentTick(re.ctx, re.target)
}

// storeLimits writes the real account's limits as stored, without SetRiskLimits' checks (a
// stored value a check would refuse today).
func (re *realCryptoEnv) storeLimits(t *testing.T, edit func(*domain.RiskLimits)) {
	t.Helper()
	l := re.svc.riskLimits(re.ctx, re.g.real.ID)
	edit(&l)
	b, err := json.Marshal(toLimitsJSON(l))
	if err != nil {
		t.Fatal(err)
	}
	if err := re.store.Settings().Set(re.ctx, riskLimitsKey(re.g.real.ID), string(b), re.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestRealCryptoEntryWithAllConditions (R97 96.19b, D98): with every real-money condition met
// the crypto pass buys the coin on the real account: one Open, the long shape (buy, the coin
// itself, leverage 1) with a stop at least eToro's minimum below the entry, the crypto asset
// class persisted before the send, and an entry permit for the account, issued for this entry
// and valid when it reached the broker. The share agent, not started, enters nothing.
func TestRealCryptoEntryWithAllConditions(t *testing.T) {
	re := newRealCryptoEnv(t)
	tr, err := re.tickReal()
	if err != nil {
		t.Fatal(err)
	}
	if !tr.CryptoPass || tr.CryptoSkipped != "" || tr.Entries != 1 || len(re.rec.opens) != 1 {
		t.Fatalf("trace %+v (%d opens)", tr, len(re.rec.opens))
	}
	if !strings.Contains(tr.Skipped, "agent") {
		t.Fatalf("the share pass was not skipped: %q", tr.Skipped)
	}
	op := re.rec.opens[0]
	if op.account != re.g.real.ID || !op.permit.AllowsEntry(re.g.real.ID, op.at) {
		t.Fatalf("an open without a fresh entry permit: %+v", op)
	}
	in, ok := re.intentFor(instBTC)
	if !ok || in.Direction != domain.Long || !in.Asset.Crypto() || in.StopLossRate <= 0 || in.StopLossRate > 90_000_000 {
		t.Fatalf("intent = %+v", in)
	}
	os, err := re.store.Orders().List(re.ctx, re.g.real.ID, 10)
	if err != nil || len(os) != 1 || os[0].Mode != domain.ModeReal || !os[0].Asset.Crypto() || os[0].RequestID != in.RequestID {
		t.Fatalf("orders = %+v %v", os, err)
	}
	pos := slices.IndexFunc(re.b.Positions, func(p domain.Position) bool { return p.Instrument == instBTC })
	if pos < 0 || !re.b.Positions[pos].Conforms() || re.b.Positions[pos].Leverage != 1 || !re.b.Positions[pos].RealAsset {
		t.Fatalf("positions = %+v", re.b.Positions)
	}
	noViolations(t, re.b)
}

// TestRealCryptoRefusedWhenAnyConditionMissing (R97 96.19b, D98): with every real-money
// condition met but one, the crypto pass sends no Open: the owner's consent, the armed gate,
// CACTUSTRADE_REAL_TRADING=on, the crypto agent started by a person in this process (the share
// agent's start does not count), a fresh permit for the entry, the crypto lever, a coin on the
// crypto watchlist, a crypto cap above 0 and within the real ceiling (20 %), and an eToro
// account (never Trading 212). Each row takes one away; nothing else changes.
func TestRealCryptoRefusedWhenAnyConditionMissing(t *testing.T) {
	tests := []struct {
		name string
		edit func(t *testing.T, re *realCryptoEnv)
		why  string // in the crypto pass's skip, or a step of BTC's trace
	}{
		{"no consent (RealConsentFor)", func(_ *testing.T, re *realCryptoEnv) {
			re.svc.consentFor = func(string) (string, bool) { return "", false }
		}, "consent"},
		{"the gate disarmed", func(t *testing.T, re *realCryptoEnv) {
			if _, err := re.svc.DisarmReal(re.ctx, re.admin, re.g.real.ID, "test"); err != nil {
				t.Fatal(err)
			}
			re.setRunning(t, domain.AgentCrypto, true) // as if a person started it again: the gate alone refuses
		}, "not armed"},
		{"CACTUSTRADE_REAL_TRADING off", func(_ *testing.T, re *realCryptoEnv) {
			re.svc.cfg.RealTrading = false
		}, "CACTUSTRADE_REAL_TRADING"},
		{"crypto agent not started by a person here (a restart)", func(_ *testing.T, re *realCryptoEnv) {
			re.svc.rt.setRealStarted(realKey(re.g.real.ID, domain.AgentCrypto), false) // stored running, no mark
		}, "crypto agent was not started by a person"},
		{"only the share agent started by a person", func(t *testing.T, re *realCryptoEnv) {
			re.svc.rt.setRealStarted(realKey(re.g.real.ID, domain.AgentCrypto), false)
			re.setRunning(t, domain.AgentShares, true)
			re.setCand(func(id domain.InstrumentID) *domain.Candidate {
				if id == instBTC {
					return longCand(id)
				}
				return nil // the share pass proposes nothing: any Open would be a coin's
			})
		}, "crypto agent was not started by a person"},
		{"no fresh permit for the entry (the gate disarmed during the decision)", func(t *testing.T, re *realCryptoEnv) {
			re.reviewing(t, func(_ context.Context, in ports.ReviewInput) (domain.Verdict, error) {
				re.svc.gates.latch(re.g.real.ID, re.clock.Now()) // after the pass's gate, before the entry's permit
				return domain.Verdict{Kind: domain.VerdictApprove, SizeBp: domain.FullSize}, nil
			})
		}, "no valid real-trading permit"},
		{"the crypto lever off", func(t *testing.T, re *realCryptoEnv) {
			if err := re.store.Settings().Set(re.ctx, cryptoLeverKey(re.g.real.ID), cryptoLeverOff, re.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, "crypto lever is off"},
		{"no coin on the crypto watchlist", func(t *testing.T, re *realCryptoEnv) {
			if err := re.store.CryptoWatchlist().Remove(re.ctx, re.g.real.ID, instBTC); err != nil {
				t.Fatal(err)
			}
		}, "crypto watchlist is empty"},
		{"the crypto cap 0", func(t *testing.T, re *realCryptoEnv) {
			re.storeLimits(t, func(l *domain.RiskLimits) { l.MaxCrypto = 0 })
		}, "crypto cap is 0"},
		{"the crypto cap above the real ceiling (20 %)", func(t *testing.T, re *realCryptoEnv) {
			re.storeLimits(t, func(l *domain.RiskLimits) { l.MaxCrypto = domain.RealMaxCrypto + 1 })
		}, "real-money ceilings"},
		{"a Trading 212 account", func(t *testing.T, re *realCryptoEnv) {
			// A real Trading 212 account with everything a crypto agent would need written
			// behind the use cases' back (they refuse each on Trading 212): consent, the
			// lever, a coin, the cap, the crypto agent stored running and marked started.
			v, err := re.svc.CreateAccountOn(re.ctx, re.admin, domain.PlatformTrading212, "T212 real", domain.ModeReal)
			if err != nil {
				t.Fatal(err)
			}
			re.target = v.ID
			re.svc.consentFor = func(id string) (string, bool) { return "D98", id == v.ID || id == re.g.real.ID }
			if err := re.store.Settings().Set(re.ctx, cryptoLeverKey(v.ID), cryptoLeverOn, re.clock.Now()); err != nil {
				t.Fatal(err)
			}
			if err := re.store.CryptoWatchlist().Add(re.ctx, v.ID, instBTC, "test", re.clock.Now()); err != nil {
				t.Fatal(err)
			}
			l := re.svc.riskLimits(re.ctx, re.g.real.ID)
			b, err := json.Marshal(toLimitsJSON(l))
			if err != nil {
				t.Fatal(err)
			}
			if err := re.store.Settings().Set(re.ctx, riskLimitsKey(v.ID), string(b), re.clock.Now()); err != nil {
				t.Fatal(err)
			}
			if err := re.store.Settings().Set(re.ctx, agentStateKeyOf(v.ID, domain.AgentCrypto), string(domain.AgentRunning), re.clock.Now()); err != nil {
				t.Fatal(err)
			}
			re.svc.rt.setRealStarted(realKey(v.ID, domain.AgentCrypto), true)
			re.svc.rt.setRealStarted(realKey(re.g.real.ID, domain.AgentCrypto), false) // the eToro account enters nothing either
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			re := newRealCryptoEnv(t)
			tt.edit(t, re)
			tr, err := re.tickReal()
			if n := len(re.rec.opens); n != 0 || re.b.Opens != 0 {
				t.Fatalf("%d opens (%d at the broker): %+v %v", n, re.b.Opens, tr, err)
			}
			if tt.why != "" {
				if err != nil {
					t.Fatal(err)
				}
				got := tr.CryptoSkipped
				if it, ok := traceOf(tr, instBTC); ok {
					got += " | " + lastDetail(&it)
				}
				if !strings.Contains(got, tt.why) {
					t.Fatalf("why = %q, want %q (trace %+v)", got, tt.why, tr)
				}
			}
			// The start itself is refused too wherever a start can see the missing condition.
			if tt.name == "the crypto lever off" || tt.name == "no coin on the crypto watchlist" || tt.name == "a Trading 212 account" ||
				tt.name == "no consent (RealConsentFor)" || tt.name == "CACTUSTRADE_REAL_TRADING off" || tt.name == "the crypto cap 0" ||
				tt.name == "the crypto cap above the real ceiling (20 %)" {
				if err := re.store.Settings().Set(re.ctx, agentStateKeyOf(re.target, domain.AgentCrypto), string(domain.AgentStopped), re.clock.Now()); err != nil {
					t.Fatal(err)
				}
				if _, err := re.svc.StartAgentKind(re.ctx, re.admin, re.target, domain.AgentCrypto); err == nil {
					t.Fatal("the real crypto agent started without a condition")
				}
			}
			noViolations(t, re.b)
		})
	}
}

// setRunning writes the real account's agent of kind k as running (or stopped) and marks (or
// clears) it as started by a person in this process.
func (re *realCryptoEnv) setRunning(t *testing.T, k domain.AgentKind, on bool) {
	t.Helper()
	st := domain.AgentStopped
	if on {
		st = domain.AgentRunning
	}
	if err := re.svc.setAgentStateOf(re.ctx, re.g.real.ID, k, st); err != nil {
		t.Fatal(err)
	}
	re.svc.rt.setRealStarted(realKey(re.g.real.ID, k), on)
}

// TestRealCryptoNonRealAssetFillClosed (R97 96.19b, D98; CU3 accepted as unverified): a crypto
// buy on the real account that fills as something other than the coin itself (a CFD) is
// closed at once with an exit permit, the coin is blocked, and the next tick enters nothing
// (fail closed).
func TestRealCryptoNonRealAssetFillClosed(t *testing.T) {
	re := newRealCryptoEnv(t)
	re.b.OpenScript = []fakes.SimOutcome{fakes.SimWrongSettlement}
	if _, err := re.tickReal(); err != nil {
		t.Fatal(err)
	}
	if len(re.rec.opens) != 1 || re.b.Closes != 1 || len(re.rec.exits) != 1 {
		t.Fatalf("opens %d, closes %d, exits %d", len(re.rec.opens), re.b.Closes, len(re.rec.exits))
	}
	if e := re.rec.exits[0]; e.account != re.g.real.ID || !e.permit.AllowsExit(re.g.real.ID) {
		t.Fatalf("the close carried no exit permit: %+v", e)
	}
	if slices.ContainsFunc(re.b.Positions, func(p domain.Position) bool { return p.Instrument == instBTC }) {
		t.Fatalf("the CFD fill is still open: %+v", re.b.Positions)
	}
	if !slices.Contains(re.blockedOn(t, re.g.real.ID), instBTC) {
		t.Fatal("the coin was not blocked")
	}
	es, err := re.store.Events().List(re.ctx, []string{re.g.real.ID}, 500)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(es, func(e domain.Event) bool { return e.Kind == "order.nonconforming" }) {
		t.Fatalf("events = %+v", es)
	}
	re.clock.Advance(AgentBarInterval)
	if _, err := re.tickReal(); err != nil {
		t.Fatal(err)
	}
	if len(re.rec.opens) != 1 {
		t.Fatalf("entered again after a non-conforming fill: %d opens", len(re.rec.opens))
	}
	noViolations(t, re.b)
}

// blockedOn lists the instruments blocked on an account.
func (x *execEnv) blockedOn(t *testing.T, accountID string) []domain.InstrumentID {
	t.Helper()
	bs, err := x.store.InstrumentBlocks().List(x.ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]domain.InstrumentID, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.Instrument)
	}
	return out
}

// TestRealCryptoStartNeedsEveryCondition (R97 96.19b): the crypto start on a real account is
// refused with ErrRealModeGated while a real-money condition is missing, and allowed with all.
func TestRealCryptoStartNeedsEveryCondition(t *testing.T) {
	re := newRealCryptoEnv(t)
	re.setRunning(t, domain.AgentCrypto, false)
	re.svc.cfg.RealTrading = false
	if _, err := re.svc.StartAgentKind(re.ctx, re.admin, re.g.real.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrRealModeGated) {
		t.Fatalf("opt-in off: %v", err)
	}
	if _, ok := re.svc.rt.realStarted[realKey(re.g.real.ID, domain.AgentCrypto)]; ok {
		t.Fatal("a refused start marked the crypto agent")
	}
	re.svc.cfg.RealTrading = true
	if st, err := re.svc.StartAgentKind(re.ctx, re.admin, re.g.real.ID, domain.AgentCrypto); err != nil || st.State != domain.AgentRunning {
		t.Fatalf("start = %+v %v", st, err)
	}
	if !re.svc.rt.realStartedHere(realKey(re.g.real.ID, domain.AgentCrypto)) || re.svc.rt.realStartedHere(realKey(re.g.real.ID, domain.AgentShares)) {
		t.Fatal("the start marked the wrong agent")
	}
	// The card offers the start when it is allowed, and gates it as the share agent's otherwise.
	re.setRunning(t, domain.AgentCrypto, false)
	if c := re.cryptoCard(t, re.admin, re.g.real.ID).Crypto; !c.Controls.Start || c.StartBlocked != "" || slices.ContainsFunc(c.Missing, func(m CryptoMissingItem) bool { return m.What == CryptoMissingReal }) {
		t.Fatalf("card with every condition = %+v", c)
	}
	re.svc.cfg.RealTrading = false
	if c := re.cryptoCard(t, re.admin, re.g.real.ID).Crypto; c.Controls.Start || !strings.Contains(c.StartBlocked, "CACTUSTRADE_REAL_TRADING") {
		t.Fatalf("card with the opt-in off = %+v", c)
	}
}
