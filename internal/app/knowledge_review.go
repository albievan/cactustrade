package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The reviewer's untrusted context (PLAN 85.13, D81). In observe and apply mode the LLM
// reviewer sees the share's track record (the combined action, with the event day) and up to
// domain.MaxReviewNotes notes published in the last domain.ReviewNotesDays days, of the share
// or market-wide, with their AI summaries. The adapter renders them only inside the delimited
// untrusted block, and the fixed rules say it can never justify a larger size; the verdict is
// still clamped by domain.ApplyVerdict, so the context can shrink or reject a trade and
// nothing else (§2.5). Learning off gives the reviewer no context.

// reviewContext builds the context for candidate c of share in. The record comes from the
// tick's records (already read); the notes are read now. An error means the notes could not
// be read: the context then holds the record only (the caller rejects in apply mode, D78).
func (s *Service) reviewContext(ctx context.Context, lt learnTick, in domain.Instrument, c domain.Candidate) (domain.ReviewContext, error) {
	var rc domain.ReviewContext
	if !lt.mode.Learns() || lt.unreadable() {
		// Off: no context. Unreadable knowledge in observe (apply never gets here): the
		// review goes on without it.
		return rc, nil
	}
	if a, _ := lt.action(in, c); a.Sample > 0 {
		rc.Record = &domain.ReviewRecord{Sample: a.Sample, Score: a.Score, Action: domain.ReviewRecordAction(a), Applied: lt.mode.Applies()}
	}
	notes, err := s.reviewNotes(ctx, in.ID)
	if err != nil {
		return rc, err
	}
	for _, n := range notes {
		rc.Notes = append(rc.Notes, domain.ReviewNote{
			Title: n.Title, Kind: n.Kind, Host: noteHost(n.URL), Summary: n.Summary, PublishedAt: n.PublishedAt, MarketWide: n.Instrument == 0,
		})
	}
	return rc, nil
}

// reviewNotes reads the newest notes of the share and the market-wide ones published in the
// last domain.ReviewNotesDays days (not later than now), at most domain.MaxReviewNotes in all,
// newest first.
func (s *Service) reviewNotes(ctx context.Context, id domain.InstrumentID) ([]domain.KnowledgeNote, error) {
	now := s.d.Clock.Now().UTC()
	from := now.Add(-domain.ReviewNotesDays * 24 * time.Hour)
	var out []domain.KnowledgeNote
	for _, inst := range []domain.InstrumentID{id, 0} {
		ns, err := s.d.Store.Knowledge().Notes(ctx, ports.NoteFilter{Instrument: &inst, From: from, To: now, Limit: domain.MaxReviewNotes})
		if err != nil {
			return nil, fmt.Errorf("reading the notes for the reviewer: %w", err)
		}
		out = append(out, ns...)
		if id == 0 {
			break
		}
	}
	slices.SortFunc(out, func(a, b domain.KnowledgeNote) int {
		return cmp.Or(b.PublishedAt.Compare(a.PublishedAt), strings.Compare(b.ID, a.ID))
	})
	return out[:min(len(out), domain.MaxReviewNotes)], nil
}
