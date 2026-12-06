package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// T212Ledgers returns the Trading 212 holder ledgers (migration 00042, PLAN R97 97.7, D96).
func (s *Store) T212Ledgers() ports.T212Ledgers { return t212Ledgers{s.db} }

type t212Ledgers struct{ db *sql.DB }

const ledgerCols = "account_id, ticker, holder_micros, taken_micros, seen_micros, updated_at, version"

func scanLedger(sc interface{ Scan(...any) error }) (domain.T212TickerLedger, error) {
	var l domain.T212TickerLedger
	var holder, taken, seen, updated int64
	if err := sc.Scan(&l.AccountID, &l.Ticker, &holder, &taken, &seen, &updated, &l.Version); err != nil {
		return domain.T212TickerLedger{}, err
	}
	l.Holder, l.Taken, l.Seen, l.UpdatedAt = domain.Micros(holder), domain.Micros(taken), domain.Micros(seen), fromUS(updated)
	return l, nil
}

func (r t212Ledgers) Get(ctx context.Context, accountID, ticker string) (domain.T212TickerLedger, error) {
	l, err := scanLedger(r.db.QueryRowContext(ctx, "SELECT "+ledgerCols+" FROM t212_ledgers WHERE account_id = ? AND ticker = ?", accountID, ticker))
	if err != nil {
		return domain.T212TickerLedger{}, fmt.Errorf("t212Ledgers.Get: %w", notFound(err))
	}
	return l, nil
}

// Save inserts a ledger at version 1 (l.Version 0) or updates it from l.Version to the next
// (compare-and-set): an upsert in Go, as both dialects need.
func (r t212Ledgers) Save(ctx context.Context, l domain.T212TickerLedger) (domain.T212TickerLedger, error) {
	if err := l.Validate(); err != nil {
		return l, fmt.Errorf("t212Ledgers.Save: %w", err)
	}
	if l.Version < 0 {
		return l, fmt.Errorf("t212Ledgers.Save: version: %w", domain.ErrInvalid)
	}
	if l.Version == 0 {
		ok, err := accountExists(ctx, r.db, l.AccountID)
		switch {
		case err != nil:
			return l, fmt.Errorf("t212Ledgers.Save: %w", err)
		case !ok:
			return l, fmt.Errorf("t212Ledgers.Save: account %s: %w", l.AccountID, domain.ErrNotFound)
		}
		_, err = r.db.ExecContext(ctx, "INSERT INTO t212_ledgers ("+ledgerCols+") VALUES (?, ?, ?, ?, ?, ?, ?)",
			l.AccountID, l.Ticker, int64(l.Holder), int64(l.Taken), int64(l.Seen), us(l.UpdatedAt), int64(1))
		if isDuplicate(err) {
			return l, fmt.Errorf("t212Ledgers.Save: %s %s was stored meanwhile: %w", l.AccountID, l.Ticker, domain.ErrConflict)
		}
		if err != nil {
			return l, fmt.Errorf("t212Ledgers.Save: %w", err)
		}
		l.Version = 1
		return l, nil
	}
	err := mustAffect(r.db.ExecContext(ctx, "UPDATE t212_ledgers SET holder_micros = ?, taken_micros = ?, seen_micros = ?, updated_at = ?, version = ? "+
		"WHERE account_id = ? AND ticker = ? AND version = ?",
		int64(l.Holder), int64(l.Taken), int64(l.Seen), us(l.UpdatedAt), l.Version+1, l.AccountID, l.Ticker, l.Version))
	if errors.Is(err, domain.ErrNotFound) {
		if _, gerr := r.Get(ctx, l.AccountID, l.Ticker); gerr == nil {
			return l, fmt.Errorf("t212Ledgers.Save: %s %s changed meanwhile: %w", l.AccountID, l.Ticker, domain.ErrConflict)
		}
	}
	if err != nil {
		return l, fmt.Errorf("t212Ledgers.Save: %w", err)
	}
	l.Version++
	return l, nil
}

func (r t212Ledgers) List(ctx context.Context, accountID string) ([]domain.T212TickerLedger, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+ledgerCols+" FROM t212_ledgers WHERE account_id = ? ORDER BY ticker", accountID)
	if err != nil {
		return nil, fmt.Errorf("t212Ledgers.List: %w", err)
	}
	defer rows.Close()
	var out []domain.T212TickerLedger
	for rows.Next() {
		l, err := scanLedger(rows)
		if err != nil {
			return nil, fmt.Errorf("t212Ledgers.List: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("t212Ledgers.List: %w", err)
	}
	return out, nil
}
