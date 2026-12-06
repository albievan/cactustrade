package fakes

import (
	"context"
	"slices"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// T212Ledgers returns the in-memory Trading 212 holder ledgers (PLAN R97 97.7).
func (s *Store) T212Ledgers() ports.T212Ledgers { return ledgerRepo{s} }

type ledgerRepo struct{ s *Store }

type ledgerKey struct{ account, ticker string }

func (r ledgerRepo) Get(_ context.Context, accountID, ticker string) (domain.T212TickerLedger, error) {
	defer r.s.lock()()
	if r.s.LedgersErr != nil {
		return domain.T212TickerLedger{}, r.s.LedgersErr
	}
	l, ok := r.s.exec.ledgers[ledgerKey{accountID, ticker}]
	if !ok {
		return domain.T212TickerLedger{}, domain.ErrNotFound
	}
	return l, nil
}

func (r ledgerRepo) Save(_ context.Context, l domain.T212TickerLedger) (domain.T212TickerLedger, error) {
	if err := l.Validate(); err != nil {
		return l, err
	}
	if l.Version < 0 {
		return l, domain.ErrInvalid
	}
	defer r.s.lock()()
	if r.s.LedgersErr != nil {
		return l, r.s.LedgersErr
	}
	if _, ok := r.s.accounts[l.AccountID]; !ok {
		return l, domain.ErrNotFound
	}
	k := ledgerKey{l.AccountID, l.Ticker}
	cur, ok := r.s.exec.ledgers[k]
	switch {
	case l.Version == 0 && ok, l.Version > 0 && (!ok || cur.Version != l.Version):
		return l, domain.ErrConflict
	}
	l.Version++
	r.s.exec.ledgers[k] = l
	return l, nil
}

func (r ledgerRepo) List(_ context.Context, accountID string) ([]domain.T212TickerLedger, error) {
	defer r.s.lock()()
	if r.s.LedgersErr != nil {
		return nil, r.s.LedgersErr
	}
	var out []domain.T212TickerLedger
	for k, l := range r.s.exec.ledgers {
		if k.account == accountID {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b domain.T212TickerLedger) int { return strings.Compare(a.Ticker, b.Ticker) })
	return out, nil
}
