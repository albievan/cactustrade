package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// OwnershipHolds returns the ownership holds (migration 00041, PLAN R97, D96).
func (s *Store) OwnershipHolds() ports.OwnershipHolds { return ownershipHolds{s.db} }

type ownershipHolds struct{ db *sql.DB }

const holdCols = "account_id, position_id, ticker, platform, instrument_id, direction, amount_cents, opened_at, reason, created_at, " +
	"resolution, resolved_by, resolved_at"

func (r ownershipHolds) Add(ctx context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return fmt.Errorf("ownershipHolds.Add: %w", err)
	}
	if !h.Open() {
		return fmt.Errorf("ownershipHolds.Add: a new hold is open: %w", domain.ErrInvalid)
	}
	ok, err := accountExists(ctx, r.db, h.AccountID)
	if err != nil {
		return fmt.Errorf("ownershipHolds.Add: %w", err)
	}
	if !ok {
		return fmt.Errorf("ownershipHolds.Add: account %s: %w", h.AccountID, domain.ErrNotFound)
	}
	_, err = r.db.ExecContext(ctx, "INSERT INTO ownership_holds ("+holdCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		h.AccountID, h.PositionID, h.Ticker, string(h.OnPlatform()), int64(h.Instrument), string(h.Direction), int64(h.Amount), usZ(h.OpenedAt),
		h.Reason, us(h.CreatedAt), string(h.Resolution), h.ResolvedBy, usZ(h.ResolvedAt))
	if isDuplicate(err) {
		return fmt.Errorf("ownershipHolds.Add: %s: %w", h.Subject(), domain.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("ownershipHolds.Add: %w", err)
	}
	return nil
}

func scanHold(sc interface{ Scan(...any) error }) (domain.OwnershipHold, error) {
	var h domain.OwnershipHold
	var platform, dir, res string
	var inst, amount, opened, created, resolved int64
	if err := sc.Scan(&h.AccountID, &h.PositionID, &h.Ticker, &platform, &inst, &dir, &amount, &opened, &h.Reason, &created,
		&res, &h.ResolvedBy, &resolved); err != nil {
		return domain.OwnershipHold{}, err
	}
	h.Platform, h.Instrument, h.Direction, h.Amount = domain.Platform(platform), domain.InstrumentID(inst), domain.Direction(dir), domain.Cents(amount)
	h.OpenedAt, h.CreatedAt, h.Resolution, h.ResolvedAt = fromUSZ(opened), fromUS(created), domain.HoldResolution(res), fromUSZ(resolved)
	return h, nil
}

func (r ownershipHolds) Get(ctx context.Context, accountID string, positionID int64, ticker string) (domain.OwnershipHold, error) {
	h, err := scanHold(r.db.QueryRowContext(ctx, "SELECT "+holdCols+" FROM ownership_holds WHERE account_id = ? AND position_id = ? AND ticker = ?",
		accountID, positionID, ticker))
	if err != nil {
		return domain.OwnershipHold{}, fmt.Errorf("ownershipHolds.Get: %w", notFound(err))
	}
	return h, nil
}

// Resolve stores h's resolution only while the stored hold is still open (compare-and-set).
func (r ownershipHolds) Resolve(ctx context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return fmt.Errorf("ownershipHolds.Resolve: %w", err)
	}
	if h.Open() {
		return fmt.Errorf("ownershipHolds.Resolve: no resolution: %w", domain.ErrInvalid)
	}
	err := mustAffect(r.db.ExecContext(ctx, "UPDATE ownership_holds SET resolution = ?, resolved_by = ?, resolved_at = ? "+
		"WHERE account_id = ? AND position_id = ? AND ticker = ? AND resolution = ''",
		string(h.Resolution), h.ResolvedBy, us(h.ResolvedAt), h.AccountID, h.PositionID, h.Ticker))
	if errors.Is(err, domain.ErrNotFound) {
		if _, gerr := r.Get(ctx, h.AccountID, h.PositionID, h.Ticker); gerr == nil {
			return fmt.Errorf("ownershipHolds.Resolve: %s is already resolved: %w", h.Subject(), domain.ErrConflict)
		}
	}
	if err != nil {
		return fmt.Errorf("ownershipHolds.Resolve: %w", err)
	}
	return nil
}

// Reopen opens a Trading 212 ticker hold resolved "ours" again (compare-and-set).
func (r ownershipHolds) Reopen(ctx context.Context, h domain.OwnershipHold) error {
	if err := h.Validate(); err != nil {
		return fmt.Errorf("ownershipHolds.Reopen: %w", err)
	}
	if !h.Open() || h.OnPlatform() != domain.PlatformTrading212 {
		return fmt.Errorf("ownershipHolds.Reopen: only an open Trading 212 hold: %w", domain.ErrInvalid)
	}
	err := mustAffect(r.db.ExecContext(ctx, "UPDATE ownership_holds SET reason = ?, created_at = ?, resolution = '', resolved_by = '', resolved_at = 0 "+
		"WHERE account_id = ? AND position_id = ? AND ticker = ? AND platform = ? AND resolution = ?",
		h.Reason, us(h.CreatedAt), h.AccountID, h.PositionID, h.Ticker, string(domain.PlatformTrading212), string(domain.HoldOurs)))
	if errors.Is(err, domain.ErrNotFound) {
		if _, gerr := r.Get(ctx, h.AccountID, h.PositionID, h.Ticker); gerr == nil {
			return fmt.Errorf("ownershipHolds.Reopen: %s is open or the holder's: %w", h.Subject(), domain.ErrConflict)
		}
	}
	if err != nil {
		return fmt.Errorf("ownershipHolds.Reopen: %w", err)
	}
	return nil
}

func (r ownershipHolds) List(ctx context.Context, accountID string) ([]domain.OwnershipHold, error) {
	return r.list(ctx, "List", "SELECT "+holdCols+" FROM ownership_holds WHERE account_id = ? ORDER BY created_at, position_id, ticker", accountID)
}

func (r ownershipHolds) ListOpen(ctx context.Context, accountID string) ([]domain.OwnershipHold, error) {
	return r.list(ctx, "ListOpen", "SELECT "+holdCols+" FROM ownership_holds WHERE account_id = ? AND resolution = '' ORDER BY created_at, position_id, ticker", accountID)
}

func (r ownershipHolds) list(ctx context.Context, op, q string, args ...any) ([]domain.OwnershipHold, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("ownershipHolds.%s: %w", op, err)
	}
	defer rows.Close()
	var out []domain.OwnershipHold
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, fmt.Errorf("ownershipHolds.%s: %w", op, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ownershipHolds.%s: %w", op, err)
	}
	return out, nil
}
