package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runOwnership covers migration 00041 (PLAN R97 97.1, D96): ownership holds, one per subject
// (an eToro position or a Trading 212 ticker), resolved once (compare-and-set: "holder" is
// permanent), listed open or all, oldest first, and gone with their account.
func runOwnership(t *testing.T, s ports.Store, ownerID string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	acct := domain.Account{ID: "acc-hold", Name: "Holds", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	gone := domain.Account{ID: "acc-hold-gone", Name: "Holds gone", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	for _, a := range []domain.Account{acct, gone} {
		if err := s.Accounts().Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	etoro := domain.OwnershipHold{
		AccountID: acct.ID, Platform: domain.PlatformEtoro, PositionID: 9_000_000_001, Instrument: 1001, Direction: domain.Short,
		Amount: 250_00, OpenedAt: t0.Add(-time.Hour), Reason: "order r1 (abandoned) may have opened it; no lookup lists it", CreatedAt: t0,
	}
	t212 := domain.OwnershipHold{
		AccountID: acct.ID, Platform: domain.PlatformTrading212, Ticker: "AAPL_US_EQ", Reason: "a hand sale", CreatedAt: t0.Add(time.Minute),
	}
	// The same position id on another account is another subject.
	elsewhere := etoro
	elsewhere.AccountID, elsewhere.CreatedAt = gone.ID, t0.Add(2*time.Minute)

	t.Run("ownership_holds", func(t *testing.T) {
		hr := s.OwnershipHolds()
		if _, err := hr.Get(ctx, acct.ID, etoro.PositionID, ""); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get before Add: %v", err)
		}
		for _, h := range []domain.OwnershipHold{t212, etoro, elsewhere} {
			if err := hr.Add(ctx, h); err != nil {
				t.Fatalf("Add %s: %v", h.Subject(), err)
			}
		}
		if err := hr.Add(ctx, etoro); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a second hold of a subject: %v", err)
		}
		missing := etoro
		missing.AccountID = "nope"
		if err := hr.Add(ctx, missing); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown account: %v", err)
		}
		bad := etoro
		bad.PositionID = 0
		if err := hr.Add(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("invalid hold: %v", err)
		}
		resolved, _ := etoro.Resolve(domain.HoldHolder, "albie", t0)
		resolved.PositionID = 77
		if err := hr.Add(ctx, resolved); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("a new hold that is already resolved: %v", err)
		}
		got, err := hr.Get(ctx, acct.ID, etoro.PositionID, "")
		if err != nil || got != etoro {
			t.Fatalf("Get = %+v %v\nwant %+v", got, err, etoro)
		}
		if got, err := hr.Get(ctx, acct.ID, 0, t212.Ticker); err != nil || got != t212 {
			t.Fatalf("Get ticker = %+v %v", got, err)
		}
		open, err := hr.ListOpen(ctx, acct.ID)
		if err != nil || len(open) != 2 || open[0] != etoro || open[1] != t212 {
			t.Fatalf("ListOpen = %+v %v", open, err)
		}

		// Resolved once: a second resolution (even the same) is a conflict and changes nothing.
		holder, err := etoro.Resolve(domain.HoldHolder, "albie", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if err := hr.Resolve(ctx, etoro); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("Resolve without a resolution: %v", err)
		}
		if err := hr.Resolve(ctx, holder); err != nil {
			t.Fatal(err)
		}
		ours, _ := etoro.Resolve(domain.HoldOurs, "mallory", t0.Add(2*time.Hour))
		if err := hr.Resolve(ctx, ours); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a second resolution: %v", err)
		}
		if got, err := hr.Get(ctx, acct.ID, etoro.PositionID, ""); err != nil || got != holder {
			t.Fatalf("after resolving = %+v %v\nwant %+v", got, err, holder)
		}
		unknown, _ := domain.OwnershipHold{AccountID: acct.ID, PositionID: 5, Instrument: 1, Direction: domain.Long, Reason: "r", CreatedAt: t0}.
			Resolve(domain.HoldHolder, "albie", t0)
		if err := hr.Resolve(ctx, unknown); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Resolve unknown: %v", err)
		}
		open, err = hr.ListOpen(ctx, acct.ID)
		if err != nil || len(open) != 1 || open[0] != t212 {
			t.Fatalf("ListOpen after resolving = %+v %v", open, err)
		}
		all, err := hr.List(ctx, acct.ID)
		if err != nil || len(all) != 2 || all[0] != holder || all[1] != t212 {
			t.Fatalf("List = %+v %v", all, err)
		}

		// Reopen (97.8): only a Trading 212 ticker hold resolved "ours" opens again.
		again := t212
		again.Reason, again.CreatedAt = "undecidable again", t0.Add(3*time.Hour)
		if err := hr.Reopen(ctx, again); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Reopen an open hold: %v", err)
		}
		tOurs, _ := t212.Resolve(domain.HoldOurs, "albie", t0.Add(2*time.Hour))
		if err := hr.Resolve(ctx, tOurs); err != nil {
			t.Fatal(err)
		}
		if err := hr.Reopen(ctx, again); err != nil {
			t.Fatalf("Reopen: %v", err)
		}
		if got, err := hr.Get(ctx, acct.ID, 0, t212.Ticker); err != nil || got != again {
			t.Fatalf("after Reopen = %+v %v\nwant %+v", got, err, again)
		}
		etoroAgain := etoro
		etoroAgain.CreatedAt = t0.Add(3 * time.Hour)
		if err := hr.Reopen(ctx, etoroAgain); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("Reopen an eToro hold: %v", err)
		}
		unknownT := again
		unknownT.Ticker = "NOPE_US_EQ"
		if err := hr.Reopen(ctx, unknownT); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Reopen unknown: %v", err)
		}
		tHolder, _ := again.Resolve(domain.HoldHolder, "albie", t0.Add(4*time.Hour))
		if err := hr.Resolve(ctx, tHolder); err != nil {
			t.Fatal(err)
		}
		if err := hr.Reopen(ctx, again); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Reopen a holder hold: %v", err)
		}

		// Gone with the account.
		if err := s.Accounts().Delete(ctx, gone.ID); err != nil {
			t.Fatal(err)
		}
		if all, err := hr.List(ctx, gone.ID); err != nil || len(all) != 0 {
			t.Fatalf("holds survived their account: %+v %v", all, err)
		}
		if _, err := hr.Get(ctx, gone.ID, etoro.PositionID, ""); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get after the account's deletion: %v", err)
		}
	})
}
