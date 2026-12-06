package app

import (
	"errors"
	"fmt"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestKnowledgeWhatIf: each learnt trade is replayed against the knowledge version current when
// it was opened; a trade apply mode sized already keeps its result; view access.
func TestKnowledgeWhatIf(t *testing.T) {
	k := newKnowledgeEnv(t)
	empty, err := k.svc.KnowledgeWhatIf(k.ctx, k.viewer, k.a.ID)
	if err != nil || empty.Trades != 0 || empty.Mode != domain.LearnObserve {
		t.Fatalf("empty %+v %v", empty, err)
	}
	// 12 losing trades, opened before any version: kept as they were.
	for i := range 12 {
		k.closedTrade(t, learnTrade{pos: int64(100 + i), net: -30_00, closed: day(23, 15, i)})
	}
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	// Version 1 skips AAPL. Next day: one trade opened in observe (apply would have skipped it),
	// one apply mode sized already.
	k.clock.Advance(day(24, 21, 30).Sub(k.clock.Now()))
	k.closedTrade(t, learnTrade{pos: 200, net: 50_00, closed: day(24, 16, 0)})
	k.closedTrade(t, learnTrade{pos: 201, net: -30_00, closed: day(24, 17, 0)})
	for pos, reason := range map[int64]string{200: "ok; record: observe: would skip it", 201: "record: apply: shrink $1000 to $500"} {
		d, err := k.store.Decisions().Get(k.ctx, k.a.ID, fmt.Sprintf("dec-%d", pos))
		if err != nil {
			t.Fatal(err)
		}
		d.Risk.Reason = reason
		if err := k.store.Decisions().Update(k.ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	got, err := k.svc.KnowledgeWhatIf(k.ctx, k.viewer, k.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Trades != 14 || got.Actual != 12*-30_00+50_00-30_00 || got.WhatIf != 12*-30_00+0-30_00 {
		t.Fatalf("totals %+v", got.WhatIfApplyResult)
	}
	if got.Kept != 12 || got.Skipped != 1 || got.Applied != 1 || got.Changed != 1 || len(got.Rows) != 1 ||
		got.Rows[0].PositionID != 200 || got.Rows[0].Action != domain.WhatIfSkip || got.Capped {
		t.Fatalf("counts %+v", got)
	}
	if _, err := k.svc.KnowledgeWhatIf(k.ctx, k.stranger, k.a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
}

// TestKnowledgeWhatIfModeFallback: without a word on learning in the decision, a trade opened
// after apply was switched on counts as sized by apply.
func TestKnowledgeWhatIfModeFallback(t *testing.T) {
	k := newKnowledgeEnv(t)
	for i := range 12 {
		k.closedTrade(t, learnTrade{pos: int64(100 + i), net: -30_00, closed: day(23, 15, i)})
	}
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.SetLearnMode(k.ctx, k.admin, k.a.ID, domain.LearnApply); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(day(24, 21, 30).Sub(k.clock.Now()))
	k.closedTrade(t, learnTrade{pos: 300, net: 40_00, closed: day(24, 16, 0)})
	if _, err := k.svc.LearnNow(k.ctx, k.admin, k.a.ID); err != nil {
		t.Fatal(err)
	}
	got, err := k.svc.KnowledgeWhatIf(k.ctx, k.admin, k.a.ID)
	if err != nil || got.Mode != domain.LearnApply || got.Applied != 1 || got.Skipped != 0 || got.WhatIf != got.Actual {
		t.Fatalf("fallback %+v %v", got, err)
	}
}
