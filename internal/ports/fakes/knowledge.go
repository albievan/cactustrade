package fakes

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// knowledgeState holds what the accounts learnt (PLAN R85), guarded by Store.mu.
type knowledgeState struct {
	outcomes map[string]map[int64]domain.TradeOutcome // account → position id
	versions map[string]domain.KnowledgeVersion       // version id
	records  map[string][]domain.TrackRecord          // version id
	settings map[string]domain.KnowledgeSettings      // account
}

func (k *knowledgeState) init() {
	if k.outcomes == nil {
		k.outcomes = map[string]map[int64]domain.TradeOutcome{}
		k.versions = map[string]domain.KnowledgeVersion{}
		k.records = map[string][]domain.TrackRecord{}
		k.settings = map[string]domain.KnowledgeSettings{}
	}
}

// counts returns the rows of the wiped knowledge tables.
func (k *knowledgeState) counts() (outcomes, versions, records int) {
	k.init()
	for _, m := range k.outcomes {
		outcomes += len(m)
	}
	for _, rs := range k.records {
		records += len(rs)
	}
	return outcomes, len(k.versions), records
}

// wipe empties what a data reset wipes (the settings are kept).
func (k *knowledgeState) wipe() {
	k.init()
	k.outcomes = map[string]map[int64]domain.TradeOutcome{}
	k.versions = map[string]domain.KnowledgeVersion{}
	k.records = map[string][]domain.TrackRecord{}
}

// deleteAccount cascades an account's deletion.
func (k *knowledgeState) deleteAccount(id string) {
	k.init()
	delete(k.outcomes, id)
	delete(k.settings, id)
	for vid, v := range k.versions {
		if v.AccountID == id {
			delete(k.versions, vid)
			delete(k.records, vid)
		}
	}
}

// Knowledge returns the in-memory knowledge store (PLAN R85).
func (s *Store) Knowledge() ports.KnowledgeRepo { return knowledgeRepo{s} }

type knowledgeRepo struct{ s *Store }

func (r knowledgeRepo) lock() func() {
	r.s.mu.Lock()
	r.s.know.init()
	return r.s.mu.Unlock
}

func truncUS(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func (r knowledgeRepo) UpsertOutcome(_ context.Context, o domain.TradeOutcome) error {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return r.s.KnowledgeErr
	}
	if err := o.Validate(); err != nil {
		return err
	}
	if _, ok := r.s.accounts[o.AccountID]; !ok {
		return domain.ErrNotFound
	}
	o.OpenedAt, o.ClosedAt, o.LearnedAt = truncUS(o.OpenedAt), truncUS(o.ClosedAt), truncUS(o.LearnedAt)
	if r.s.know.outcomes[o.AccountID] == nil {
		r.s.know.outcomes[o.AccountID] = map[int64]domain.TradeOutcome{}
	}
	r.s.know.outcomes[o.AccountID][o.PositionID] = o
	return nil
}

func (r knowledgeRepo) Outcomes(_ context.Context, accountID string, before time.Time, beforePosition int64, limit int) ([]domain.TradeOutcome, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return nil, r.s.KnowledgeErr
	}
	var out []domain.TradeOutcome
	for _, o := range r.s.know.outcomes[accountID] {
		if before.IsZero() || keysetBefore(o.ClosedAt, o.PositionID, before, beforePosition) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b domain.TradeOutcome) int {
		return cmp.Or(b.ClosedAt.Compare(a.ClosedAt), cmp.Compare(b.PositionID, a.PositionID))
	})
	return out[:min(len(out), max(limit, 0))], nil
}

func (r knowledgeRepo) CreateVersion(_ context.Context, v domain.KnowledgeVersion, records []domain.TrackRecord) (domain.KnowledgeVersion, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return domain.KnowledgeVersion{}, r.s.KnowledgeErr
	}
	if err := v.Validate(); err != nil {
		return domain.KnowledgeVersion{}, err
	}
	seen := map[domain.RecordRef]bool{}
	for _, rec := range records {
		if err := rec.Validate(); err != nil {
			return domain.KnowledgeVersion{}, err
		}
		if seen[rec.Ref()] {
			return domain.KnowledgeVersion{}, domain.Invalid("records", fmt.Sprintf("%s %s twice", rec.Scope, rec.Key))
		}
		seen[rec.Ref()] = true
	}
	if _, ok := r.s.accounts[v.AccountID]; !ok {
		return domain.KnowledgeVersion{}, domain.ErrNotFound
	}
	if _, ok := r.s.know.versions[v.ID]; ok {
		return domain.KnowledgeVersion{}, domain.ErrConflict
	}
	v.Seq = 1
	for _, x := range r.s.know.versions {
		if x.AccountID == v.AccountID && x.Seq >= v.Seq {
			v.Seq = x.Seq + 1
		}
	}
	v.CreatedAt, v.Note = truncUS(v.CreatedAt), domain.Truncate(v.Note, domain.MaxKnowledgeNote)
	r.s.know.versions[v.ID] = v
	recs := slices.Clone(records)
	slices.SortFunc(recs, func(a, b domain.TrackRecord) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Key, b.Key))
	})
	r.s.know.records[v.ID] = recs
	return v, nil
}

func (r knowledgeRepo) LatestVersion(_ context.Context, accountID string) (domain.KnowledgeVersion, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return domain.KnowledgeVersion{}, r.s.KnowledgeErr
	}
	var best domain.KnowledgeVersion
	for _, v := range r.s.know.versions {
		if v.AccountID == accountID && v.Seq > best.Seq {
			best = v
		}
	}
	if best.ID == "" {
		return domain.KnowledgeVersion{}, domain.ErrNotFound
	}
	return best, nil
}

func (r knowledgeRepo) Versions(_ context.Context, accountID string, beforeSeq int64, limit int) ([]domain.KnowledgeVersion, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return nil, r.s.KnowledgeErr
	}
	var out []domain.KnowledgeVersion
	for _, v := range r.s.know.versions {
		if v.AccountID == accountID && (beforeSeq <= 0 || v.Seq < beforeSeq) {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b domain.KnowledgeVersion) int { return cmp.Compare(b.Seq, a.Seq) })
	return out[:min(len(out), max(limit, 0))], nil
}

func (r knowledgeRepo) Records(_ context.Context, accountID, versionID string) ([]domain.TrackRecord, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return nil, r.s.KnowledgeErr
	}
	v, ok := r.s.know.versions[versionID]
	if !ok || v.AccountID != accountID {
		return nil, domain.ErrNotFound
	}
	return slices.Clone(r.s.know.records[versionID]), nil
}

func (r knowledgeRepo) Settings(_ context.Context, accountID string) (domain.KnowledgeSettings, error) {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return domain.KnowledgeSettings{}, r.s.KnowledgeErr
	}
	if st, ok := r.s.know.settings[accountID]; ok {
		return st, nil
	}
	return domain.KnowledgeSettings{AccountID: accountID, Mode: domain.DefaultLearnMode}, nil
}

func (r knowledgeRepo) PutSettings(_ context.Context, st domain.KnowledgeSettings) error {
	defer r.lock()()
	if r.s.KnowledgeErr != nil {
		return r.s.KnowledgeErr
	}
	if err := st.Validate(); err != nil {
		return err
	}
	if _, ok := r.s.accounts[st.AccountID]; !ok {
		return domain.ErrNotFound
	}
	st.UpdatedAt = truncUS(st.UpdatedAt)
	r.s.know.settings[st.AccountID] = st
	return nil
}
