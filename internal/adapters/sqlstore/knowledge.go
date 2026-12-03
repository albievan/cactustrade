package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Knowledge returns what each account learnt after the close (PLAN R85, migrations
// 00026–00029).
func (s *Store) Knowledge() ports.KnowledgeRepo { return knowledge{s.db} }

type knowledge struct{ db *sql.DB }

const outcomeCols = "account_id, position_id, open_request_id, decision_id, instrument_id, symbol, market, direction, playbook, regime, " +
	"verdict, entry_micros, stop_micros, open_micros, close_micros, opened_at, closed_at, hold_seconds, net_cents, invested_cents, " +
	"risk_cents, r_bp, slippage_bp, learned_at"

func (r knowledge) UpsertOutcome(ctx context.Context, o domain.TradeOutcome) error {
	if err := o.Validate(); err != nil {
		return fmt.Errorf("knowledge.UpsertOutcome: %w", err)
	}
	ok, err := accountExists(ctx, r.db, o.AccountID)
	if err != nil {
		return fmt.Errorf("knowledge.UpsertOutcome: %w", err)
	}
	if !ok {
		return fmt.Errorf("knowledge.UpsertOutcome: account %s: %w", o.AccountID, domain.ErrNotFound)
	}
	vals := []any{
		clip(o.OpenRequestID, 64), clip(o.DecisionID, 64), int64(o.Instrument), clip(o.Symbol, 32), clip(string(o.Market), 16),
		string(o.Direction), clip(o.Playbook, 64), clip(string(o.Regime), 32), clip(string(o.Verdict), 16),
		int64(o.Entry), int64(o.Stop), int64(o.Open), int64(o.Close), usZ(o.OpenedAt), us(o.ClosedAt), o.HoldSeconds,
		int64(o.Net), int64(o.Invested), int64(o.Risk), int64(o.Rbp), int64(o.SlippageBp), usZ(o.LearnedAt),
	}
	key := []any{o.AccountID, o.PositionID}
	err = upsert(ctx, r.db,
		"UPDATE trade_outcomes SET open_request_id = ?, decision_id = ?, instrument_id = ?, symbol = ?, market = ?, direction = ?, "+
			"playbook = ?, regime = ?, verdict = ?, entry_micros = ?, stop_micros = ?, open_micros = ?, close_micros = ?, opened_at = ?, "+
			"closed_at = ?, hold_seconds = ?, net_cents = ?, invested_cents = ?, risk_cents = ?, r_bp = ?, slippage_bp = ?, learned_at = ? "+
			"WHERE account_id = ? AND position_id = ?", append(vals, key...),
		"INSERT INTO trade_outcomes ("+outcomeCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		append(append([]any{}, key...), vals...))
	if err != nil {
		return fmt.Errorf("knowledge.UpsertOutcome: %w", err)
	}
	return nil
}

func scanOutcome(sc interface{ Scan(...any) error }) (domain.TradeOutcome, error) {
	var o domain.TradeOutcome
	var market, dir, regime, verdict string
	var inst, entry, stop, open, cls, opened, closed, net, invested, risk, rbp, slip, learned int64
	err := sc.Scan(&o.AccountID, &o.PositionID, &o.OpenRequestID, &o.DecisionID, &inst, &o.Symbol, &market, &dir, &o.Playbook, &regime,
		&verdict, &entry, &stop, &open, &cls, &opened, &closed, &o.HoldSeconds, &net, &invested, &risk, &rbp, &slip, &learned)
	if err != nil {
		return domain.TradeOutcome{}, err
	}
	o.Instrument, o.Market, o.Direction = domain.InstrumentID(inst), domain.Market(market), domain.Direction(dir)
	o.Regime, o.Verdict = domain.Regime(regime), domain.VerdictKind(verdict)
	o.Entry, o.Stop, o.Open, o.Close = domain.Micros(entry), domain.Micros(stop), domain.Micros(open), domain.Micros(cls)
	o.OpenedAt, o.ClosedAt, o.LearnedAt = fromUSZ(opened), fromUS(closed), fromUSZ(learned)
	o.Net, o.Invested, o.Risk = domain.Cents(net), domain.Cents(invested), domain.Cents(risk)
	o.Rbp, o.SlippageBp = domain.BasisPoints(rbp), domain.BasisPoints(slip)
	return o, nil
}

func (r knowledge) Outcomes(ctx context.Context, accountID string, before time.Time, beforePosition int64, limit int) ([]domain.TradeOutcome, error) {
	q, args := "SELECT "+outcomeCols+" FROM trade_outcomes WHERE account_id = ?", []any{accountID}
	switch {
	case !before.IsZero() && beforePosition > 0:
		q, args = q+" AND (closed_at < ? OR (closed_at = ? AND position_id < ?))", append(args, us(before), us(before), beforePosition)
	case !before.IsZero():
		q, args = q+" AND closed_at < ?", append(args, us(before))
	}
	rows, err := r.db.QueryContext(ctx, q+" ORDER BY closed_at DESC, position_id DESC LIMIT ?", append(args, max(limit, 0))...)
	if err != nil {
		return nil, fmt.Errorf("knowledge.Outcomes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.TradeOutcome
	for rows.Next() {
		o, err := scanOutcome(rows)
		if err != nil {
			return nil, fmt.Errorf("knowledge.Outcomes: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.Outcomes: %w", err)
	}
	return out, nil
}

const versionCols = "id, account_id, seq, created_at, outcomes, is_reset, created_by, note"

// CreateVersion numbers the version after the account's latest inside the transaction; the
// unique (account_id, seq) key makes a concurrent writer that took the same number fail with
// ErrConflict rather than both being stored.
func (r knowledge) CreateVersion(ctx context.Context, v domain.KnowledgeVersion, records []domain.TrackRecord) (_ domain.KnowledgeVersion, err error) {
	if err := v.Validate(); err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
	}
	seen := make(map[domain.RecordRef]bool, len(records))
	for _, rec := range records {
		if err := rec.Validate(); err != nil {
			return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
		}
		if seen[rec.Ref()] {
			return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w",
				domain.Invalid("records", fmt.Sprintf("%s %s twice", rec.Scope, rec.Key)))
		}
		seen[rec.Ref()] = true
	}
	ok, err := accountExists(ctx, r.db, v.AccountID)
	if err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
	}
	if !ok {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: account %s: %w", v.AccountID, domain.ErrNotFound)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	var last sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT MAX(seq) FROM knowledge_versions WHERE account_id = ?", v.AccountID).Scan(&last); err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
	}
	v.Seq = last.Int64 + 1
	v.CreatedAt, v.Note, v.By = v.CreatedAt.UTC().Truncate(time.Microsecond), domain.Truncate(v.Note, domain.MaxKnowledgeNote), clip(v.By, 64)
	_, err = tx.ExecContext(ctx, "INSERT INTO knowledge_versions ("+versionCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		v.ID, v.AccountID, v.Seq, us(v.CreatedAt), v.Outcomes, b2i(v.Reset), v.By, v.Note)
	if isDuplicate(err) {
		err = fmt.Errorf("knowledge.CreateVersion: version %s (number %d): %w", v.ID, v.Seq, domain.ErrConflict)
		return domain.KnowledgeVersion{}, err
	}
	if err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: %w", err)
	}
	for _, rec := range records {
		if _, err = tx.ExecContext(ctx, "INSERT INTO track_records (account_id, version_id, scope, record_key, n, wins, sum_r_bp, sum_net_cents) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?)", v.AccountID, v.ID, string(rec.Scope), rec.Key, rec.N, rec.Wins, rec.SumRbp, int64(rec.SumNet)); err != nil {
			return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: record %s %s: %w", rec.Scope, rec.Key, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.CreateVersion: commit: %w", err)
	}
	return v, nil
}

func scanVersion(sc interface{ Scan(...any) error }) (domain.KnowledgeVersion, error) {
	var v domain.KnowledgeVersion
	var at, reset int64
	if err := sc.Scan(&v.ID, &v.AccountID, &v.Seq, &at, &v.Outcomes, &reset, &v.By, &v.Note); err != nil {
		return domain.KnowledgeVersion{}, err
	}
	v.CreatedAt, v.Reset = fromUS(at), reset != 0
	return v, nil
}

func (r knowledge) LatestVersion(ctx context.Context, accountID string) (domain.KnowledgeVersion, error) {
	v, err := scanVersion(r.db.QueryRowContext(ctx, "SELECT "+versionCols+" FROM knowledge_versions WHERE account_id = ? ORDER BY seq DESC LIMIT 1", accountID))
	if err != nil {
		return domain.KnowledgeVersion{}, fmt.Errorf("knowledge.LatestVersion: %w", notFound(err))
	}
	return v, nil
}

func (r knowledge) Versions(ctx context.Context, accountID string, beforeSeq int64, limit int) ([]domain.KnowledgeVersion, error) {
	q, args := "SELECT "+versionCols+" FROM knowledge_versions WHERE account_id = ?", []any{accountID}
	if beforeSeq > 0 {
		q, args = q+" AND seq < ?", append(args, beforeSeq)
	}
	rows, err := r.db.QueryContext(ctx, q+" ORDER BY seq DESC LIMIT ?", append(args, max(limit, 0))...)
	if err != nil {
		return nil, fmt.Errorf("knowledge.Versions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.KnowledgeVersion
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("knowledge.Versions: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.Versions: %w", err)
	}
	return out, nil
}

func (r knowledge) Records(ctx context.Context, accountID, versionID string) ([]domain.TrackRecord, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM knowledge_versions WHERE id = ? AND account_id = ?", versionID, accountID).Scan(&n); err != nil {
		return nil, fmt.Errorf("knowledge.Records: %w", err)
	}
	if n == 0 {
		return nil, fmt.Errorf("knowledge.Records: version %s: %w", versionID, domain.ErrNotFound)
	}
	rows, err := r.db.QueryContext(ctx, "SELECT scope, record_key, n, wins, sum_r_bp, sum_net_cents FROM track_records "+
		"WHERE account_id = ? AND version_id = ? ORDER BY scope, record_key", accountID, versionID)
	if err != nil {
		return nil, fmt.Errorf("knowledge.Records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.TrackRecord
	for rows.Next() {
		var rec domain.TrackRecord
		var scope string
		var net int64
		if err := rows.Scan(&scope, &rec.Key, &rec.N, &rec.Wins, &rec.SumRbp, &net); err != nil {
			return nil, fmt.Errorf("knowledge.Records: %w", err)
		}
		rec.Scope, rec.SumNet = domain.RecordScope(scope), domain.Cents(net)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.Records: %w", err)
	}
	return out, nil
}

func (r knowledge) Settings(ctx context.Context, accountID string) (domain.KnowledgeSettings, error) {
	s := domain.KnowledgeSettings{AccountID: accountID}
	var mode string
	var at int64
	err := r.db.QueryRowContext(ctx, "SELECT mode, updated_at, updated_by FROM knowledge_settings WHERE account_id = ?", accountID).
		Scan(&mode, &at, &s.UpdatedBy)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.Mode = domain.DefaultLearnMode
		return s, nil
	case err != nil:
		return domain.KnowledgeSettings{}, fmt.Errorf("knowledge.Settings: %w", err)
	}
	m, err := domain.ParseLearnMode(mode)
	if err != nil || mode == "" {
		// A stored mode this build does not know is an unreadable setting (D78: no entry in
		// apply mode), never a silent default.
		return domain.KnowledgeSettings{}, fmt.Errorf("knowledge.Settings: stored mode %q: %w", clip(mode, 16), domain.ErrInvalid)
	}
	s.Mode, s.UpdatedAt = m, fromUS(at)
	return s, nil
}

func (r knowledge) PutSettings(ctx context.Context, s domain.KnowledgeSettings) error {
	if err := s.Validate(); err != nil {
		return fmt.Errorf("knowledge.PutSettings: %w", err)
	}
	ok, err := accountExists(ctx, r.db, s.AccountID)
	if err != nil {
		return fmt.Errorf("knowledge.PutSettings: %w", err)
	}
	if !ok {
		return fmt.Errorf("knowledge.PutSettings: account %s: %w", s.AccountID, domain.ErrNotFound)
	}
	vals := []any{string(s.Mode), us(s.UpdatedAt), clip(s.UpdatedBy, 64)}
	err = upsert(ctx, r.db,
		"UPDATE knowledge_settings SET mode = ?, updated_at = ?, updated_by = ? WHERE account_id = ?", append(vals, s.AccountID),
		"INSERT INTO knowledge_settings (account_id, mode, updated_at, updated_by) VALUES (?, ?, ?, ?)",
		append([]any{s.AccountID}, vals...))
	if err != nil {
		return fmt.Errorf("knowledge.PutSettings: %w", err)
	}
	return nil
}
