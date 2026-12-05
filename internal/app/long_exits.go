package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// The long-exit lever (owner's decision D85, 2026-12-05): per eToro account, a long at a loss
// at the flatten time is either kept open with its stop until it is back to no loss (D84, the
// default) or closed like every short, even at a loss (the rule before D84). It is not a risk
// limit: presets and the limits lock never touch it, and the owner may change it at any time
// in the web UI (closing at a loss is the stricter rule). Audited, and announced.

func longExitKey(accountID string) string { return "exits.long_at_loss." + accountID }

const (
	longAtLossHold  = "hold"
	longAtLossClose = "close"
)

// LongExitPolicy is an account's lever as the web UI shows it.
type LongExitPolicy struct {
	// CloseAtLoss: a long at a loss at the flatten time is closed (false = held, D84).
	CloseAtLoss bool
	// CanEdit: the caller may change it (the account's owner in a web session); EditBlocked
	// says why not ("" when CanEdit).
	CanEdit     bool
	EditBlocked string
}

// holdLosingLongs reports whether the account keeps a long at a loss open past the close
// (D84). Unset or unreadable reads as the default, hold.
func (s *Service) holdLosingLongs(ctx context.Context, accountID string) bool {
	v, err := s.d.Store.Settings().Get(ctx, longExitKey(accountID))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return true
	case err != nil:
		s.d.Log.WarnContext(ctx, "reading the long-exit lever failed; holding longs at a loss (the default)", "account", accountID, "err", err)
		return true
	}
	return v != longAtLossClose
}

// LongExits returns the current account's lever (view access).
func (s *Service) LongExits(ctx context.Context, p Principal) (LongExitPolicy, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessView)
	if err != nil {
		return LongExitPolicy{}, err
	}
	out := LongExitPolicy{CloseAtLoss: !s.holdLosingLongs(ctx, v.ID), EditBlocked: longExitBlocked(p, v)}
	out.CanEdit = out.EditBlocked == ""
	return out, nil
}

func longExitBlocked(p Principal, v domain.AccountView) string {
	switch {
	case !v.Access.AtLeast(domain.AccessOwner):
		return "Only the account's owner can change this"
	case p.Via != ViaSession:
		return "This can only be changed in the web UI, not with an API key"
	case v.T212Trading():
		return "Trading 212 positions are always closed before the close"
	}
	return ""
}

// SetLongExits changes the current account's lever (owner, web session, eToro, any agent
// state). Audited with the old and new value and announced in the activity log.
func (s *Service) SetLongExits(ctx context.Context, p Principal, closeAtLoss bool) (LongExitPolicy, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessView)
	if err != nil {
		return LongExitPolicy{}, err
	}
	if why := longExitBlocked(p, v); why != "" {
		return LongExitPolicy{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	old := !s.holdLosingLongs(ctx, v.ID)
	val, text := longAtLossHold, "kept open with its stop until it is back to no loss"
	if closeAtLoss {
		val, text = longAtLossClose, "closed before the close even at a loss"
	}
	if err := s.d.Store.Settings().Set(ctx, longExitKey(v.ID), val, s.d.Clock.Now().UTC()); err != nil {
		return LongExitPolicy{}, fmt.Errorf("app.SetLongExits: %w", err)
	}
	s.audit(ctx, p, "risk.long_exits_changed", v.ID, fmt.Sprintf("closeAtLoss old=%t new=%t", old, closeAtLoss))
	if old != closeAtLoss {
		s.emitFor(ctx, v.ID, p.Username, "risk.long_exits_changed", domain.SeverityWarning,
			"Long exits of "+v.Name+" changed", "A long at a loss at the flatten time is now "+text+".")
	}
	return s.LongExits(ctx, p)
}
