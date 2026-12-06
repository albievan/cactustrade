package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// Ownership holds (PLAN R97, owner's decision D96, 2026-12-05: "make sure that any trades not
// done by cactusTrader will not be touched or traded or closed"). A position cactusTrade
// cannot prove it opened is held for a person (reconcile.go): never adopted, reopened or
// closed, and while any hold of an eToro account is open no new entry is made on it. Exits of
// the positions cactusTrade did prove keep working.

// entryHoldBlock says why the account's open ownership holds refuse a new entry ("" = none):
// an open hold, or an unreadable hold store (fail closed, CLAUDE.md §2.6).
func (s *Service) entryHoldBlock(ctx context.Context, accountID string) string {
	hs, err := s.d.Store.OwnershipHolds().ListOpen(ctx, accountID)
	switch {
	case err != nil:
		return "the ownership holds cannot be read: " + err.Error()
	case len(hs) > 0:
		return openHoldsProblem(hs)
	}
	return ""
}

// heldPosition reports whether an eToro position is under an ownership hold that keeps
// cactusTrade's hands off it: open or resolved as the holder's (D96). A hold resolved as
// cactusTrade's does not. A read error is returned (the caller fails closed: it does not
// touch the position).
func (s *Service) heldPosition(ctx context.Context, accountID string, positionID int64) (bool, error) {
	h, err := s.d.Store.OwnershipHolds().Get(ctx, accountID, positionID, "")
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return false, nil
	case err != nil:
		return true, fmt.Errorf("reading the ownership hold of position %d: %w", positionID, err)
	}
	return h.Resolution != domain.HoldOurs, nil
}
