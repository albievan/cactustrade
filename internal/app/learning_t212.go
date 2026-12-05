package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Trading 212 practice outcomes (PLAN 85.15, D83). A Trading 212 account learns from its own
// closed agent positions: each is a buy order of ours and the stops and sales of ours that
// sold what it bought (D44), whose fills Trading 212's order history reports in the account
// currency (D75: conversion and taxes included). domain.T212TradeFrom turns them into a closed
// trade, and learnFrom joins it with its decision like an eToro trade. Only reads: the stored
// positions and orders, the account summary's currency and the order history — never an order
// call. Only practice accounts get here (Learn: domain.Account.Agentable; the client refuses
// any other account before a key is read, D41 g).

const (
	// t212LearnBefore is how far before the first close the positions and their orders are
	// read: a position at a loss may be held for days (D84, R94), so it opened less than this
	// before its close.
	t212LearnBefore = 30 * 24 * time.Hour
	// t212LearnPages bounds the order-history pages read per ticker (50 orders each, 20 per
	// minute): a position whose fills are not found within them is skipped (no_fill) and
	// tried again by the next run within the look-back.
	t212LearnPages = 20
	// t212LearnMargin is how much earlier than our own buy row the history is read back to
	// (Trading 212's clock against ours).
	t212LearnMargin = time.Hour
)

// t212LearnTrades returns the account's closed Trading 212 positions of ours closed at or after
// from (zero = all) as closed trades, oldest close first, and how many it cannot learn from by
// reason. A read that fails fails the run (learning from a history known to be incomplete is
// not done; the previous version stays).
func (s *Service) t212LearnTrades(ctx context.Context, a domain.Account, from time.Time) ([]domain.Trade, map[domain.OutcomeSkip]int, error) {
	since := time.Time{}
	if !from.IsZero() {
		since = from.Add(-t212LearnBefore)
	}
	ps, err := s.d.Store.AgentPositions().ListSince(ctx, a.ID, since)
	if err != nil {
		return nil, nil, fmt.Errorf("reading our Trading 212 positions: %w", err)
	}
	ps = slices.DeleteFunc(ps, func(p domain.AgentPosition) bool {
		return p.Ticker == "" || p.Open() || p.ClosedAt.Before(from)
	})
	if len(ps) == 0 {
		return nil, nil, nil
	}
	cur, err := s.t212AccountCurrency(ctx, a)
	if err != nil {
		return nil, nil, err
	}
	earliest := ps[0].OpenedAt
	for _, p := range ps {
		if p.OpenedAt.Before(earliest) {
			earliest = p.OpenedAt
		}
	}
	os, err := s.d.Store.Orders().ListSince(ctx, a.ID, earliest.Add(-t212LearnBefore))
	if err != nil {
		return nil, nil, fmt.Errorf("reading our Trading 212 orders: %w", err)
	}
	buys, sales := map[string]domain.Order{}, map[int64][]domain.Order{}
	for _, o := range os {
		switch {
		case o.OnPlatform() != domain.PlatformTrading212:
		case o.Kind == domain.OrderOpen:
			buys[o.RequestID] = o
		case (o.Kind == domain.OrderStop || o.Kind == domain.OrderClose) && o.Filled > 0:
			sales[o.PositionID] = append(sales[o.PositionID], o)
		}
	}
	// How far back each ticker's history is read: our oldest buy row in it, less a margin.
	back := map[string]time.Time{}
	for _, p := range ps {
		at := p.OpenedAt
		if b, ok := buys[p.OpenRequestID]; ok && b.CreatedAt.Before(at) {
			at = b.CreatedAt
		}
		if t, ok := back[p.Ticker]; !ok || at.Before(t) {
			back[p.Ticker] = at
		}
	}
	hist := map[string][]domain.BrokerOrder{}
	for _, ticker := range slices.Sorted(maps.Keys(back)) {
		if hist[ticker], err = s.t212LearnHistory(ctx, a, ticker, back[ticker].Add(-t212LearnMargin)); err != nil {
			return nil, nil, err
		}
	}
	var out []domain.Trade
	skipped := map[domain.OutcomeSkip]int{}
	for _, p := range ps {
		c := domain.T212Closed{AccountID: a.ID, Mode: a.Mode, Currency: cur, Position: p}
		buyID := int64(0)
		if b, ok := buys[p.OpenRequestID]; ok {
			buyID = b.EtoroOrderID
		}
		c.Buy = domain.T212FillOf(buyID, p.Quantity, hist[p.Ticker])
		for _, o := range sales[p.PositionID] {
			c.Sales = append(c.Sales, domain.T212FillOf(o.EtoroOrderID, o.Filled, hist[p.Ticker]))
		}
		t, why := domain.T212TradeFrom(c)
		if why != "" {
			skipped[why]++
			continue
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(x, y domain.Trade) int {
		return cmp.Or(x.ClosedAt.Compare(y.ClosedAt), cmp.Compare(x.PositionID, y.PositionID))
	})
	if len(skipped) == 0 {
		skipped = nil
	}
	return out, skipped, nil
}

// t212LearnHistory reads ticker's order history, newest first, until a page reaches back
// before back, the history ends or t212LearnPages pages were read.
func (s *Service) t212LearnHistory(ctx context.Context, a domain.Account, ticker string, back time.Time) ([]domain.BrokerOrder, error) {
	bctx := ports.WithAccount(ctx, a)
	var out []domain.BrokerOrder
	cursor := ""
	for range t212LearnPages {
		hp, err := s.d.T212.History(bctx, ticker, cursor)
		if err != nil {
			return nil, fmt.Errorf("reading the Trading 212 order history of %s: %w", ticker, err)
		}
		out = append(out, hp.Orders...)
		if hp.Next == "" || len(hp.Orders) == 0 || hp.Orders[len(hp.Orders)-1].CreatedAt.Before(back) {
			break
		}
		cursor = hp.Next
	}
	return out, nil
}
