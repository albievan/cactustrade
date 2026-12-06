package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// instBTC is a crypto coin (type Crypto on exchange 8, the CRYPTO market).
const instBTC domain.InstrumentID = 100000

// cryptoCoin caches BTC as a coin.
func (x *execEnv) cryptoCoin(t *testing.T) {
	t.Helper()
	in := domain.Instrument{ID: instBTC, Symbol: "BTC", Name: "Bitcoin", Type: "Crypto", ExchangeID: 8, Market: domain.MarketCrypto}
	el := domain.Eligibility{Instrument: instBTC, RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}}
	if err := x.store.Instruments().Upsert(x.ctx, in, el, x.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

// cryptoReady gives the account everything its crypto agent needs: BTC on the crypto
// watchlist, the lever on and a 10 % crypto cap (the share agent is left as it was).
func (ae *agentEnv) cryptoReady(t *testing.T) {
	t.Helper()
	ae.cryptoCoin(t)
	if err := ae.store.CryptoWatchlist().Add(ae.ctx, ae.a.ID, instBTC, "test", ae.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, true); err != nil {
		t.Fatal(err)
	}
	prev := ae.svc.agentState(ae.ctx, ae.a.ID)
	ae.setAgent(t, domain.AgentStopped)
	ae.limits(t, func(l *domain.RiskLimits) { l.MaxCrypto = 1_000 })
	ae.setAgent(t, prev)
}

func (x *execEnv) setCryptoAgent(t *testing.T, st domain.AgentState) {
	t.Helper()
	if err := x.store.Settings().Set(x.ctx, agentStateKeyOf(x.a.ID, domain.AgentCrypto), string(st), x.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

// openAsset fills a long of an asset class through the executor and returns its agent position.
func (x *execEnv) openAsset(t *testing.T, inst domain.InstrumentID, asset domain.AssetClass) domain.AgentPosition {
	t.Helper()
	r := x.entry(domain.Long)
	r.Instrument, r.Asset, r.PortfolioAt = inst, asset, x.clock.Now()
	hook := x.b.OnOpen
	x.b.OnOpen = fakes.RequireOrderRow(x.store.Orders())
	o, err := x.svc.placeEntry(x.ctx, x.a, r, domain.DefaultRiskLimits)
	x.b.OnOpen = hook
	if err != nil || o.State != domain.OrderFilled {
		t.Fatalf("open = %+v %v", o, err)
	}
	ap, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, o.PositionID)
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

// pendingAsset opens a pending order of an asset class at the broker and stores it as ours.
func (x *execEnv) pendingAsset(t *testing.T, inst domain.InstrumentID, asset domain.AssetClass) domain.Order {
	t.Helper()
	hook := x.b.OnOpen
	x.b.OnOpen = nil
	defer func() { x.b.OnOpen = hook }()
	o, err := domain.NewOrder(domain.Order{
		RequestID: x.svc.d.Random.ID(), AccountID: x.a.ID, Mode: domain.ModeDemo, Kind: domain.OrderOpen, Asset: asset,
		Direction: domain.Long, Instrument: inst, Amount: 100_00, Entry: 100_000_000, StopLoss: 97_000_000,
	}, x.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := x.store.Orders().Create(x.ctx, o); err != nil {
		t.Fatal(err)
	}
	in, _ := domain.IntentFor(o, domain.RealPermit{})
	x.b.OpenScript = []fakes.SimOutcome{fakes.SimPending}
	st, err := x.b.Open(ports.WithAccount(x.ctx, x.a), in)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := o.Transition(domain.OrderSent, x.clock.Now(), "")
	next, _ = next.Transition(domain.OrderPending, x.clock.Now(), "")
	next.EtoroOrderID = st.OrderID
	if err := x.store.Orders().Update(x.ctx, o, next); err != nil {
		t.Fatal(err)
	}
	return next
}

func (x *execEnv) audited(action string) bool {
	return slices.ContainsFunc(x.store.AuditEntries(), func(e domain.AuditEntry) bool { return e.Action == action })
}

func TestCryptoAgentControl(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, ae *agentEnv)
		want  error
		text  string
	}{
		{"all set: starts", func(*testing.T, *agentEnv) {}, nil, ""},
		{"lever off", func(t *testing.T, ae *agentEnv) {
			if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, false); err != nil {
				t.Fatal(err)
			}
		}, domain.ErrConflict, "crypto lever"},
		{"empty crypto watchlist", func(t *testing.T, ae *agentEnv) {
			if err := ae.store.CryptoWatchlist().Remove(ae.ctx, ae.a.ID, instBTC); err != nil {
				t.Fatal(err)
			}
		}, domain.ErrConflict, "crypto watchlist"},
		{"crypto cap 0", func(t *testing.T, ae *agentEnv) {
			ae.setAgent(t, domain.AgentStopped)
			ae.limits(t, func(l *domain.RiskLimits) { l.MaxCrypto = 0 })
		}, domain.ErrInvalid, "crypto cap"},
		// D98: real crypto is no longer refused as such; a real account without the real-money
		// conditions (here the deployment opt-in, the consent and the gate) still is.
		{"real account without the real-money conditions", func(t *testing.T, ae *agentEnv) {
			a := ae.a
			a.Mode = domain.ModeReal
			if err := ae.store.Accounts().Update(ae.ctx, a); err != nil {
				t.Fatal(err)
			}
		}, domain.ErrRealModeGated, "CACTUSTRADE_REAL_TRADING"},
		{"account killed", func(t *testing.T, ae *agentEnv) {
			if _, err := ae.svc.persistKill(ae.ctx, ae.a.ID, "test", "", ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, domain.ErrConflict, "kill switch"},
		{"crypto killed", func(t *testing.T, ae *agentEnv) { ae.setCryptoAgent(t, domain.AgentKilled) }, domain.ErrConflict, "crypto agent was killed"},
		{"unreconciled", func(_ *testing.T, ae *agentEnv) { ae.svc.setReconciled(ae.ctx, ae.a, false, "test") }, domain.ErrConflict, "reconciled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := newAgentEnv(t)
			ae.cryptoReady(t)
			tt.setup(t, ae)
			st, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto)
			if tt.want != nil {
				if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.text) {
					t.Fatalf("err = %v, want %v (%q)", err, tt.want, tt.text)
				}
				if ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) == domain.AgentRunning {
					t.Fatal("crypto agent running after a refused start")
				}
				return
			}
			if err != nil || st.State != domain.AgentRunning || st.Kind != domain.AgentCrypto {
				t.Fatalf("start = %+v %v", st, err)
			}
			// the share agent is its own: still running, untouched
			if ae.svc.agentState(ae.ctx, ae.a.ID) != domain.AgentRunning {
				t.Fatal("share agent changed")
			}
			if !ae.audited("agent.crypto_start") || !slices.Contains(ae.eventKinds(t), "agent.crypto_started") {
				t.Fatalf("no audit or event: %v", ae.eventKinds(t))
			}
			// pause, stop, and the share agent's own controls leave the other alone
			if st, err := ae.svc.PauseAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil || st.State != domain.AgentPaused {
				t.Fatalf("pause = %+v %v", st, err)
			}
			if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
				t.Fatal(err)
			}
			if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentPaused {
				t.Fatalf("crypto agent after the share stop = %s", got)
			}
			if st, err := ae.svc.StopAgentKind(ae.ctx, apiKey(ae.admin), ae.a.ID, domain.AgentCrypto); err != nil || st.State != domain.AgentStopped {
				t.Fatalf("stop = %+v %v", st, err)
			}
			if _, err := ae.svc.PauseAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("pause a stopped crypto agent: %v", err)
			}
			// a start is never made with an API key (OD11)
			if _, err := ae.svc.StartAgentKind(ae.ctx, apiKey(ae.admin), ae.a.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("start with an API key: %v", err)
			}
			for _, k := range []string{"agent.crypto_paused", "agent.crypto_stopped"} {
				if !slices.Contains(ae.eventKinds(t), k) {
					t.Fatalf("event %s missing", k)
				}
			}
		})
	}
	t.Run("unknown kind", func(t *testing.T) {
		ae := newAgentEnv(t)
		if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, "bonds"); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("start: %v", err)
		}
		if _, err := ae.svc.StopAgentKind(ae.ctx, ae.admin, ae.a.ID, ""); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("stop: %v", err)
		}
	})
	t.Run("killed crypto agent cannot be paused or stopped", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setCryptoAgent(t, domain.AgentKilled)
		if _, err := ae.svc.StopAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("stop: %v", err)
		}
	})
	t.Run("Trading 212", func(t *testing.T) {
		te := newT212Env(t)
		_, err := te.svc.StartAgentKind(te.ctx, te.owner, te.t212.ID, domain.AgentCrypto)
		if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "eToro only") {
			t.Fatalf("start = %v", err)
		}
		if _, err := te.svc.SetCryptoLever(te.ctx, te.owner, te.t212.ID, true); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("lever = %v", err)
		}
		if _, err := te.svc.KillCrypto(te.ctx, te.owner, te.t212.ID, ""); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("kill = %v", err)
		}
	})
}

func TestLimitsLockedWhileCryptoRuns(t *testing.T) {
	for _, st := range []domain.AgentState{domain.AgentRunning, domain.AgentPaused, domain.AgentKilled} {
		t.Run(string(st), func(t *testing.T) {
			ae := newAgentEnv(t)
			ae.cryptoReady(t)
			ae.setAgent(t, domain.AgentStopped)
			ae.setCryptoAgent(t, st)
			if _, err := ae.svc.SetRiskLimits(ae.ctx, ae.admin, domain.DefaultRiskLimits); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "crypto agent") {
				t.Fatalf("err = %v, want a conflict naming the crypto agent", err)
			}
			v, err := ae.svc.RiskLimitsView(ae.ctx, ae.admin)
			if err != nil || v.CanEdit || !strings.Contains(v.EditBlocked, "crypto agent") {
				t.Fatalf("view = %+v %v", v, err)
			}
		})
	}
	t.Run("killed in memory only", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setAgent(t, domain.AgentStopped)
		ae.svc.rt.latchKill(cryptoLatchKey(ae.a.ID))
		if _, err := ae.svc.SetRiskLimits(ae.ctx, ae.admin, domain.DefaultRiskLimits); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("both stopped: the crypto cap round-trips", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.cryptoReady(t)
		ae.setAgent(t, domain.AgentStopped)
		l, err := ae.svc.RiskLimits(ae.ctx, ae.admin)
		if err != nil || l.MaxCrypto != 1_000 {
			t.Fatalf("limits = %+v %v", l, err)
		}
		// stored before crypto (no maxCryptoBp): 0
		if err := ae.store.Settings().Set(ae.ctx, riskLimitsKey(ae.a.ID), `{"tradingBudgetCents":100000,"dailyLossBp":200,"drawdownBp":1000,"maxPositionBp":2000,"maxOpenPositions":8,"noEntryBeforeCloseS":900,"flattenBeforeCloseS":600,"maxPortfolioAgeS":5,"maxQuoteAgeS":10}`, ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if l, ok := ae.svc.storedLimits(ae.ctx, ae.a.ID); !ok || l.MaxCrypto != 0 {
			t.Fatalf("old limits = %+v %v", l, ok)
		}
	})
	t.Run("unreadable crypto state refuses", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setAgent(t, domain.AgentStopped)
		ae.svc.d.Store = failingKeyStore{Store: ae.svc.d.Store, key: agentStateKeyOf(ae.a.ID, domain.AgentCrypto)}
		if _, err := ae.svc.SetRiskLimits(ae.ctx, ae.admin, domain.DefaultRiskLimits); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
}

// failingKeyStore fails every read and write of one settings key.
type failingKeyStore struct {
	ports.Store
	key string
}

func (f failingKeyStore) Settings() ports.Settings {
	return failingKey{Settings: f.Store.Settings(), key: f.key}
}

type failingKey struct {
	ports.Settings
	key string
}

func (f failingKey) Get(ctx context.Context, key string) (string, error) {
	if key == f.key {
		return "", fmt.Errorf("settings down: %w", domain.ErrUnavailable)
	}
	return f.Settings.Get(ctx, key)
}

func (f failingKey) Set(ctx context.Context, key, value string, at time.Time) error {
	if key == f.key {
		return fmt.Errorf("settings down: %w", domain.ErrUnavailable)
	}
	return f.Settings.Set(ctx, key, value, at)
}

func TestResumeCryptoAgent(t *testing.T) {
	t.Run("clean: resumes", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.cryptoReady(t)
		ae.setCryptoAgent(t, domain.AgentRunning)
		outs, err := ae.svc.ResumeAgents(ae.ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(outs, func(o ResumeOutcome) bool { return o.Kind == domain.AgentCrypto })
		if len(outs) != 2 || i < 0 || outs[i].State != domain.AgentRunning || outs[i].Reason != "" {
			t.Fatalf("outcomes = %+v", outs)
		}
		if !slices.Contains(ae.eventKinds(t), "agent.crypto_resumed") {
			t.Fatal("no resumed event")
		}
	})
	t.Run("lever off: paused with an alert", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.cryptoReady(t)
		ae.setAgent(t, domain.AgentStopped)
		ae.setCryptoAgent(t, domain.AgentRunning)
		if err := ae.store.Settings().Set(ae.ctx, cryptoLeverKey(ae.a.ID), cryptoLeverOff, ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
		outs, err := ae.svc.ResumeAgents(ae.ctx)
		if err != nil || len(outs) != 1 || outs[0].Kind != domain.AgentCrypto || outs[0].State != domain.AgentPaused || !strings.Contains(outs[0].Reason, "lever") {
			t.Fatalf("outcomes = %+v %v", outs, err)
		}
		if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentPaused || !slices.Contains(ae.eventKinds(t), "agent.crypto_resume_refused") {
			t.Fatalf("state %s, events %v", got, ae.eventKinds(t))
		}
	})
	t.Run("crypto kill latched: killed", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.cryptoReady(t)
		ae.setAgent(t, domain.AgentStopped)
		ae.setCryptoAgent(t, domain.AgentRunning)
		ae.svc.rt.latchKill(cryptoLatchKey(ae.a.ID))
		outs, err := ae.svc.ResumeAgents(ae.ctx)
		if err != nil || len(outs) != 1 || outs[0].State != domain.AgentKilled {
			t.Fatalf("outcomes = %+v %v", outs, err)
		}
	})
}

func TestCryptoLever(t *testing.T) {
	ae := newAgentEnv(t)
	v, err := ae.svc.CryptoLever(ae.ctx, ae.admin, ae.a.ID)
	if err != nil || v.On || !v.CanEdit {
		t.Fatalf("default = %+v %v", v, err)
	}
	op := ae.shared(t, "op", domain.RoleOperator, domain.AccessTrade)
	for name, p := range map[string]Principal{"API key": apiKey(ae.admin), "not the owner": op} {
		if _, err := ae.svc.SetCryptoLever(ae.ctx, p, ae.a.ID, true); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if v, err := ae.svc.CryptoLever(ae.ctx, op, ae.a.ID); err != nil || v.CanEdit || v.EditBlocked == "" {
		t.Fatalf("operator's view = %+v %v", v, err)
	}
	if v, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, true); err != nil || !v.On {
		t.Fatalf("on = %+v %v", v, err)
	}
	if !ae.audited("crypto.lever_changed") || !slices.Contains(ae.eventKinds(t), "crypto.lever_changed") {
		t.Fatal("no audit or event")
	}
	// off stops a running crypto agent; its positions are still the supervisor's
	ae.cryptoReady(t)
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	if v, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, false); err != nil || v.On {
		t.Fatalf("off = %+v %v", v, err)
	}
	if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentStopped {
		t.Fatalf("crypto agent after the lever off = %s", got)
	}
	if ae.svc.agentState(ae.ctx, ae.a.ID) != domain.AgentRunning {
		t.Fatal("the share agent was stopped too")
	}
	if !ae.audited("agent.crypto_stop") {
		t.Fatal("the stop is not audited")
	}
	// a killed crypto agent stays killed
	ae.setCryptoAgent(t, domain.AgentKilled)
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentKilled {
		t.Fatalf("killed crypto agent became %s", got)
	}
	// an unreadable lever reads as off
	ae.svc.d.Store = failingKeyStore{Store: ae.svc.d.Store, key: cryptoLeverKey(ae.a.ID)}
	if v, err := ae.svc.CryptoLever(ae.ctx, ae.admin, ae.a.ID); err != nil || v.On {
		t.Fatalf("unreadable = %+v %v", v, err)
	}
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, true); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("unwritable = %v", err)
	}
}

func TestKillCryptoClosesCryptoOnly(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoReady(t)
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	share := ae.openAsset(t, instNYSE, domain.AssetShare)
	coin := ae.openAsset(t, instBTC, domain.AssetCrypto)
	sharePending := ae.pendingAsset(t, instASX, "")
	coinPending := ae.pendingAsset(t, instBTC, domain.AssetCrypto)
	op := apiKey(ae.shared(t, "op", domain.RoleOperator, domain.AccessTrade)) // OD11: a kill may use an API key
	rep, err := ae.svc.KillCrypto(ae.ctx, op, ae.a.ID, "too volatile")
	if err != nil || len(rep.Errors) > 0 || rep.Already {
		t.Fatalf("kill = %+v %v", rep, err)
	}
	if rep.Closing != 1 || rep.Cancelled != 1 || ae.b.Closes != 1 || ae.b.Cancels != 1 {
		t.Fatalf("report %+v, broker closes %d cancels %d", rep, ae.b.Closes, ae.b.Cancels)
	}
	closes, cancels := 0, 0
	for _, o := range ae.openOrders(t) {
		switch {
		case o.Kind == domain.OrderClose && o.PositionID == coin.PositionID && o.Asset == domain.AssetCrypto:
			closes++
		case o.Kind == domain.OrderClose:
			t.Fatalf("a share was closed: %+v", o)
		}
	}
	os, _ := ae.store.Orders().List(ae.ctx, ae.a.ID, 100)
	for _, o := range os {
		if o.Kind == domain.OrderCancel {
			if o.TargetOrderID != coinPending.EtoroOrderID || o.Asset != domain.AssetCrypto {
				t.Fatalf("cancelled the wrong order: %+v", o)
			}
			cancels++
		}
	}
	if cancels != 1 || ae.order(t, sharePending.RequestID).State != domain.OrderPending {
		t.Fatalf("cancels %d, share order %s", cancels, ae.order(t, sharePending.RequestID).State)
	}
	if closes != 1 {
		t.Fatalf("%d crypto closes", closes)
	}
	if _, err := ae.store.AgentPositions().Get(ae.ctx, ae.a.ID, share.PositionID); err != nil {
		t.Fatal(err)
	}
	// the account is not killed: the share agent runs on; risk state untouched
	if ae.svc.agentState(ae.ctx, ae.a.ID) != domain.AgentRunning || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) != domain.AgentKilled {
		t.Fatal("wrong agent states")
	}
	if killed, err := ae.svc.isKilled(ae.ctx, ae.a.ID); killed || err != nil {
		t.Fatalf("account killed = %v %v", killed, err)
	}
	if rs, err := ae.store.RiskStates().Get(ae.ctx, ae.a.ID); err == nil && rs.State.Killed {
		t.Fatal("risk state killed")
	}
	if !ae.audited("agent.crypto_kill") || !slices.Contains(ae.eventKinds(t), "agent.crypto_killed") || slices.Contains(ae.eventKinds(t), "agent.killed") {
		t.Fatalf("events %v", ae.eventKinds(t))
	}
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("start after the crypto kill: %v", err)
	}
	// killing again flattens again and announces nothing new
	rep, err = ae.svc.KillCrypto(ae.ctx, ae.admin, ae.a.ID, "")
	if err != nil || !rep.Already {
		t.Fatalf("second kill = %+v %v", rep, err)
	}
	n := 0
	for _, k := range ae.eventKinds(t) {
		if k == "agent.crypto_killed" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d crypto kill events", n)
	}
	noViolations(t, ae.b)
}

func TestKillCryptoUnknownClassLeftToTheAccountKill(t *testing.T) {
	x := newExecEnv(t)
	ap := x.openAsset(t, instNYSE, "")
	ap.Asset = "bond"
	var rep KillReport
	// the store refuses to write an unknown class: feed it to flatten as a read would return it
	x.svc.d.Store = unknownAssetStore{Store: x.svc.d.Store, ap: ap}
	x.svc.flatten(x.ctx, x.a, domain.ExitKilled, "test", &rep, domain.AssetCrypto)
	if rep.Closing != 0 || len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "unknown asset class") {
		t.Fatalf("report = %+v", rep)
	}
}

// unknownAssetStore lists one open agent position as the store has it (an unknown class).
type unknownAssetStore struct {
	ports.Store
	ap domain.AgentPosition
}

func (u unknownAssetStore) AgentPositions() ports.AgentPositions {
	return unknownAssetPositions{AgentPositions: u.Store.AgentPositions(), ap: u.ap}
}

type unknownAssetPositions struct {
	ports.AgentPositions
	ap domain.AgentPosition
}

func (u unknownAssetPositions) ListOpen(context.Context, string) ([]domain.AgentPosition, error) {
	return []domain.AgentPosition{u.ap}, nil
}

func TestAccountKillStopsBoth(t *testing.T) {
	t.Run("manual kill", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.cryptoReady(t)
		if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
			t.Fatal(err)
		}
		ae.openAsset(t, instNYSE, domain.AssetShare)
		ae.openAsset(t, instBTC, domain.AssetCrypto)
		rep, err := ae.svc.Kill(ae.ctx, ae.admin, ae.a.ID, "")
		if err != nil || rep.Closing != 2 {
			t.Fatalf("kill = %+v %v", rep, err)
		}
		if ae.svc.agentState(ae.ctx, ae.a.ID) != domain.AgentKilled || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) != domain.AgentStopped {
			t.Fatal("wrong agent states")
		}
		if !ae.audited("agent.crypto_stop") {
			t.Fatal("the crypto stop is not audited")
		}
		if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("crypto start while the account is killed: %v", err)
		}
	})
	t.Run("drawdown trip, crypto paused", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setCryptoAgent(t, domain.AgentPaused)
		if err := ae.svc.trip(ae.ctx, ae.a, "drawdown", ""); err != nil {
			t.Fatal(err)
		}
		if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentStopped {
			t.Fatalf("crypto agent = %s", got)
		}
	})
	t.Run("a killed crypto agent stays killed", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setCryptoAgent(t, domain.AgentKilled)
		if _, err := ae.svc.Kill(ae.ctx, ae.admin, ae.a.ID, ""); err != nil {
			t.Fatal(err)
		}
		if got := ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto); got != domain.AgentKilled {
			t.Fatalf("crypto agent = %s", got)
		}
	})
	t.Run("the crypto stop cannot be stored: the kill reports it", func(t *testing.T) {
		ae := newAgentEnv(t)
		ae.setCryptoAgent(t, domain.AgentRunning)
		ae.svc.d.Store = failingCryptoWrite{Store: ae.svc.d.Store, key: agentStateKeyOf(ae.a.ID, domain.AgentCrypto)}
		if _, err := ae.svc.Kill(ae.ctx, ae.admin, ae.a.ID, ""); err == nil || !strings.Contains(err.Error(), "crypto agent") {
			t.Fatalf("kill = %v", err)
		}
		if killed, _ := ae.svc.isKilled(ae.ctx, ae.a.ID); !killed {
			t.Fatal("the account kill was not stored")
		}
	})
}

// failingCryptoWrite fails only writes of one settings key (reads work).
type failingCryptoWrite struct {
	ports.Store
	key string
}

func (f failingCryptoWrite) Settings() ports.Settings {
	return failingWrite{Settings: f.Store.Settings(), key: f.key}
}

type failingWrite struct {
	ports.Settings
	key string
}

func (f failingWrite) Set(ctx context.Context, key, value string, at time.Time) error {
	if key == f.key {
		return fmt.Errorf("settings down: %w", domain.ErrUnavailable)
	}
	return f.Settings.Set(ctx, key, value, at)
}

func TestResetCryptoKillPhrase(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoReady(t)
	if _, err := ae.svc.ResetCryptoKill(ae.ctx, ae.admin, ae.a.ID, CryptoResetPhrase(ae.a.Name)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reset while not killed: %v", err)
	}
	if _, err := ae.svc.KillCrypto(ae.ctx, ae.admin, ae.a.ID, ""); err != nil {
		t.Fatal(err)
	}
	op := ae.shared(t, "op", domain.RoleOperator, domain.AccessTrade)
	tests := []struct {
		name    string
		p       Principal
		confirm string
		want    error
	}{
		{"operator", op, CryptoResetPhrase(ae.a.Name), domain.ErrForbidden},
		{"API key", apiKey(ae.admin), CryptoResetPhrase(ae.a.Name), domain.ErrForbidden},
		{"the account kill's phrase", ae.admin, ResetPhrase(ae.a.Name), domain.ErrInvalid},
		{"wrong name", ae.admin, "RESET CRYPTO other", domain.ErrInvalid},
		{"empty", ae.admin, "", domain.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ae.svc.ResetCryptoKill(ae.ctx, tt.p, ae.a.ID, tt.confirm); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) != domain.AgentKilled {
				t.Fatal("reset anyway")
			}
		})
	}
	st, err := ae.svc.ResetCryptoKill(ae.ctx, ae.admin, ae.a.ID, "  "+CryptoResetPhrase(ae.a.Name)+" ")
	if err != nil || st.State != domain.AgentStopped || st.Kind != domain.AgentCrypto {
		t.Fatalf("reset = %+v %v", st, err)
	}
	if ae.svc.rt.killLatched(cryptoLatchKey(ae.a.ID)) || !ae.audited("agent.crypto_kill_reset") {
		t.Fatal("latch kept or not audited")
	}
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatalf("start after the reset: %v", err)
	}
}

func TestSuperviseCryptoKilled(t *testing.T) {
	for _, unreadable := range []bool{false, true} {
		t.Run(fmt.Sprintf("portfolio unreadable %t", unreadable), func(t *testing.T) {
			x := supEnv(t, agentStart)
			x.cryptoCoin(t)
			share := x.openAsset(t, instNYSE, domain.AssetShare)
			coin := x.openAsset(t, instBTC, domain.AssetCrypto)
			sharePending := x.pendingAsset(t, instASX, domain.AssetShare)
			coinPending := x.pendingAsset(t, instBTC, domain.AssetCrypto)
			if rep := x.supervise(t); rep.CryptoKilled || len(rep.Exits) != 0 || rep.Cancelled != 0 {
				t.Fatalf("before the kill: %+v", rep)
			}
			x.setCryptoAgent(t, domain.AgentKilled)
			if unreadable {
				x.b.PortfolioErr = fmt.Errorf("portfolio down: %w", domain.ErrUnavailable)
			}
			rep := x.supervise(t)
			if !rep.CryptoKilled || rep.Killed || len(rep.Exits) != 1 || rep.Exits[0].PositionID != coin.PositionID || rep.Exits[0].Reason != domain.ExitKilled {
				t.Fatalf("pass = %+v", rep)
			}
			if rep.Closing != 1 || x.b.Closes != 1 || rep.Cancelled != 1 {
				t.Fatalf("closes %d cancels %d: %+v", x.b.Closes, rep.Cancelled, rep)
			}
			if x.order(t, sharePending.RequestID).State != domain.OrderPending {
				t.Fatal("a share order was cancelled")
			}
			os, _ := x.store.Orders().List(x.ctx, x.a.ID, 100)
			for _, o := range os {
				if o.Kind == domain.OrderCancel && o.TargetOrderID != coinPending.EtoroOrderID {
					t.Fatalf("cancelled %+v", o)
				}
				if o.Kind == domain.OrderClose && o.PositionID == share.PositionID {
					t.Fatalf("closed the share: %+v", o)
				}
			}
		})
	}
}

func TestForceCloseIncludesCrypto(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoReady(t)
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	ae.openAsset(t, instNYSE, domain.AssetShare)
	ae.openAsset(t, instBTC, domain.AssetCrypto)
	rep, err := ae.svc.ForceClose(ae.ctx, ae.admin, ae.a.ID, adminPassword)
	if err != nil || rep.Closing != 2 || ae.b.Closes != 2 {
		t.Fatalf("force close = %+v %v", rep, err)
	}
	if ae.svc.agentState(ae.ctx, ae.a.ID) != domain.AgentStopped || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) != domain.AgentStopped {
		t.Fatal("an agent still runs")
	}
}

func TestPlaceEntryPersistsAssetBeforeSend(t *testing.T) {
	x := newExecEnv(t)
	x.cryptoCoin(t)
	var seen []domain.Order
	x.b.OnOpen = func(ctx context.Context, in domain.OrderIntent) error {
		o, err := x.store.Orders().Get(ctx, in.RequestID)
		if err != nil {
			return err
		}
		seen = append(seen, o)
		if o.Asset != in.Asset {
			return fmt.Errorf("stored %q, sent %q", o.Asset, in.Asset)
		}
		return fakes.RequireOrderRow(x.store.Orders())(ctx, in)
	}
	r := x.entry(domain.Long)
	r.Instrument, r.Asset = instBTC, domain.AssetCrypto
	o, err := x.svc.placeEntry(x.ctx, x.a, r, domain.DefaultRiskLimits)
	if err != nil || o.State != domain.OrderFilled || o.Asset != domain.AssetCrypto {
		t.Fatalf("open = %+v %v", o, err)
	}
	if len(seen) != 1 || seen[0].Asset != domain.AssetCrypto || seen[0].State != domain.OrderSent {
		t.Fatalf("the broker saw %+v", seen)
	}
	noViolations(t, x.b)
	ap, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, o.PositionID)
	if err != nil || ap.Asset != domain.AssetCrypto {
		t.Fatalf("position = %+v %v", ap, err)
	}
	// the portfolio read for an entry carries the class cactusTrade stored
	pf, err := x.b.Portfolio(ports.WithAccount(x.ctx, x.a))
	if err != nil {
		t.Fatal(err)
	}
	pf, err = x.svc.withOwnAssets(x.ctx, x.a, pf, true)
	if err != nil || len(pf.Positions) != 1 || pf.Positions[0].Asset != domain.AssetCrypto {
		t.Fatalf("portfolio = %+v %v", pf, err)
	}
	// the close copies it
	x.clock.Advance(fillVisibleAfter)
	c, err := x.svc.closePosition(x.ctx, x.a, ap, "test", closePolls)
	if err != nil || x.order(t, c.RequestID).Asset != domain.AssetCrypto {
		t.Fatalf("close = %+v %v", c, err)
	}
	// a crypto short is refused before anything is stored or sent
	r = x.entry(domain.Short)
	r.Instrument, r.Asset = instBTC, domain.AssetCrypto
	opens := x.b.Opens
	if _, err := x.svc.placeEntry(x.ctx, x.a, r, domain.DefaultRiskLimits); !errors.Is(err, domain.ErrInvalid) || x.b.Opens != opens {
		t.Fatalf("crypto short = %v, opens %d", err, x.b.Opens-opens)
	}
	if _, err := x.store.Orders().Get(x.ctx, r.RequestID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("crypto short stored: %v", err)
	}
	// a share entry is stored and sent as a share, as before
	o, err = x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits)
	if err != nil || o.Asset.Norm() != domain.AssetShare {
		t.Fatalf("share = %+v %v", o, err)
	}
}

func TestWithOwnAssetsUnknownClassRefuses(t *testing.T) {
	x := newExecEnv(t)
	ap := x.openAsset(t, instNYSE, "")
	ap.Asset = "bond"
	x.svc.d.Store = unknownAssetStore{Store: x.svc.d.Store, ap: ap}
	pf, err := x.b.Portfolio(ports.WithAccount(x.ctx, x.a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.svc.withOwnAssets(x.ctx, x.a, pf, true); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if r, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || r.OK || !strings.Contains(r.Reason, "unknown asset class") {
		t.Fatalf("reconcile = %+v %v", r, err)
	}
	// knownAsset never copies an unknown class onto a close
	if knownAsset("bond") != "" || knownAsset(domain.AssetCrypto) != domain.AssetCrypto {
		t.Fatal("knownAsset")
	}
}

// adoptable stores a crypto or share open order that eToro filled and whose fill (position
// 4242, stored on the order from its own lookup) was never recorded as an agent position, and
// puts its position in the portfolio (review B2): reconciliation adopts it, proved by the
// stored position id (R97-a).
func (x *execEnv) adoptable(t *testing.T, inst domain.InstrumentID, asset domain.AssetClass) domain.Order {
	t.Helper()
	spec := openSpec(inst)
	spec.Asset, spec.PositionID = asset, 4242
	o := x.storedOrder(t, spec, x.clock.Now().Add(-3*time.Minute), domain.OrderFilled)
	x.b.Positions = append(x.b.Positions, domain.Position{
		ID: 4242, Instrument: inst, OpenRate: 100_000_000, Amount: o.Amount, RealAsset: true, Long: true, Leverage: 1,
		StopLossRate: 97_000_000, OpenedAt: x.clock.Now().Add(-2 * time.Minute),
	})
	return o
}

func TestReconcileAdoptCrypto(t *testing.T) {
	tests := []struct {
		name  string
		inst  domain.InstrumentID
		asset domain.AssetClass
		want  domain.AssetClass
		ok    bool
	}{
		{"a coin from the cache", instBTC, domain.AssetCrypto, domain.AssetCrypto, true},
		{"a share from the cache", instNYSE, "", domain.AssetShare, true},
		{"the order says share, the instrument is a coin", instBTC, domain.AssetShare, domain.AssetCrypto, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newExecEnv(t)
			x.cryptoCoin(t)
			o := x.adoptable(t, tt.inst, tt.asset)
			r, err := x.svc.Reconcile(x.ctx, x.a.ID)
			if err != nil || r.OK != tt.ok {
				t.Fatalf("reconcile = %+v %v", r, err)
			}
			ap, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, 4242)
			if err != nil || ap.OpenRequestID != o.RequestID || ap.Asset.Norm() != tt.want {
				t.Fatalf("adopted = %+v %v", ap, err)
			}
			if x.b.Opens+x.b.Closes+x.b.Cancels != 0 {
				t.Fatal("reconciliation sent something")
			}
		})
	}
	t.Run("not cached: eToro's metadata", func(t *testing.T) {
		x := newExecEnv(t)
		x.svc.d.Market = &fakes.Broker{Known: map[domain.InstrumentID]domain.Instrument{555: {ID: 555, Symbol: "ETH", Type: "Crypto", ExchangeID: 8}}}
		x.adoptable(t, 555, domain.AssetCrypto)
		r, err := x.svc.Reconcile(x.ctx, x.a.ID)
		ap, aerr := x.store.AgentPositions().Get(x.ctx, x.a.ID, 4242)
		if err != nil || !r.OK || aerr != nil || ap.Asset != domain.AssetCrypto {
			t.Fatalf("reconcile = %+v %v, adopted %+v %v", r, err, ap, aerr)
		}
	})
}

func TestReconcileUnknownClassFailsClosed(t *testing.T) {
	for _, withMarket := range []bool{false, true} {
		t.Run(fmt.Sprintf("market data %t", withMarket), func(t *testing.T) {
			x := supEnv(t, agentStart)
			if withMarket {
				x.svc.d.Market = &countingMarket{}
			} else {
				x.svc.d.Market = nil
			}
			o := x.adoptable(t, 555, domain.AssetCrypto) // not cached, and eToro cannot say
			r, err := x.svc.Reconcile(x.ctx, x.a.ID)
			if err != nil || r.OK || !strings.Contains(r.Reason, "asset class") {
				t.Fatalf("reconcile = %+v %v", r, err)
			}
			// adopted all the same, with the class stored with its order: exits work
			ap, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, 4242)
			if err != nil || ap.OpenRequestID != o.RequestID || ap.Asset != domain.AssetCrypto {
				t.Fatalf("adopted = %+v %v", ap, err)
			}
			// no entry: the executor refuses while unreconciled
			if _, err := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatalf("entry = %v", err)
			}
			// exits still work: a kill closes it
			var rep KillReport
			x.svc.flatten(x.ctx, x.a, domain.ExitKilled, "test", &rep, domain.AssetCrypto)
			if rep.Closing != 1 {
				t.Fatalf("flatten = %+v", rep)
			}
		})
	}
}

func TestResetAllDataRefusesACryptoAgent(t *testing.T) {
	for _, st := range []domain.AgentState{domain.AgentRunning, domain.AgentPaused} {
		t.Run(string(st), func(t *testing.T) {
			r := newResetEnv(t)
			r.setCryptoAgent(t, st)
			_, err := r.reset(t)
			if !errors.Is(err, domain.ErrConflict) || strings.Join(failedCheck(err), ",") != domain.CheckResetAgents {
				t.Fatalf("err = %v, failed %v", err, failedCheck(err))
			}
			if r.store.ResetCalls != 0 {
				t.Fatal("wiped")
			}
		})
	}
	t.Run("unreadable crypto state refuses", func(t *testing.T) {
		r := newResetEnv(t)
		r.svc.d.Store = failingKeyStore{Store: r.svc.d.Store, key: agentStateKeyOf(r.a.ID, domain.AgentCrypto)}
		if _, err := r.reset(t); err == nil || r.store.ResetCalls != 0 {
			t.Fatalf("reset = %v", err)
		}
	})
}

func TestBusier(t *testing.T) {
	tests := []struct{ a, b, want domain.AgentState }{
		{domain.AgentStopped, domain.AgentRunning, domain.AgentRunning},
		{domain.AgentKilled, domain.AgentPaused, domain.AgentPaused},
		{domain.AgentPaused, domain.AgentRunning, domain.AgentRunning},
		{domain.AgentKilled, domain.AgentStopped, domain.AgentKilled},
		{domain.AgentStopped, domain.AgentKilled, domain.AgentStopped},
	}
	for _, tt := range tests {
		if got := busier(tt.a, tt.b); got != tt.want {
			t.Fatalf("busier(%s, %s) = %s", tt.a, tt.b, got)
		}
	}
}

func TestDeleteAccountWaitsForTheCryptoAgent(t *testing.T) {
	ae := newAgentEnv(t)
	ae.setAgent(t, domain.AgentStopped)
	ae.setCryptoAgent(t, domain.AgentRunning)
	err := ae.svc.DeleteAccount(ae.ctx, ae.admin, ae.a.ID, passwordOf(ae.admin))
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "crypto agent") {
		t.Fatalf("delete = %v", err)
	}
	ae.svc.d.Store = failingKeyStore{Store: ae.svc.d.Store, key: agentStateKeyOf(ae.a.ID, domain.AgentCrypto)}
	if err := ae.svc.DeleteAccount(ae.ctx, ae.admin, ae.a.ID, passwordOf(ae.admin)); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("delete with the crypto state unreadable = %v", err)
	}
}
