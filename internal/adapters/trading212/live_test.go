package trading212

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestT212LiveReadsGETOnly (R65.2, R97 97.15): the live reader reads a real Trading 212
// account on the live host with GETs only (the summary, positions, active orders, instrument
// list, history); it has no other method; it refuses a practice account before any request;
// and the client's own trading methods still refuse the real account before any request.
func TestT212LiveReadsGETOnly(t *testing.T) {
	e := newEnv(t)
	orderFixtures(t, e)
	e.live.route, e.demo.route = e.demo.route, nil
	lr := e.c.Live()
	ctx := ctxFor(liveAcct)
	a, err := lr.Account(ctx)
	if err != nil || a.Number != 123456 || a.Currency != "GBP" || len(a.Positions) != 2 {
		t.Fatalf("account %+v %v", a, err)
	}
	if ins, err := lr.Instruments(ctx); err != nil || len(ins) != 3 {
		t.Fatalf("instruments %d %v", len(ins), err)
	}
	if os, err := lr.OpenOrders(ctx); err != nil || len(os) == 0 {
		t.Fatalf("open orders %+v %v", os, err)
	}
	if hp, err := lr.History(ctx, "BARCl_EQ", ""); err != nil || len(hp.Orders) == 0 {
		t.Fatalf("history %+v %v", hp, err)
	}
	reads := e.live.count()
	if reads != 5 || e.demo.count() != 0 {
		t.Fatalf("live %d, demo %d requests", reads, e.demo.count())
	}
	e.live.mu.Lock()
	for _, r := range e.live.reqs {
		if r.Method != http.MethodGet {
			t.Errorf("a %s %s from the live reader", r.Method, r.URL.Path)
		}
	}
	e.live.mu.Unlock()
	// A practice account is not read live; the trading methods refuse the real account.
	if _, err := lr.Account(ctxFor(demoAcct)); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("live read of a practice account: %v", err)
	}
	if _, err := e.c.Account(ctx); !errors.Is(err, domain.ErrRealModeGated) {
		t.Fatalf("the trading Account on a real account: %v", err)
	}
	if _, err := e.c.Place(ctx, buyIn); !errors.Is(err, domain.ErrRealModeGated) {
		t.Fatalf("a real buy: %v", err)
	}
	if err := e.c.Cancel(ctx, 1002); !errors.Is(err, domain.ErrRealModeGated) {
		t.Fatalf("a real cancel: %v", err)
	}
	if e.live.count() != reads || e.demo.count() != 0 {
		t.Fatalf("a refused call reached Trading 212: live %d, demo %d", e.live.count(), e.demo.count())
	}
	tp := reflect.TypeFor[LiveReader]()
	var methods []string
	for i := range tp.NumMethod() {
		methods = append(methods, tp.Method(i).Name)
	}
	if want := []string{"Account", "History", "Instruments", "OpenOrders"}; !slices.Equal(methods, want) {
		t.Fatalf("LiveReader methods %v, want %v", methods, want)
	}
}
