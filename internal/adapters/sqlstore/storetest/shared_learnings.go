package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runSharedLearnings covers the learning hub's stored files (PLAN R109, migration 00047), on
// SQLite (make test) and MariaDB (make test-int): one row per path, never replaced.
func runSharedLearnings(t *testing.T, s ports.Store, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	k := s.Knowledge()
	mk := func(id, system, stamp string, up time.Time, own bool) domain.SharedLearning {
		return domain.SharedLearning{
			ID: id, Path: "learnings/" + system + "/" + stamp + "-0123456789ab.json", System: system, Own: own,
			AccountID: map[bool]string{true: "acct-1", false: ""}[own], UploadedAt: up, ImportedAt: t0.Add(time.Hour),
			Records: 3, Shares: 2, Body: []byte(`{"format":"cactustrade-learnings/1"}`),
		}
	}
	a := mk("sl-1", "aaaa1111", "20261208T220000Z", t0, false)
	b := mk("sl-2", "bbbb2222", "20261209T220000Z", t0.Add(24*time.Hour), true)
	for _, l := range []domain.SharedLearning{a, b} {
		added, err := k.AddSharedLearning(ctx, l)
		if err != nil || !added {
			t.Fatalf("AddSharedLearning(%s) = %v, %v", l.ID, added, err)
		}
	}
	// The same path again is not added and does not replace the stored row.
	again := a
	again.ID, again.Records, again.Body = "sl-3", 99, []byte("other")
	if added, err := k.AddSharedLearning(ctx, again); err != nil || added {
		t.Fatalf("same path: %v, %v", added, err)
	}
	// Another path with a taken id is a conflict.
	dup := mk("sl-1", "cccc3333", "20261210T220000Z", t0, false)
	if _, err := k.AddSharedLearning(ctx, dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate id: %v", err)
	}
	if _, err := k.AddSharedLearning(ctx, domain.SharedLearning{ID: "x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid: %v", err)
	}
	got, err := k.SharedLearnings(ctx, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("SharedLearnings = %+v, %v", got, err)
	}
	if got[0].ID != "sl-2" || !got[0].Own || got[0].AccountID != "acct-1" || !got[0].UploadedAt.Equal(b.UploadedAt) {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].ID != "sl-1" || got[1].Own || got[1].Records != 3 || got[1].Shares != 2 || string(got[1].Body) != string(a.Body) || !got[1].ImportedAt.Equal(a.ImportedAt) {
		t.Errorf("second = %+v", got[1])
	}
	if one, err := k.SharedLearnings(ctx, 1); err != nil || len(one) != 1 {
		t.Errorf("limit: %d, %v", len(one), err)
	}
	paths, err := k.SharedLearningPaths(ctx)
	if err != nil || len(paths) != 2 || paths[0] != a.Path || paths[1] != b.Path {
		t.Errorf("paths = %v, %v", paths, err)
	}
}
