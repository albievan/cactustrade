package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestDeployCheck is R58 (D50): a deploy waits while an account is trading (an order in
// flight; or a running agent with an open market on its watchlist or an open position).
func TestDeployCheck(t *testing.T) {
	ae := newAgentEnv(t) // "Demo": running, AAPL (NYSE) on the watchlist, 15:00 UTC on a Monday
	check := func() DeployCheck {
		t.Helper()
		c, err := CheckDeploy(ae.ctx, ae.store, ae.svc.d.Calendar, ae.clock)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := check()
	if !c.Busy || c.Checked != 1 || len(c.Reasons) != 1 || !strings.Contains(c.Reasons[0], "the agent is running and NYSE is open until 21:00 UTC") {
		t.Fatalf("running in session = %+v", c)
	}
	// paused, nothing in flight: a deploy may go ahead
	if _, err := ae.svc.PauseAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	if c := check(); c.Busy {
		t.Fatalf("paused = %+v", c)
	}
	// running after the close, nothing open: may go ahead
	if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	ae.clock.Advance(7 * time.Hour) // 22:00 UTC: NYSE closed
	if c := check(); c.Busy {
		t.Fatalf("running, markets closed = %+v", c)
	}
	// running with an open position, markets closed: waits
	ae.openPosition(t, instNYSE, domain.Long)
	if c := check(); !c.Busy || !strings.Contains(c.Reasons[0], "running with 1 open position") {
		t.Fatalf("open position = %+v", c)
	}
	// an order in flight holds the deploy back even with the agent stopped
	if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	o, err := domain.NewOrder(domain.Order{
		RequestID: "00000000-0000-4000-9000-000000000001", AccountID: ae.a.ID, Mode: domain.ModeDemo, Kind: domain.OrderOpen,
		Direction: domain.Long, Instrument: instASX, Amount: 100_00, Entry: 100_000_000, StopLoss: 97_000_000,
	}, ae.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.store.Orders().Create(ae.ctx, o); err != nil {
		t.Fatal(err)
	}
	if c := check(); !c.Busy || !strings.Contains(c.Reasons[0], "1 order still in flight") {
		t.Fatalf("order in flight = %+v", c)
	}
}

type brokenCalendar struct{}

func (brokenCalendar) Session(domain.Market, time.Time) (time.Time, time.Time, bool, error) {
	return time.Time{}, time.Time{}, false, errors.New("no calendar data")
}

// TestDeployCheckFailsClosed: what cannot be read counts as trading.
func TestDeployCheckFailsClosed(t *testing.T) {
	ae := newAgentEnv(t)
	c, err := CheckDeploy(ae.ctx, ae.store, brokenCalendar{}, ae.clock)
	if err != nil || !c.Busy || !strings.Contains(c.Reasons[0], "NYSE's session cannot be read") {
		t.Fatalf("broken calendar = %+v %v", c, err)
	}
	if c, err := CheckDeploy(ae.ctx, ae.store, nil, ae.clock); err != nil || !c.Busy || !strings.Contains(c.Reasons[0], "no market calendar") {
		t.Fatalf("no calendar = %+v %v", c, err)
	}
}
