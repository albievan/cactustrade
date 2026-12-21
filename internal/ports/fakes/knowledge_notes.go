package fakes

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// notesState holds the notes from public sources, the IR feeds and the source settings
// (85.11), guarded by Store.mu. A data reset keeps all of it.
type notesState struct {
	notes    map[string]domain.KnowledgeNote // id
	feeds    map[string]domain.KnowledgeFeed // id
	settings domain.SourceSettings
}

func (n *notesState) init() {
	if n.notes == nil {
		n.notes = map[string]domain.KnowledgeNote{}
		n.feeds = map[string]domain.KnowledgeFeed{}
		n.settings = domain.SourceSettings{
			On: map[domain.NoteSource]bool{}, LastFetch: map[domain.NoteSource]time.Time{}, LastError: map[domain.NoteSource]string{},
		}
	}
}

func (r knowledgeRepo) lockNotes() (func(), error) {
	r.s.mu.Lock()
	r.s.notes.init()
	if r.s.NotesErr != nil {
		r.s.mu.Unlock()
		return func() {}, r.s.NotesErr
	}
	return r.s.mu.Unlock, nil
}

// NoteCount returns how many notes are stored (tests).
func (s *Store) NoteCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes.init()
	return len(s.notes.notes)
}

func cloneNote(n domain.KnowledgeNote) domain.KnowledgeNote {
	n.Codes = slices.Clone(n.Codes)
	return n
}

func (r knowledgeRepo) AddNote(_ context.Context, n domain.KnowledgeNote) (bool, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return false, err
	}
	if err := n.Validate(); err != nil {
		return false, err
	}
	for _, x := range r.s.notes.notes {
		if x.ContentHash == n.ContentHash {
			return false, nil
		}
	}
	if _, ok := r.s.notes.notes[n.ID]; ok {
		return false, domain.ErrConflict
	}
	n.PublishedAt, n.FetchedAt = truncUS(n.PublishedAt), truncUS(n.FetchedAt)
	r.s.notes.notes[n.ID] = cloneNote(n)
	return true, nil
}

func (r knowledgeRepo) Notes(_ context.Context, f ports.NoteFilter) ([]domain.KnowledgeNote, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return nil, err
	}
	var out []domain.KnowledgeNote
	for _, n := range r.s.notes.notes {
		switch {
		case f.Instrument != nil && n.Instrument != *f.Instrument,
			len(f.Kinds) > 0 && !slices.Contains(f.Kinds, n.Kind),
			!f.From.IsZero() && n.PublishedAt.Before(f.From),
			!f.To.IsZero() && n.PublishedAt.After(f.To),
			!f.Before.IsZero() && !noteBefore(n, f.Before, f.BeforeID):
			continue
		}
		out = append(out, cloneNote(n))
	}
	slices.SortFunc(out, func(a, b domain.KnowledgeNote) int {
		return cmp.Or(b.PublishedAt.Compare(a.PublishedAt), strings.Compare(b.ID, a.ID))
	})
	return out[:min(len(out), max(f.Limit, 0))], nil
}

func (r knowledgeRepo) PurgeNotes(_ context.Context, before time.Time) (int64, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return 0, err
	}
	var n int64
	for id, x := range r.s.notes.notes {
		if x.PublishedAt.Before(before) {
			delete(r.s.notes.notes, id)
			n++
		}
	}
	return n, nil
}

func (r knowledgeRepo) SetNoteSummary(_ context.Context, id, summary, model string) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	if summary == "" || summary != domain.CleanSummary(summary) || len(model) > 128 {
		return domain.Invalid("summary", "1 to 400 bytes of clean text, a model of at most 128 bytes")
	}
	n, ok := r.s.notes.notes[id]
	if !ok {
		return domain.ErrNotFound
	}
	n.Summary, n.SummaryModel = summary, model
	r.s.notes.notes[id] = n
	return nil
}

func (r knowledgeRepo) AddFeed(_ context.Context, f domain.KnowledgeFeed) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	if err := f.Validate(); err != nil {
		return err
	}
	if _, ok := r.s.notes.feeds[f.ID]; ok {
		return domain.ErrConflict
	}
	for _, x := range r.s.notes.feeds {
		if x.Instrument == f.Instrument && x.URL == f.URL {
			return domain.ErrConflict
		}
	}
	f.AddedAt, f.LastFetch = truncUS(f.AddedAt), truncUS(f.LastFetch)
	r.s.notes.feeds[f.ID] = f
	return nil
}

func (r knowledgeRepo) Feeds(context.Context) ([]domain.KnowledgeFeed, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return nil, err
	}
	out := make([]domain.KnowledgeFeed, 0, len(r.s.notes.feeds))
	for _, f := range r.s.notes.feeds {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b domain.KnowledgeFeed) int {
		return cmp.Or(cmp.Compare(a.Instrument, b.Instrument), strings.Compare(a.URL, b.URL), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (r knowledgeRepo) DeleteFeed(_ context.Context, id string) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	if _, ok := r.s.notes.feeds[id]; !ok {
		return domain.ErrNotFound
	}
	delete(r.s.notes.feeds, id)
	return nil
}

func (r knowledgeRepo) FeedFetched(_ context.Context, id string, at time.Time, errText string) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	f, ok := r.s.notes.feeds[id]
	if !ok {
		return domain.ErrNotFound
	}
	f.LastFetch, f.LastError = truncUS(at), domain.Truncate(errText, domain.MaxFeedError)
	r.s.notes.feeds[id] = f
	return nil
}

func (r knowledgeRepo) SourceSettings(context.Context) (domain.SourceSettings, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return domain.SourceSettings{}, err
	}
	st := r.s.notes.settings
	st.On, st.LastFetch, st.LastError = cloneMap(st.On), cloneMap(st.LastFetch), cloneMap(st.LastError)
	return st, nil
}

func cloneMap[K comparable, V any](m map[K]V) map[K]V {
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (r knowledgeRepo) PutSourceSettings(_ context.Context, st domain.SourceSettings) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	if err := domain.ValidateContact(st.Contact); err != nil {
		return err
	}
	if st.UpdatedAt.IsZero() {
		return domain.Invalid("updatedAt", "is required")
	}
	cur := &r.s.notes.settings
	cur.On = map[domain.NoteSource]bool{}
	for _, src := range domain.NoteSources {
		cur.On[src] = st.On[src]
	}
	cur.Contact, cur.Summaries, cur.UpdatedAt, cur.UpdatedBy = st.Contact, st.Summaries, truncUS(st.UpdatedAt), st.UpdatedBy
	return nil
}

func (r knowledgeRepo) SourceFetched(_ context.Context, src domain.NoteSource, at time.Time, errText string) error {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return err
	}
	if !src.Valid() {
		return domain.Invalid("source", "unknown source")
	}
	r.s.notes.settings.LastFetch[src], r.s.notes.settings.LastError[src] = truncUS(at), domain.Truncate(errText, domain.MaxFeedError)
	return nil
}

// noteBefore reports whether n comes after the keyset (before, beforeID) newest first.
func noteBefore(n domain.KnowledgeNote, before time.Time, beforeID string) bool {
	if n.PublishedAt.Before(before) {
		return true
	}
	return beforeID != "" && n.PublishedAt.Equal(before) && n.ID < beforeID
}

func (r knowledgeRepo) DeleteNotesOfSource(_ context.Context, src domain.NoteSource) (int64, error) {
	unlock, err := r.lockNotes()
	defer unlock()
	if err != nil {
		return 0, err
	}
	var n int64
	for id, x := range r.s.notes.notes {
		if x.Source == src {
			delete(r.s.notes.notes, id)
			n++
		}
	}
	return n, nil
}
