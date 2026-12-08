package sqlstore

import (
	"context"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// Shared learnings of the learning hub (PLAN R109, migration 00047). Not of any account's
// records; a data reset keeps them.

const sharedCols = "id, path, system_id, own, account_id, uploaded_at, imported_at, records, shares, body"

func (r knowledge) AddSharedLearning(ctx context.Context, l domain.SharedLearning) (bool, error) {
	if err := l.Validate(); err != nil {
		return false, fmt.Errorf("knowledge.AddSharedLearning: %w", err)
	}
	var exists int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM shared_learnings WHERE path = ?", l.Path).Scan(&exists); err != nil {
		return false, fmt.Errorf("knowledge.AddSharedLearning: %w", err)
	}
	if exists > 0 {
		return false, nil
	}
	own := 0
	if l.Own {
		own = 1
	}
	_, err := r.db.ExecContext(ctx, "INSERT INTO shared_learnings ("+sharedCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		l.ID, l.Path, l.System, own, l.AccountID, us(l.UploadedAt), us(l.ImportedAt), l.Records, l.Shares, string(l.Body))
	if isDuplicate(err) {
		// Another writer stored the same path between the read and the insert: not added. A
		// duplicate id with another path is a conflict.
		var same int
		if qerr := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM shared_learnings WHERE path = ?", l.Path).Scan(&same); qerr == nil && same > 0 {
			return false, nil
		}
		return false, fmt.Errorf("knowledge.AddSharedLearning: %s: %w", l.ID, domain.ErrConflict)
	}
	if err != nil {
		return false, fmt.Errorf("knowledge.AddSharedLearning: %w", err)
	}
	return true, nil
}

func (r knowledge) SharedLearnings(ctx context.Context, limit int) ([]domain.SharedLearning, error) {
	if limit <= 0 || limit > 10_000 {
		limit = 10_000
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+sharedCols+" FROM shared_learnings ORDER BY uploaded_at DESC, path DESC LIMIT ?", limit)
	if err != nil {
		return nil, fmt.Errorf("knowledge.SharedLearnings: %w", err)
	}
	defer rows.Close()
	var out []domain.SharedLearning
	for rows.Next() {
		var l domain.SharedLearning
		var own int
		var up, imp int64
		var body string
		if err := rows.Scan(&l.ID, &l.Path, &l.System, &own, &l.AccountID, &up, &imp, &l.Records, &l.Shares, &body); err != nil {
			return nil, fmt.Errorf("knowledge.SharedLearnings: %w", err)
		}
		l.Own, l.UploadedAt, l.ImportedAt, l.Body = own == 1, fromUS(up), fromUS(imp), []byte(body)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.SharedLearnings: %w", err)
	}
	return out, nil
}

func (r knowledge) SharedLearningPaths(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT path FROM shared_learnings ORDER BY path")
	if err != nil {
		return nil, fmt.Errorf("knowledge.SharedLearningPaths: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("knowledge.SharedLearningPaths: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.SharedLearningPaths: %w", err)
	}
	return out, nil
}
