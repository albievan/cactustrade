package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The review fixes of R96 (2026-12-05).

// failingGetStore fails only reads of one settings key (writes work).
type failingGetStore struct {
	ports.Store
	key string
}

func (f failingGetStore) Settings() ports.Settings {
	return failingGet{Settings: f.Store.Settings(), key: f.key}
}

type failingGet struct {
	ports.Settings
	key string
}

func (f failingGet) Get(ctx context.Context, key string) (string, error) {
	if key == f.key {
		return "", fmt.Errorf("settings down: %w", domain.ErrUnavailable)
	}
	return f.Settings.Get(ctx, key)
}

// storedCrypto is the crypto agent's state as stored (read past any failing fake).
func (x *execEnv) storedCrypto(t *testing.T) string {
	t.Helper()
	v, err := x.store.Settings().Get(x.ctx, agentStateKeyOf(x.a.ID, domain.AgentCrypto))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestCryptoStoppedWhenItsStateIsUnreadable (review major 1): the account kill, a force close
// and the kill's reset write the crypto agent stopped even when its state cannot be read, and
// report it; after the reset nothing reopens it on the next tick.
func TestCryptoStoppedWhenItsStateIsUnreadable(t *testing.T) {
	tests := []struct {
		name string
		stop func(t *testing.T, ce *cryptoTickEnv) error
	}{
		{"account kill", func(t *testing.T, ce *cryptoTickEnv) error {
			_, err := ce.svc.Kill(ce.ctx, ce.admin, ce.a.ID, "")
			return err
		}},
		{"drawdown trip", func(t *testing.T, ce *cryptoTickEnv) error {
			return ce.svc.trip(ce.ctx, ce.a, "drawdown", "")
		}},
		{"force close", func(t *testing.T, ce *cryptoTickEnv) error {
			_, err := ce.svc.ForceClose(ce.ctx, ce.admin, ce.a.ID, adminPassword)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ce := newCryptoTickEnv(t)
			if got := ce.storedCrypto(t); got != string(domain.AgentRunning) {
				t.Fatalf("crypto agent = %s", got)
			}
			orig := ce.svc.d.Store
			ce.svc.d.Store = failingGetStore{Store: orig, key: agentStateKeyOf(ce.a.ID, domain.AgentCrypto)}
			if err := tt.stop(t, ce); err == nil || !strings.Contains(err.Error(), "crypto agent") {
				t.Fatalf("err = %v, want the unread crypto state reported", err)
			}
			ce.svc.d.Store = orig
			if got := ce.storedCrypto(t); got != string(domain.AgentStopped) {
				t.Fatalf("crypto agent = %s, want stopped", got)
			}
			if !ce.audited("agent.crypto_stop") {
				t.Fatal("the crypto stop is not audited")
			}
			if killed, _ := ce.svc.isKilled(ce.ctx, ce.a.ID); killed {
				if _, err := ce.svc.ResetKill(ce.ctx, ce.admin, ce.a.ID, ResetPhrase(ce.a.Name)); err != nil {
					t.Fatal(err)
				}
			}
			ce.setAgent(t, domain.AgentRunning) // the share agent is started again by hand
			opens := len(ce.b.Intents)
			tr := ce.tick(t)
			if tr.CryptoPass {
				t.Fatalf("the crypto pass ran: %+v", tr)
			}
			for _, in := range ce.b.Intents[opens:] {
				if in.Instrument == instBTC {
					t.Fatalf("a coin was bought after the stop: %+v", in)
				}
			}
		})
	}
}

// TestResetKillStopsTheCryptoAgent (review major 1): the account kill's reset moves a crypto
// agent left running (a kill that could neither read nor write its state) to stopped; when its
// state cannot be read, nothing is reset; a killed crypto agent stays killed.
func TestResetKillStopsTheCryptoAgent(t *testing.T) {
	t.Run("left running: stopped by the reset, no crypto pass after it", func(t *testing.T) {
		ce := newCryptoTickEnv(t)
		key := agentStateKeyOf(ce.a.ID, domain.AgentCrypto)
		orig := ce.svc.d.Store
		ce.svc.d.Store = failingKeyStore{Store: orig, key: key}
		if _, err := ce.svc.Kill(ce.ctx, ce.admin, ce.a.ID, ""); err == nil {
			t.Fatal("the kill did not report the crypto agent")
		}
		ce.svc.d.Store = orig
		if got := ce.storedCrypto(t); got != string(domain.AgentRunning) {
			t.Fatalf("crypto agent = %s (the test needs it left running)", got)
		}
		st, err := ce.svc.ResetKill(ce.ctx, ce.admin, ce.a.ID, ResetPhrase(ce.a.Name))
		if err != nil || st.State != domain.AgentStopped {
			t.Fatalf("reset = %+v %v", st, err)
		}
		if got := ce.storedCrypto(t); got != string(domain.AgentStopped) {
			t.Fatalf("crypto agent = %s after the reset", got)
		}
		if ce.svc.anyAgentRunning(ce.ctx, ce.a) {
			t.Fatal("an agent runs after the reset")
		}
		ce.setAgent(t, domain.AgentRunning)
		if tr := ce.tick(t); tr.CryptoPass {
			t.Fatalf("the crypto pass ran: %+v", tr)
		}
	})
	t.Run("crypto state unreadable: nothing is reset", func(t *testing.T) {
		ce := newCryptoTickEnv(t)
		if _, err := ce.svc.Kill(ce.ctx, ce.admin, ce.a.ID, ""); err != nil {
			t.Fatal(err)
		}
		orig := ce.svc.d.Store
		ce.svc.d.Store = failingGetStore{Store: orig, key: agentStateKeyOf(ce.a.ID, domain.AgentCrypto)}
		if _, err := ce.svc.ResetKill(ce.ctx, ce.admin, ce.a.ID, ResetPhrase(ce.a.Name)); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("reset = %v", err)
		}
		ce.svc.d.Store = orig
		if killed, _ := ce.svc.isKilled(ce.ctx, ce.a.ID); !killed {
			t.Fatal("the kill switch was reset")
		}
		if got := ce.storedCrypto(t); got != string(domain.AgentStopped) {
			t.Fatalf("crypto agent = %s", got)
		}
	})
	t.Run("a killed crypto agent stays killed", func(t *testing.T) {
		ce := newCryptoTickEnv(t)
		if _, err := ce.svc.KillCrypto(ce.ctx, ce.admin, ce.a.ID, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := ce.svc.Kill(ce.ctx, ce.admin, ce.a.ID, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := ce.svc.ResetKill(ce.ctx, ce.admin, ce.a.ID, ResetPhrase(ce.a.Name)); err != nil {
			t.Fatal(err)
		}
		if got := ce.storedCrypto(t); got != string(domain.AgentKilled) {
			t.Fatalf("crypto agent = %s", got)
		}
	})
	t.Run("crypto kill latched, state unreadable: never written stopped", func(t *testing.T) {
		ce := newCryptoTickEnv(t)
		if _, err := ce.svc.KillCrypto(ce.ctx, ce.admin, ce.a.ID, ""); err != nil {
			t.Fatal(err)
		}
		orig := ce.svc.d.Store
		ce.svc.d.Store = failingGetStore{Store: orig, key: agentStateKeyOf(ce.a.ID, domain.AgentCrypto)}
		if _, err := ce.svc.Kill(ce.ctx, ce.admin, ce.a.ID, ""); err == nil {
			t.Fatal("the kill did not report the unread crypto state")
		}
		ce.svc.d.Store = orig
		if got := ce.storedCrypto(t); got != string(domain.AgentKilled) {
			t.Fatalf("crypto agent = %s", got)
		}
	})
}

// TestKillCryptoLeavesTheSharePassAlone (review minor 2): a crypto kill while the share pass
// is sending an entry does not cancel it; the crypto pass of that tick does not run.
func TestKillCryptoLeavesTheSharePassAlone(t *testing.T) {
	ce := newCryptoTickEnv(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var openErr error
	hook := ce.b.OnOpen
	ce.b.OnOpen = func(ctx context.Context, in domain.OrderIntent) error {
		if in.Instrument == instNYSE {
			close(entered)
			<-release
			openErr = ctx.Err()
		}
		if hook != nil {
			return hook(ctx, in)
		}
		return nil
	}
	done := make(chan AgentTrace)
	go func() {
		tr, _ := ce.svc.AgentTick(ce.ctx, ce.a.ID)
		done <- tr
	}()
	<-entered
	killed := make(chan error)
	go func() {
		_, err := ce.svc.KillCrypto(ce.ctx, ce.admin, ce.a.ID, "")
		killed <- err
	}()
	// The crypto kill is past its cancel once it is audited; it then waits for the entry lock.
	deadline := time.Now().Add(10 * time.Second)
	for !ce.audited("agent.crypto_kill") {
		if time.Now().After(deadline) {
			t.Fatal("the crypto kill did not get going")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	var tr AgentTrace
	select {
	case tr = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the tick did not end")
	}
	if err := <-killed; err != nil {
		t.Fatal(err)
	}
	if openErr != nil {
		t.Fatalf("the share entry's send was cancelled: %v", openErr)
	}
	if _, ok := ce.intentFor(instNYSE); !ok || tr.Entries != 1 {
		t.Fatalf("share entries %d: %+v", tr.Entries, tr)
	}
	if _, ok := ce.intentFor(instBTC); ok {
		t.Fatal("a coin was bought after the crypto kill")
	}
	if ce.svc.agentState(ce.ctx, ce.a.ID) != domain.AgentRunning {
		t.Fatal("the share agent was stopped")
	}
}

// TestHandHeldCryptoCountsAgainstTheCap (review minor 3): a coin held on the account but not
// opened by cactusTrade counts against the crypto cap; a position whose class cannot be read
// refuses crypto entries (fail closed) and leaves share entries alone.
func TestHandHeldCryptoCountsAgainstTheCap(t *testing.T) {
	tests := []struct {
		name      string
		held      domain.InstrumentID
		amount    domain.Cents
		capBp     domain.BasisPoints
		wantBTC   bool
		wantCheck string
	}{
		{"a hand-held coin uses up the cap", instETH, 100_00, 100, false, "no crypto allowance left"},
		{"a hand-held coin leaves room under a larger cap", instETH, 100_00, 1_000, true, ""},
		{"a hand-held share does not count", instASX, 5_000_00, 100, true, ""},
		{"an instrument nobody can classify refuses crypto", 777_777, 1_00, 1_000, false, "cannot be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ce := newCryptoTickEnv(t)
			ce.setLimitsBoth(t, func(l *domain.RiskLimits) { l.MaxCrypto = tt.capBp })
			ce.b.Positions = append(ce.b.Positions, domain.Position{
				ID: 9090, Instrument: tt.held, Amount: tt.amount, RealAsset: true, Long: true, Leverage: 1, OpenedAt: ce.clock.Now(),
			})
			tr := ce.tick(t)
			if _, share := ce.intentFor(instNYSE); !share {
				t.Fatalf("the share entry was refused: %+v", tr)
			}
			if _, btc := ce.intentFor(instBTC); btc != tt.wantBTC {
				t.Fatalf("BTC entered %t, want %t: %+v", btc, tt.wantBTC, tr)
			}
			if tt.wantCheck != "" {
				it, ok := traceOf(tr, instBTC)
				if !ok || !strings.Contains(lastCheck(it).Detail, tt.wantCheck) {
					t.Fatalf("BTC trace %+v, want %q", it, tt.wantCheck)
				}
			}
		})
	}
}

// TestSharePassRefusesCoins (review minor 4): an instrument that is crypto by its market or
// its type, found on the share watchlist, is never entered by the share pass.
func TestSharePassRefusesCoins(t *testing.T) {
	const inst domain.InstrumentID = 100_500
	tests := []struct {
		name string
		in   domain.Instrument
	}{
		{"a coin", domain.Instrument{Type: "Crypto", ExchangeID: domain.CryptoExchangeID, Market: domain.MarketCrypto}},
		{"the CRYPTO market only", domain.Instrument{Type: "Stocks", ExchangeID: 5, Market: domain.MarketCrypto}},
		{"type Crypto on the crypto exchange, market NYSE", domain.Instrument{Type: "Crypto", ExchangeID: domain.CryptoExchangeID, Market: domain.MarketNYSE}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := newAgentEnv(t)
			in := tt.in
			in.ID, in.Symbol, in.Name = inst, "SOL", "Solana"
			el := domain.Eligibility{Instrument: inst, RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}, CheckedAt: ae.clock.Now()}
			if err := ae.store.Instruments().Upsert(ae.ctx, in, el, ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
			ae.m.setQuote(inst, 99_990_000, 100_000_000)
			if err := ae.store.Watchlist().Add(ae.ctx, ae.a.ID, inst, "test", ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
			tr := ae.tick(t)
			if _, ok := ae.intentFor(inst); ok {
				t.Fatalf("the share pass bought a coin: %+v", tr)
			}
			it, ok := traceOf(tr, inst)
			if !ok || it.Kind != domain.AgentShares || !strings.Contains(lastCheck(it).Detail, "only the crypto agent trades it") {
				t.Fatalf("trace %+v", it)
			}
			if _, ok := ae.intentFor(instNYSE); !ok {
				t.Fatal("the share on the same watchlist was not entered")
			}
		})
	}
}
