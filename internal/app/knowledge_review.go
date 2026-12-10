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

// The reviewer's untrusted context (PLAN 85.13, D81). In apply mode the LLM reviewer sees the
// share's track record (the combined action, with the event day) and up to
// domain.MaxReviewNotes notes published in the last domain.ReviewNotesDays days, of the share
// or market-wide, with their AI summaries. The adapter renders them only inside the delimited
// untrusted block, and the fixed rules say it can never justify a larger size; the verdict is
// still clamped by domain.ApplyVerdict, so the context can shrink or reject a trade and
// nothing else (§2.5).
//
// Observe and off give the reviewer no context (D76: observe changes no order — a context the
// reviewer reads could make it shrink or reject a trade it would otherwise approve). In
// observe the trace says what the reviewer would have been shown (observedContext).

// reviewContext builds the context the reviewer is sent for candidate c of share in: only in
// apply mode (D76), nothing in observe or off. The record comes from the tick's records
// (already read); the notes are read now. An error means the notes could not be read: the
// context then holds the record only (the caller rejects in apply mode, D78).
func (s *Service) reviewContext(ctx context.Context, lt learnTick, in domain.Instrument, c domain.Candidate) (domain.ReviewContext, error) {
	if !lt.mode.Applies() || lt.unreadable() {
		// Off and observe: no context (D76). Unreadable knowledge never gets here in apply
		// (readLearning's error blocks the tick, D78).
		return domain.ReviewContext{}, nil
	}
	return s.buildReviewContext(ctx, lt, in, c)
}

// observedContext says, in observe mode, what the reviewer would have been shown in apply mode
// ("" in off and apply, or with unreadable knowledge). It is written into the trace only; the
// reviewer never sees it.
func (s *Service) observedContext(ctx context.Context, lt learnTick, in domain.Instrument, c domain.Candidate) string {
	if lt.mode != domain.LearnObserve || lt.unreadable() {
		return ""
	}
	rc, err := s.buildReviewContext(ctx, lt, in, c)
	if err != nil {
		return "; observe: not shown to the reviewer (the notes cannot be read)"
	}
	if rc.Empty() {
		return ""
	}
	rec := "no record"
	if rc.Record != nil {
		rec = fmt.Sprintf("the record (%s, %d trades)", rc.Record.Action, rc.Record.Sample)
	}
	return fmt.Sprintf("; observe: would have shown the reviewer %s and %d note(s), not sent (D76)", rec, len(rc.Notes))
}

// buildReviewContext is the context of candidate c of share in, whatever the mode.
func (s *Service) buildReviewContext(ctx context.Context, lt learnTick, in domain.Instrument, c domain.Candidate) (domain.ReviewContext, error) {
	var rc domain.ReviewContext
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
// newest first. Of the market-wide ones, items of the feeds for all shares (R117) take at most
// domain.MaxReviewMarketFeedNotes: a busy news feed never crowds out the rest.
func (s *Service) reviewNotes(ctx context.Context, id domain.InstrumentID) ([]domain.KnowledgeNote, error) {
	now := s.d.Clock.Now().UTC()
	from := now.Add(-domain.ReviewNotesDays * 24 * time.Hour)
	market := domain.InstrumentID(0)
	queries := []ports.NoteFilter{
		{Instrument: &market, From: from, To: now, Kinds: []domain.NoteKind{domain.NoteRelease, domain.NoteFiling}, Limit: domain.MaxReviewNotes},
		{Instrument: &market, From: from, To: now, Kinds: []domain.NoteKind{domain.NoteFeedItem}, Limit: domain.MaxReviewMarketFeedNotes},
	}
	if id != 0 {
		queries = append(queries, ports.NoteFilter{Instrument: &id, From: from, To: now, Limit: domain.MaxReviewNotes})
	}
	var out []domain.KnowledgeNote
	for _, q := range queries {
		ns, err := s.d.Store.Knowledge().Notes(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("reading the notes for the reviewer: %w", err)
		}
		out = append(out, ns...)
	}
	slices.SortFunc(out, func(a, b domain.KnowledgeNote) int {
		return cmp.Or(b.PublishedAt.Compare(a.PublishedAt), strings.Compare(b.ID, a.ID))
	})
	return out[:min(len(out), domain.MaxReviewNotes)], nil
}
