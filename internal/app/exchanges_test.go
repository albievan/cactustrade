package app

import (
	"context"
	"errors"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

func TestExchanges(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	viewer := e.user(t, "vera", domain.RoleViewer)
	g, err := e.svc.Exchanges(ctx, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Exchanges) != len(domain.ExchangeGuide()) || len(g.Platforms) != len(domain.Platforms) || len(g.Brokers) == 0 {
		t.Fatalf("guide: %+v", g)
	}
	if _, err := e.svc.Exchanges(ctx, Principal{}); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatal("anonymous guide")
	}
}
