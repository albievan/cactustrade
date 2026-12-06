package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// The crypto exits (R96 96.12; D88, D89): a crypto long is supervised like a share long in
// the CRYPTO session (01:00–22:00 UTC every day): flattened from 21:50 UTC at no loss, held at
// a loss with its stop (D84, announced), closed once back to no loss while the session trades
// (never while it is shut), and closed even at a loss when the account's lever says so (D85).
// The kill switch and a force close still close it at once.

// cryptoExitEnv opens a crypto long (BTC) and a share long (AAPL, NYSE) at 20:00 UTC.
type cryptoExitEnv struct {
	*execEnv
	coin, share domain.AgentPosition
}

var cryptoClose = time.Date(2026, 11, 23, 22, 0, 0, 0, time.UTC)

func newCryptoExitEnv(t *testing.T) *cryptoExitEnv {
	t.Helper()
	x := supEnv(t, cryptoClose.Add(-2*time.Hour))
	x.cryptoCoin(t)
	return &cryptoExitEnv{execEnv: x, coin: x.openAsset(t, instBTC, domain.AssetCrypto), share: x.openAsset(t, instNYSE, domain.AssetShare)}
}

func (x *cryptoExitEnv) setPnL(id int64, v domain.Cents) {
	for i := range x.b.Positions {
		if x.b.Positions[i].ID == id {
			x.b.Positions[i].UnrealisedPnL = v
		}
	}
}

func (x *cryptoExitEnv) isOpen(id int64) bool {
	for _, p := range x.b.Positions {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (x *cryptoExitEnv) at(t time.Time) { x.clock.Advance(t.Sub(x.clock.Now())) }

// exitOf returns the exit of position id in rep, if any.
func exitOf(rep SupervisorReport, id int64) (domain.Exit, bool) {
	for _, ex := range rep.Exits {
		if ex.PositionID == id {
			return ex, true
		}
	}
	return domain.Exit{}, false
}

// heldEvents counts the "kept open" events of the crypto long.
func (x *cryptoExitEnv) heldEvents(t *testing.T) int {
	t.Helper()
	mark := fmt.Sprintf("Position %d ", x.coin.PositionID)
	evs, err := x.store.Events().List(x.ctx, []string{x.a.ID}, 500)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Kind == "position.held" && strings.Contains(e.Detail, mark) {
			n++
		}
	}
	return n
}

// TestSuperviseCryptoFlatten: a crypto long at no loss is flattened from 21:50 UTC (the
// CRYPTO session's close − 10 min), not before.
func TestSuperviseCryptoFlatten(t *testing.T) {
	tests := []struct {
		name string
		pnl  domain.Cents
		at   time.Time
		want domain.ExitReason // "" = not closed
	}{
		{"21:49 at a gain: not yet", 500, cryptoClose.Add(-11 * time.Minute), ""},
		{"21:50 at a gain: flattened", 500, cryptoClose.Add(-10 * time.Minute), domain.ExitFlatten},
		{"21:50 at no loss: flattened", 0, cryptoClose.Add(-10 * time.Minute), domain.ExitFlatten},
		{"21:55 at a gain: flattened", 1, cryptoClose.Add(-5 * time.Minute), domain.ExitFlatten},
		{"15:00 at a gain: in session, kept", 500, cryptoClose.Add(-7 * time.Hour), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := supEnv(t, cryptoClose.Add(-8*time.Hour))
			x.cryptoCoin(t)
			coin := x.openAsset(t, instBTC, domain.AssetCrypto)
			e := &cryptoExitEnv{execEnv: x, coin: coin}
			e.setPnL(coin.PositionID, tt.pnl)
			e.at(tt.at)
			rep := x.supervise(t)
			ex, due := exitOf(rep, coin.PositionID)
			switch {
			case tt.want == "" && (due || !e.isOpen(coin.PositionID)):
				t.Fatalf("closed: %+v", rep)
			case tt.want != "" && (!due || ex.Reason != tt.want || e.isOpen(coin.PositionID)):
				t.Fatalf("exit %+v (due %t), want %s: %+v", ex, due, tt.want, rep)
			}
			noViolations(t, x.b)
		})
	}
}

// TestSuperviseCryptoHeldAtLoss (D84 for crypto): at 21:50 a losing crypto long is kept open
// with its stop and announced once; while the crypto session is shut (22:00–01:00 UTC) it is
// never closed, even back at no loss; the kill switch still closes it at once.
func TestSuperviseCryptoHeldAtLoss(t *testing.T) {
	x := newCryptoExitEnv(t)
	x.setPnL(x.coin.PositionID, -150)
	x.at(cryptoClose.Add(-10 * time.Minute))
	rep := x.supervise(t)
	if _, due := exitOf(rep, x.coin.PositionID); due || !x.isOpen(x.coin.PositionID) {
		t.Fatalf("losing crypto long closed at the flatten time: %+v", rep)
	}
	if n := x.heldEvents(t); n != 1 {
		t.Fatalf("held events = %d, want 1", n)
	}
	x.clock.Advance(SupervisorInterval)
	if rep := x.supervise(t); len(rep.Exits) != 0 || x.heldEvents(t) != 1 {
		t.Fatalf("second pass = %+v, held events %d", rep.Exits, x.heldEvents(t))
	}
	// the crypto session is shut: never closed, at a loss or back at no loss
	for _, at := range []time.Time{cryptoClose.Add(30 * time.Minute), cryptoClose.Add(150 * time.Minute)} {
		x.at(at)
		x.setPnL(x.coin.PositionID, 20)
		if rep := x.supervise(t); len(rep.Exits) != 0 || !x.isOpen(x.coin.PositionID) {
			t.Fatalf("at %s (shut): %+v", at, rep.Exits)
		}
	}
	// the account's kill switch closes it at once (and the share)
	if _, err := x.svc.persistKill(x.ctx, x.a.ID, "test", "", x.clock.Now()); err != nil {
		t.Fatal(err)
	}
	x.setPnL(x.coin.PositionID, -400)
	rep = x.supervise(t)
	if ex, due := exitOf(rep, x.coin.PositionID); !due || ex.Reason != domain.ExitKilled || x.isOpen(x.coin.PositionID) {
		t.Fatalf("kill = %+v", rep)
	}
	noViolations(t, x.b)
}

// TestSuperviseCryptoRecoveredInSession: a crypto long held past 22:00 at a loss is closed
// as recovered once it is back to no loss after the session opens again at 01:00 UTC, not
// while it is still at a loss.
func TestSuperviseCryptoRecoveredInSession(t *testing.T) {
	x := newCryptoExitEnv(t)
	x.setPnL(x.coin.PositionID, -150)
	x.at(cryptoClose.Add(-10 * time.Minute))
	if rep := x.supervise(t); len(rep.Exits) != 0 {
		t.Fatalf("flatten = %+v", rep.Exits)
	}
	// 00:59: still shut, at no loss: kept
	x.at(cryptoClose.Add(179 * time.Minute))
	x.setPnL(x.coin.PositionID, 10)
	if rep := x.supervise(t); len(rep.Exits) != 0 {
		t.Fatalf("00:59 = %+v", rep.Exits)
	}
	// 01:00:10: in session, at a loss: kept
	x.at(cryptoClose.Add(3*time.Hour + 10*time.Second))
	x.setPnL(x.coin.PositionID, -5)
	if rep := x.supervise(t); len(rep.Exits) != 0 {
		t.Fatalf("in session at a loss = %+v", rep.Exits)
	}
	// back to no loss: closed as recovered
	x.setPnL(x.coin.PositionID, 0)
	x.clock.Advance(SupervisorInterval)
	rep := x.supervise(t)
	if ex, due := exitOf(rep, x.coin.PositionID); !due || ex.Reason != domain.ExitRecovered || x.isOpen(x.coin.PositionID) {
		t.Fatalf("recovered = %+v", rep)
	}
	noViolations(t, x.b)
}

// TestSuperviseCryptoLeverCloseAtLoss (D85): with the lever on "close even at a loss" a
// losing crypto long is flattened at 21:50 UTC, and none is announced as held.
func TestSuperviseCryptoLeverCloseAtLoss(t *testing.T) {
	tests := []struct {
		name        string
		closeAtLoss bool
		wantClosed  bool
	}{
		{"hold (the default)", false, false},
		{"close even at a loss", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newCryptoExitEnv(t)
			if _, err := x.svc.SetLongExits(x.ctx, x.admin, tt.closeAtLoss); err != nil {
				t.Fatal(err)
			}
			x.setPnL(x.coin.PositionID, -150)
			x.at(cryptoClose.Add(-10 * time.Minute))
			rep := x.supervise(t)
			ex, due := exitOf(rep, x.coin.PositionID)
			switch {
			case tt.wantClosed && (!due || ex.Reason != domain.ExitFlatten || x.isOpen(x.coin.PositionID)):
				t.Fatalf("exit %+v: %+v", ex, rep)
			case !tt.wantClosed && (due || !x.isOpen(x.coin.PositionID)):
				t.Fatalf("closed: %+v", rep)
			}
			if held := x.heldEvents(t); (held > 0) == tt.wantClosed {
				t.Fatalf("held events %d", held)
			}
			noViolations(t, x.b)
		})
	}
}
