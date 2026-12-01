package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// failingOrders is a store whose open orders cannot be read.
type failingOrders struct{ ports.Store }

func (f failingOrders) Orders() ports.Orders { return failingOrdersRepo{f.Store.Orders()} }

type failingOrdersRepo struct{ ports.Orders }

func (failingOrdersRepo) ListOpen(context.Context, string) ([]domain.Order, error) {
	return nil, errors.New("database down")
}

// R69: a share in use (an open position of cactusTrade, or an order of it in flight) stays on
// the watchlist; the list says why; once nothing is open it can go; unreadable = in use.
func TestRemoveFromWatchlistInUse(t *testing.T) {
	ae := newAgentEnv(t, instNYSE, instLSE, instASX)
	ap := ae.openPosition(t, instNYSE, domain.Long)
	ae.pendingAtBroker(t, 1) // an order in flight in instASX

	err := ae.svc.RemoveFromWatchlist(ae.ctx, ae.admin, instNYSE)
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "in use and was not removed: cactusTrade holds 1 open position in it") {
		t.Fatalf("remove a share with a position = %v", err)
	}
	if err := ae.svc.RemoveFromWatchlist(ae.ctx, ae.admin, instASX); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "1 order of cactusTrade in it is still in flight") {
		t.Fatalf("remove a share with an order in flight = %v", err)
	}
	es, err := ae.svc.WatchlistEntries(ae.ctx, ae.admin)
	if err != nil {
		t.Fatal(err)
	}
	why := map[domain.InstrumentID]string{}
	for _, e := range es {
		why[e.Instrument.ID] = e.InUse
	}
	if why[instNYSE] == "" || why[instASX] == "" || why[instLSE] != "" || len(es) != 3 {
		t.Fatalf("in use = %v (%d shares)", why, len(es))
	}
	// a share not in use goes
	if err := ae.svc.RemoveFromWatchlist(ae.ctx, ae.admin, instLSE); err != nil {
		t.Fatalf("remove a free share = %v", err)
	}
	// once the position is closed it can go
	ap.ClosedAt = ae.clock.Now()
	if err := ae.store.AgentPositions().Update(ae.ctx, ap); err != nil {
		t.Fatal(err)
	}
	if err := ae.svc.RemoveFromWatchlist(ae.ctx, ae.admin, instNYSE); err != nil {
		t.Fatalf("remove after the close = %v", err)
	}
	// what cannot be read counts as in use
	ae.svc.d.Store = failingOrders{ae.svc.d.Store}
	if err := ae.svc.RemoveFromWatchlist(ae.ctx, ae.admin, instASX); !errors.Is(err, domain.ErrUnavailable) || !strings.Contains(err.Error(), "was not removed") {
		t.Fatalf("remove while the orders cannot be read = %v", err)
	}
}
