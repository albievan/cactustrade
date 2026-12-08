package fakes

import (
	"cmp"
	"context"
	"slices"

	"github.com/albievan/cactustrade/internal/domain"
)

// Shared learnings of the learning hub (PLAN R109), by path. A data reset keeps them.

func (r knowledgeRepo) AddSharedLearning(_ context.Context, l domain.SharedLearning) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.NotesErr != nil {
		return false, r.s.NotesErr
	}
	if err := l.Validate(); err != nil {
		return false, err
	}
	if r.s.shared == nil {
		r.s.shared = map[string]domain.SharedLearning{}
	}
	if _, ok := r.s.shared[l.Path]; ok {
		return false, nil
	}
	for _, x := range r.s.shared {
		if x.ID == l.ID {
			return false, domain.ErrConflict
		}
	}
	l.UploadedAt, l.ImportedAt, l.Body = truncUS(l.UploadedAt), truncUS(l.ImportedAt), slices.Clone(l.Body)
	r.s.shared[l.Path] = l
	return true, nil
}

func (r knowledgeRepo) SharedLearnings(_ context.Context, limit int) ([]domain.SharedLearning, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.NotesErr != nil {
		return nil, r.s.NotesErr
	}
	out := make([]domain.SharedLearning, 0, len(r.s.shared))
	for _, l := range r.s.shared {
		l.Body = slices.Clone(l.Body)
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b domain.SharedLearning) int {
		return cmp.Or(b.UploadedAt.Compare(a.UploadedAt), cmp.Compare(b.Path, a.Path))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r knowledgeRepo) SharedLearningPaths(_ context.Context) ([]string, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.NotesErr != nil {
		return nil, r.s.NotesErr
	}
	out := make([]string, 0, len(r.s.shared))
	for p := range r.s.shared {
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}
