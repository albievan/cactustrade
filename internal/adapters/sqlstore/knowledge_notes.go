package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Notes from public sources, IR feeds and the sources' settings (PLAN 85.11, migrations
// 00030–00032). Public data, not of any account: a data reset keeps them.

const noteCols = "id, source, url, title, kind, codes, instrument_id, published_at, fetched_at, content_hash, summary, summary_model"

func (r knowledge) AddNote(ctx context.Context, n domain.KnowledgeNote) (bool, error) {
	if err := n.Validate(); err != nil {
		return false, fmt.Errorf("knowledge.AddNote: %w", err)
	}
	// The de-duplication in Go: the same content hash is stored once.
	var exists int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM knowledge_notes WHERE content_hash = ?", n.ContentHash).Scan(&exists); err != nil {
		return false, fmt.Errorf("knowledge.AddNote: %w", err)
	}
	if exists > 0 {
		return false, nil
	}
	_, err := r.db.ExecContext(ctx, "INSERT INTO knowledge_notes ("+noteCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		n.ID, string(n.Source), n.URL, n.Title, string(n.Kind), strings.Join(n.Codes, ","), int64(n.Instrument),
		us(n.PublishedAt), us(n.FetchedAt), n.ContentHash, nullText(n.Summary), nullText(n.SummaryModel))
	if isDuplicate(err) {
		// Another writer stored the same hash between the read and the insert: not added. A
		// duplicate id with another hash is a conflict.
		var same int
		if qerr := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM knowledge_notes WHERE content_hash = ?", n.ContentHash).Scan(&same); qerr == nil && same > 0 {
			return false, nil
		}
		return false, fmt.Errorf("knowledge.AddNote: note %s: %w", n.ID, domain.ErrConflict)
	}
	if err != nil {
		return false, fmt.Errorf("knowledge.AddNote: %w", err)
	}
	return true, nil
}

// nullText is s, or NULL when it is empty.
func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func scanNote(sc interface{ Scan(...any) error }) (domain.KnowledgeNote, error) {
	var n domain.KnowledgeNote
	var src, kind, codes string
	var inst, pub, fetched int64
	var summary, model sql.NullString
	if err := sc.Scan(&n.ID, &src, &n.URL, &n.Title, &kind, &codes, &inst, &pub, &fetched, &n.ContentHash, &summary, &model); err != nil {
		return domain.KnowledgeNote{}, err
	}
	n.Source, n.Kind, n.Instrument = domain.NoteSource(src), domain.NoteKind(kind), domain.InstrumentID(inst)
	if codes != "" {
		n.Codes = strings.Split(codes, ",")
	}
	n.PublishedAt, n.FetchedAt, n.Summary, n.SummaryModel = fromUS(pub), fromUS(fetched), summary.String, model.String
	return n, nil
}

func (r knowledge) Notes(ctx context.Context, f ports.NoteFilter) ([]domain.KnowledgeNote, error) {
	q, args := "SELECT "+noteCols+" FROM knowledge_notes WHERE 1 = 1", []any{}
	if f.Instrument != nil {
		q, args = q+" AND instrument_id = ?", append(args, int64(*f.Instrument))
	}
	for i, k := range f.Kinds {
		switch {
		case len(f.Kinds) == 1:
			q, args = q+" AND kind = ?", append(args, string(k))
		case i == 0:
			q, args = q+" AND (kind = ?", append(args, string(k))
		case i == len(f.Kinds)-1:
			q, args = q+" OR kind = ?)", append(args, string(k))
		default:
			q, args = q+" OR kind = ?", append(args, string(k))
		}
	}
	if !f.From.IsZero() {
		q, args = q+" AND published_at >= ?", append(args, us(f.From))
	}
	if !f.To.IsZero() {
		q, args = q+" AND published_at <= ?", append(args, us(f.To))
	}
	switch {
	case !f.Before.IsZero() && f.BeforeID != "":
		q, args = q+" AND (published_at < ? OR (published_at = ? AND id < ?))", append(args, us(f.Before), us(f.Before), f.BeforeID)
	case !f.Before.IsZero():
		q, args = q+" AND published_at < ?", append(args, us(f.Before))
	}
	rows, err := r.db.QueryContext(ctx, q+" ORDER BY published_at DESC, id DESC LIMIT ?", append(args, max(f.Limit, 0))...)
	if err != nil {
		return nil, fmt.Errorf("knowledge.Notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.KnowledgeNote
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, fmt.Errorf("knowledge.Notes: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.Notes: %w", err)
	}
	return out, nil
}

func (r knowledge) PurgeNotes(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, "DELETE FROM knowledge_notes WHERE published_at < ?", us(before))
	if err != nil {
		return 0, fmt.Errorf("knowledge.PurgeNotes: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("knowledge.PurgeNotes: %w", err)
	}
	return n, nil
}

func (r knowledge) DeleteNotesOfSource(ctx context.Context, src domain.NoteSource) (int64, error) {
	res, err := r.db.ExecContext(ctx, "DELETE FROM knowledge_notes WHERE source = ?", string(src))
	if err != nil {
		return 0, fmt.Errorf("knowledge.DeleteNotesOfSource: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("knowledge.DeleteNotesOfSource: %w", err)
	}
	return n, nil
}

func (r knowledge) SetNoteSummary(ctx context.Context, id, summary, model string) error {
	if summary == "" || summary != domain.CleanSummary(summary) || len(model) > 128 {
		return fmt.Errorf("knowledge.SetNoteSummary: %w", domain.Invalid("summary", "1 to 400 bytes of clean text, a model of at most 128 bytes"))
	}
	res, err := r.db.ExecContext(ctx, "UPDATE knowledge_notes SET summary = ?, summary_model = ? WHERE id = ?", summary, nullText(model), id)
	if err != nil {
		return fmt.Errorf("knowledge.SetNoteSummary: %w", err)
	}
	// Affected rows are matched rows on both databases (ClientFoundRows).
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("knowledge.SetNoteSummary: note %s: %w", id, cmpErr(err, domain.ErrNotFound))
	}
	return nil
}

const feedCols = "id, instrument_id, url, added_by, added_at, enabled, last_fetch, last_error"

func (r knowledge) AddFeed(ctx context.Context, f domain.KnowledgeFeed) error {
	if err := f.Validate(); err != nil {
		return fmt.Errorf("knowledge.AddFeed: %w", err)
	}
	var n int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM knowledge_feeds WHERE instrument_id = ? AND url = ?", int64(f.Instrument), f.URL).Scan(&n); err != nil {
		return fmt.Errorf("knowledge.AddFeed: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("knowledge.AddFeed: the share has this feed already: %w", domain.ErrConflict)
	}
	_, err := r.db.ExecContext(ctx, "INSERT INTO knowledge_feeds ("+feedCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		f.ID, int64(f.Instrument), f.URL, clip(f.AddedBy, 64), us(f.AddedAt), b2i(f.Enabled), usZ(f.LastFetch), clip(f.LastError, domain.MaxFeedError))
	if isDuplicate(err) {
		return fmt.Errorf("knowledge.AddFeed: feed %s: %w", f.ID, domain.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("knowledge.AddFeed: %w", err)
	}
	return nil
}

func (r knowledge) Feeds(ctx context.Context) ([]domain.KnowledgeFeed, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+feedCols+" FROM knowledge_feeds ORDER BY instrument_id, url, id")
	if err != nil {
		return nil, fmt.Errorf("knowledge.Feeds: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.KnowledgeFeed
	for rows.Next() {
		var f domain.KnowledgeFeed
		var inst, added, enabled, last int64
		if err := rows.Scan(&f.ID, &inst, &f.URL, &f.AddedBy, &added, &enabled, &last, &f.LastError); err != nil {
			return nil, fmt.Errorf("knowledge.Feeds: %w", err)
		}
		f.Instrument, f.AddedAt, f.Enabled, f.LastFetch = domain.InstrumentID(inst), fromUS(added), enabled != 0, fromUSZ(last)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge.Feeds: %w", err)
	}
	return out, nil
}

func (r knowledge) DeleteFeed(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, "DELETE FROM knowledge_feeds WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("knowledge.DeleteFeed: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("knowledge.DeleteFeed: feed %s: %w", id, cmpErr(err, domain.ErrNotFound))
	}
	return nil
}

// cmpErr is err, or fallback when err is nil.
func cmpErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

func (r knowledge) FeedFetched(ctx context.Context, id string, at time.Time, errText string) error {
	res, err := r.db.ExecContext(ctx, "UPDATE knowledge_feeds SET last_fetch = ?, last_error = ? WHERE id = ?",
		usZ(at), domain.Truncate(errText, domain.MaxFeedError), id)
	if err != nil {
		return fmt.Errorf("knowledge.FeedFetched: %w", err)
	}
	// Affected rows are matched rows on both databases (ClientFoundRows).
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("knowledge.FeedFetched: feed %s: %w", id, cmpErr(err, domain.ErrNotFound))
	}
	return nil
}

// Source setting names (knowledge_source_settings.name).
const (
	sourceContact     = "contact"
	sourceSummaries   = "summaries"
	sourceOnPrefix    = "on."
	sourceFetchPrefix = "fetch."
)

func (r knowledge) SourceSettings(ctx context.Context) (domain.SourceSettings, error) {
	st := domain.SourceSettings{On: map[domain.NoteSource]bool{}, LastFetch: map[domain.NoteSource]time.Time{}, LastError: map[domain.NoteSource]string{}}
	rows, err := r.db.QueryContext(ctx, "SELECT name, value, updated_at, updated_by FROM knowledge_source_settings ORDER BY name")
	if err != nil {
		return domain.SourceSettings{}, fmt.Errorf("knowledge.SourceSettings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, value, by string
		var at int64
		if err := rows.Scan(&name, &value, &at, &by); err != nil {
			return domain.SourceSettings{}, fmt.Errorf("knowledge.SourceSettings: %w", err)
		}
		switch {
		case name == sourceContact:
			st.Contact = value
		case name == sourceSummaries:
			st.Summaries = value == "1"
		case strings.HasPrefix(name, sourceOnPrefix):
			if src := domain.NoteSource(strings.TrimPrefix(name, sourceOnPrefix)); src.Valid() {
				st.On[src] = value == "1"
			}
		case strings.HasPrefix(name, sourceFetchPrefix):
			if src := domain.NoteSource(strings.TrimPrefix(name, sourceFetchPrefix)); src.Valid() {
				st.LastFetch[src], st.LastError[src] = fromUS(at), value
			}
			continue // a fetch is not a settings change
		}
		if t := fromUS(at); t.After(st.UpdatedAt) {
			st.UpdatedAt, st.UpdatedBy = t, by
		}
	}
	if err := rows.Err(); err != nil {
		return domain.SourceSettings{}, fmt.Errorf("knowledge.SourceSettings: %w", err)
	}
	if err := domain.ValidateContact(st.Contact); err != nil {
		// A stored contact this build refuses is never sent (fail closed: no EDGAR).
		st.Contact = ""
	}
	return st, nil
}

// putSourceRow upserts one settings row in tx (update, else insert).
func putSourceRow(ctx context.Context, tx *sql.Tx, name, value string, at time.Time, by string) error {
	res, err := tx.ExecContext(ctx, "UPDATE knowledge_source_settings SET value = ?, updated_at = ?, updated_by = ? WHERE name = ?", value, us(at), clip(by, 64), name)
	if err != nil {
		return err
	}
	// Affected rows are matched rows on both databases (ClientFoundRows).
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO knowledge_source_settings (name, value, updated_at, updated_by) VALUES (?, ?, ?, ?)", name, value, us(at), clip(by, 64))
	return err
}

func (r knowledge) PutSourceSettings(ctx context.Context, s domain.SourceSettings) (err error) {
	if err := domain.ValidateContact(s.Contact); err != nil {
		return fmt.Errorf("knowledge.PutSourceSettings: %w", err)
	}
	if s.UpdatedAt.IsZero() {
		return fmt.Errorf("knowledge.PutSourceSettings: %w", domain.Invalid("updatedAt", "is required"))
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("knowledge.PutSourceSettings: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = putSourceRow(ctx, tx, sourceContact, s.Contact, s.UpdatedAt, s.UpdatedBy); err != nil {
		return fmt.Errorf("knowledge.PutSourceSettings: %w", err)
	}
	summaries := "0"
	if s.Summaries {
		summaries = "1"
	}
	if err = putSourceRow(ctx, tx, sourceSummaries, summaries, s.UpdatedAt, s.UpdatedBy); err != nil {
		return fmt.Errorf("knowledge.PutSourceSettings: %w", err)
	}
	for _, src := range domain.NoteSources {
		v := "0"
		if s.On[src] {
			v = "1"
		}
		if err = putSourceRow(ctx, tx, sourceOnPrefix+string(src), v, s.UpdatedAt, s.UpdatedBy); err != nil {
			return fmt.Errorf("knowledge.PutSourceSettings: %w", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("knowledge.PutSourceSettings: commit: %w", err)
	}
	return nil
}

func (r knowledge) SourceFetched(ctx context.Context, src domain.NoteSource, at time.Time, errText string) (err error) {
	if !src.Valid() {
		return fmt.Errorf("knowledge.SourceFetched: %w", domain.Invalid("source", "unknown source"))
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("knowledge.SourceFetched: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = putSourceRow(ctx, tx, sourceFetchPrefix+string(src), domain.Truncate(errText, domain.MaxFeedError), at, ""); err != nil {
		return fmt.Errorf("knowledge.SourceFetched: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("knowledge.SourceFetched: commit: %w", err)
	}
	return nil
}
