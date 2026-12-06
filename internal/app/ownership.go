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

// OwnershipHoldView is a hold for people: the hold and its instrument's symbol when known.
type OwnershipHoldView struct {
	domain.OwnershipHold
	Symbol string
}

// OwnershipHoldsView is an account's holds and whether the caller may resolve them.
type OwnershipHoldsView struct {
	AccountID string
	Holds     []OwnershipHoldView
	// Open counts the open holds (any one stops the account's new entries).
	Open       int
	CanResolve bool
	// ResolveBlocked says why the caller may not resolve them ("" when CanResolve).
	ResolveBlocked string
}

// holdResolveBlocked says why p may not resolve the holds of account v ("" = may): only in a
// web session (never an API key), and only the account's owner or an admin with trade
// access.
func holdResolveBlocked(p Principal, v domain.AccountView) string {
	switch {
	case p.Via != ViaSession:
		return "only in the web UI, not with an API key"
	case v.Access == domain.AccessOwner, p.Role == domain.RoleAdmin && v.Access.AtLeast(domain.AccessTrade):
		return ""
	}
	return "only the account's owner or an admin with trade access can say whose a position is"
}

// OwnershipHolds lists an account's ownership holds, open and resolved, oldest first (view
// access; any agent account). accountID "" is the caller's current account.
func (s *Service) OwnershipHolds(ctx context.Context, p Principal, accountID string) (OwnershipHoldsView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return OwnershipHoldsView{}, err
	}
	hs, err := s.d.Store.OwnershipHolds().List(ctx, v.ID)
	if err != nil {
		return OwnershipHoldsView{}, fmt.Errorf("app.OwnershipHolds: %w", err)
	}
	out := OwnershipHoldsView{AccountID: v.ID, Holds: make([]OwnershipHoldView, 0, len(hs)), Open: domain.OpenHolds(hs)}
	for _, h := range hs {
		out.Holds = append(out.Holds, s.holdView(ctx, h))
	}
	out.ResolveBlocked = holdResolveBlocked(p, v)
	out.CanResolve = out.ResolveBlocked == ""
	return out, nil
}

func (s *Service) holdView(ctx context.Context, h domain.OwnershipHold) OwnershipHoldView {
	hv := OwnershipHoldView{OwnershipHold: h}
	if h.Instrument > 0 {
		if in, _, err := s.d.Store.Instruments().Get(ctx, h.Instrument); err == nil {
			hv.Symbol = in.Symbol
		}
	}
	return hv
}

// ResolveOwnershipHold records whose a held position is (R97-b, D96): HoldHolder — the account
// holder's, never touched by cactusTrade again (permanent); HoldOurs — cactusTrade's, adopted
// by the reconciliation that follows at once and from then on closed like any of its
// positions. The account's owner or an admin with trade access, in a web session; a hold is
// resolved once (ErrConflict). Trading 212 holds are refused until their ledger exists (PLAN
// 97.6–97.8: what "ours" means for pooled shares). The account is reconciled again right after
// (a failure only leaves it for the supervisor's next pass). Audited, with an event.
func (s *Service) ResolveOwnershipHold(ctx context.Context, p Principal, accountID string, positionID int64, ticker string, res domain.HoldResolution) (OwnershipHoldView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return OwnershipHoldView{}, err
	}
	if why := holdResolveBlocked(p, v); why != "" {
		return OwnershipHoldView{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	if res != domain.HoldOurs && res != domain.HoldHolder {
		return OwnershipHoldView{}, domain.Invalid("resolution", "ours or holder")
	}
	h, err := s.d.Store.OwnershipHolds().Get(ctx, v.ID, positionID, ticker)
	if err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	if h.OnPlatform() != domain.PlatformEtoro {
		return OwnershipHoldView{}, domain.Invalid("ticker", "a Trading 212 hold cannot be resolved yet")
	}
	done, err := h.Resolve(res, p.Username, s.d.Clock.Now().UTC())
	if err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	if err := s.d.Store.OwnershipHolds().Resolve(ctx, done); err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	what := map[domain.HoldResolution]string{
		domain.HoldHolder: "the account holder's: cactusTrade never touches it",
		domain.HoldOurs:   "cactusTrade's: it is managed and closed like any position of cactusTrade's",
	}[res]
	s.audit(ctx, p, "ownership.resolve", v.ID, fmt.Sprintf("%s: %s", done.Subject(), res))
	s.emitFor(ctx, v.ID, p.Username, "ownership.resolved", domain.SeverityInfo,
		fmt.Sprintf("%s on %s resolved", done.Subject(), v.Name), p.Username+" said it is "+what+".")
	if v.Tradable() && s.hasKeys(ctx, v.Account) {
		if _, err := s.Reconcile(context.WithoutCancel(ctx), v.ID); err != nil {
			s.d.Log.WarnContext(ctx, "reconciling after a hold was resolved failed; the supervisor tries again", "account", v.ID, "err", err)
		}
	}
	return s.holdView(ctx, done), nil
}

// adoptResolved records as cactusTrade's a position a person resolved as "ours" (R97-b) that
// eToro holds and nothing recorded yet. Its asset class comes from its instrument; when that
// cannot be read it is not adopted yet (a problem: the next pass tries again).
func (s *Service) adoptResolved(ctx context.Context, a domain.Account, p domain.Position, h domain.OwnershipHold) string {
	cls, ok := s.assetClassOf(ctx, a, p.Instrument)
	if !ok {
		return fmt.Sprintf("position %d (resolved as cactusTrade's): the asset class of instrument %d cannot be read, so it is not adopted yet", p.ID, p.Instrument)
	}
	ap := domain.AgentPosition{AccountID: a.ID, PositionID: p.ID, Instrument: p.Instrument, Direction: p.Direction(), Asset: cls, OpenedAt: s.d.Clock.Now().UTC()}
	if err := s.d.Store.AgentPositions().Add(ctx, ap); err != nil && !errors.Is(err, domain.ErrConflict) {
		return fmt.Sprintf("adopting position %d (resolved as cactusTrade's) failed: %v", p.ID, err)
	}
	s.orderEvent(ctx, a, p.Direction(), "position.adopted", domain.SeverityWarning,
		"Position in "+s.instrumentLabel(ctx, p.Instrument)+" adopted as cactusTrade's",
		fmt.Sprintf("eToro holds position %d ($%s); %s said cactusTrade opened it, so it is now closed like any position of cactusTrade", p.ID, p.Amount, h.ResolvedBy))
	return ""
}
