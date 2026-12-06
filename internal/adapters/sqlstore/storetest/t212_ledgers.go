package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runT212Ledgers covers migration 00042 (PLAN R97 97.7, D96): one holder ledger per account
// and ticker, saved by compare-and-set on its version (inserted at version 1, then each save
// from the version read), listed by ticker, and gone with its account.
func runT212Ledgers(t *testing.T, s ports.Store, ownerID string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	acct := domain.Account{ID: "acc-ledger", Name: "Ledger", OwnerID: ownerID, Mode: domain.ModeDemo, Platform: domain.PlatformTrading212, CreatedAt: t0, UpdatedAt: t0}
	gone := domain.Account{ID: "acc-ledger-gone", Name: "Ledger gone", OwnerID: ownerID, Mode: domain.ModeDemo, Platform: domain.PlatformTrading212, CreatedAt: t0, UpdatedAt: t0}
	for _, a := range []domain.Account{acct, gone} {
		if err := s.Accounts().Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("t212_ledgers", func(t *testing.T) {
		lr := s.T212Ledgers()
		if _, err := lr.Get(ctx, acct.ID, "AAPL_US_EQ"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get before Save: %v", err)
		}
		l := domain.T212TickerLedger{AccountID: acct.ID, Ticker: "AAPL_US_EQ", Holder: 5_000_000, Taken: 2_000_000, Seen: 13_000_000, UpdatedAt: t0}
		saved, err := lr.Save(ctx, l)
		if err != nil || saved.Version != 1 {
			t.Fatalf("Save new = %+v %v", saved, err)
		}
		if _, err := lr.Save(ctx, l); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a second insert: %v", err)
		}
		got, err := lr.Get(ctx, acct.ID, "AAPL_US_EQ")
		if err != nil || got != saved {
			t.Fatalf("Get = %+v %v, want %+v", got, err, saved)
		}
		next := got
		next.Holder, next.Taken, next.Seen, next.UpdatedAt = 9_000_000, 0, 9_000_000, t0.Add(time.Minute)
		if saved, err = lr.Save(ctx, next); err != nil || saved.Version != 2 {
			t.Fatalf("Save update = %+v %v", saved, err)
		}
		if _, err := lr.Save(ctx, next); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a save from a stale version: %v", err)
		}
		if got, _ := lr.Get(ctx, acct.ID, "AAPL_US_EQ"); got != saved {
			t.Fatalf("after update %+v, want %+v", got, saved)
		}
		missing := l
		missing.AccountID = "nope"
		if _, err := lr.Save(ctx, missing); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown account: %v", err)
		}
		stale := l
		stale.AccountID, stale.Version = "nope", 3
		if _, err := lr.Save(ctx, stale); err == nil {
			t.Fatal("an update of nothing")
		}
		bad := l
		bad.Holder = -1
		if _, err := lr.Save(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("invalid: %v", err)
		}
		for _, tk := range []string{"BARCl_EQ", "MSFT_US_EQ"} {
			if _, err := lr.Save(ctx, domain.T212TickerLedger{AccountID: acct.ID, Ticker: tk, UpdatedAt: t0}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := lr.Save(ctx, domain.T212TickerLedger{AccountID: gone.ID, Ticker: "AAPL_US_EQ", Holder: 1, UpdatedAt: t0}); err != nil {
			t.Fatal(err)
		}
		ls, err := lr.List(ctx, acct.ID)
		if err != nil || len(ls) != 3 || ls[0].Ticker != "AAPL_US_EQ" || ls[1].Ticker != "BARCl_EQ" || ls[2].Ticker != "MSFT_US_EQ" {
			t.Fatalf("List = %+v %v", ls, err)
		}
		if err := s.Accounts().Delete(ctx, gone.ID); err != nil {
			t.Fatal(err)
		}
		if ls, err := lr.List(ctx, gone.ID); err != nil || len(ls) != 0 {
			t.Fatalf("after the account was deleted: %+v %v", ls, err)
		}
	})
}
