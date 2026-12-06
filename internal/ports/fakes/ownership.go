package fakes

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// OwnershipHolds returns the in-memory ownership holds (PLAN R97, D96).
func (s *Store) OwnershipHolds() ports.OwnershipHolds { return holdRepo{s} }

type holdRepo struct{ s *Store }

// holdKey is a hold's subject (account, position, ticker).
type holdKey struct {
	account  string
	position int64
	ticker   string
}

func keyOf(h domain.OwnershipHold) holdKey { return holdKey{h.AccountID, h.PositionID, h.Ticker} }

func (r holdRepo) Add(_ context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if !h.Open() {
		return domain.ErrInvalid
	}
	defer r.s.lock()()
	if _, ok := r.s.accounts[h.AccountID]; !ok {
		return domain.ErrNotFound
	}
	if r.s.HoldsErr != nil {
		return r.s.HoldsErr
	}
	if _, ok := r.s.exec.holds[keyOf(h)]; ok {
		return domain.ErrConflict
	}
	h.Platform = h.OnPlatform()
	r.s.exec.holds[keyOf(h)] = h
	return nil
}

func (r holdRepo) Get(_ context.Context, accountID string, positionID int64, ticker string) (domain.OwnershipHold, error) {
	defer r.s.lock()()
	if r.s.HoldsErr != nil {
		return domain.OwnershipHold{}, r.s.HoldsErr
	}
	h, ok := r.s.exec.holds[holdKey{accountID, positionID, ticker}]
	if !ok {
		return domain.OwnershipHold{}, domain.ErrNotFound
	}
	return h, nil
}

func (r holdRepo) Resolve(_ context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if h.Open() {
		return domain.ErrInvalid
	}
	defer r.s.lock()()
	if r.s.HoldsErr != nil {
		return r.s.HoldsErr
	}
	cur, ok := r.s.exec.holds[keyOf(h)]
	switch {
	case !ok:
		return domain.ErrNotFound
	case !cur.Open():
		return domain.ErrConflict
	}
	cur.Resolution, cur.ResolvedBy, cur.ResolvedAt = h.Resolution, h.ResolvedBy, h.ResolvedAt
	r.s.exec.holds[keyOf(h)] = cur
	return nil
}

func (r holdRepo) Reopen(_ context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if !h.Open() || h.OnPlatform() != domain.PlatformTrading212 {
		return domain.ErrInvalid
	}
	defer r.s.lock()()
	if r.s.HoldsErr != nil {
		return r.s.HoldsErr
	}
	cur, ok := r.s.exec.holds[keyOf(h)]
	switch {
	case !ok:
		return domain.ErrNotFound
	case cur.OnPlatform() != domain.PlatformTrading212 || cur.Resolution != domain.HoldOurs:
		return domain.ErrConflict
	}
	cur.Reason, cur.CreatedAt, cur.Resolution, cur.ResolvedBy, cur.ResolvedAt = h.Reason, h.CreatedAt, domain.HoldOpen, "", time.Time{}
	r.s.exec.holds[keyOf(h)] = cur
	return nil
}

func (r holdRepo) List(_ context.Context, accountID string) ([]domain.OwnershipHold, error) {
	return r.list(accountID, false)
}

func (r holdRepo) ListOpen(_ context.Context, accountID string) ([]domain.OwnershipHold, error) {
	return r.list(accountID, true)
}

func (r holdRepo) list(accountID string, open bool) ([]domain.OwnershipHold, error) {
	defer r.s.lock()()
	if r.s.HoldsErr != nil {
		return nil, r.s.HoldsErr
	}
	var out []domain.OwnershipHold
	for _, h := range r.s.exec.holds {
		if h.AccountID == accountID && (!open || h.Open()) {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b domain.OwnershipHold) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		if c := cmp.Compare(a.PositionID, b.PositionID); c != 0 {
			return c
		}
		return cmp.Compare(a.Ticker, b.Ticker)
	})
	return out, nil
}
