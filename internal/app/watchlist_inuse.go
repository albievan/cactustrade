package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
)

// A share in use cannot leave the watchlist (R69, owner 2026-12-01: "before removing ticker
// from watch list check if in use then don't remove"): cactusTrade holds an open position in
// it on the account, or an order of cactusTrade in it is still in flight. The user's own
// holdings do not count: cactusTrade never trades them.

// watchlistInUse says, per instrument, why it is in use on the account (absent = not in use).
func (s *Service) watchlistInUse(ctx context.Context, accountID string) (map[domain.InstrumentID]string, error) {
	positions, err := s.d.Store.AgentPositions().ListOpen(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("open positions: %w", err)
	}
	orders, err := s.d.Store.Orders().ListOpen(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("orders in flight: %w", err)
	}
	pos, ord := map[domain.InstrumentID]int{}, map[domain.InstrumentID]int{}
	for _, p := range positions {
		pos[p.Instrument]++
	}
	for _, o := range orders {
		ord[o.Instrument]++
	}
	out := map[domain.InstrumentID]string{}
	for id := range pos {
		out[id] = ""
	}
	for id := range ord {
		out[id] = ""
	}
	for id := range out {
		var why []string
		if n := pos[id]; n > 0 {
			why = append(why, "cactusTrade holds "+count(n, "open position")+" in it")
		}
		if n := ord[id]; n > 0 {
			why = append(why, count(n, "order")+" of cactusTrade in it "+map[bool]string{true: "is", false: "are"}[n == 1]+" still in flight")
		}
		out[id] = strings.Join(why, " and ")
	}
	return out, nil
}
