package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runCrypto covers what crypto stores (PLAN R96, migrations 00033–00040): the asset class of
// orders and agent positions, eToro's stop bounds with an instrument's eligibility, and the
// crypto watchlist, a list of its own beside the share watchlist (D91).
func runCrypto(t *testing.T, s ports.Store, ownerID string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	acct := domain.Account{ID: "acc-crypto", Name: "Crypto", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	other := domain.Account{ID: "acc-crypto-2", Name: "Crypto 2", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	for _, a := range []domain.Account{acct, other} {
		if err := s.Accounts().Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	btc := domain.Instrument{ID: 100000, Symbol: "BTC", Name: "Bitcoin", Type: "Crypto", ExchangeID: domain.CryptoExchangeID, Market: domain.MarketCrypto}
	btcEl := domain.Eligibility{
		Instrument: 100000, Symbol: "BTC", RealLong: true, MinPositionAmount: 10_00,
		ShortReason: "not offered as a CFD short at leverage 1", LongStop: domain.StopRange{Min: 1000, Max: 10_000}, CheckedAt: t0,
	}
	eth := domain.Instrument{ID: 100001, Symbol: "ETH", Name: "Ethereum", Type: "Crypto", ExchangeID: domain.CryptoExchangeID, Market: domain.MarketCrypto}
	ethEl := domain.Eligibility{Instrument: 100001, Symbol: "ETH", RealLong: true, LongStop: domain.StopRange{Min: 1000, Max: 10_000}, CheckedAt: t0}
	share := domain.Instrument{ID: 1003, Symbol: "MSFT", Name: "Microsoft", Type: "Stocks", ExchangeID: 4, Market: domain.MarketNYSE, Currency: "USD"}
	shareEl := domain.Eligibility{
		Instrument: 1003, Symbol: "MSFT", RealLong: true, ShortCFD: true, MinPositionAmount: 10_00, MinShortAmount: 50_00,
		LongStop: domain.StopRange{Max: 10_000}, ShortStop: domain.StopRange{Max: 5_000}, CheckedAt: t0,
	}

	t.Run("stop_bounds", func(t *testing.T) {
		ir := s.Instruments()
		for _, x := range []struct {
			in domain.Instrument
			el domain.Eligibility
		}{{btc, btcEl}, {eth, ethEl}, {share, shareEl}} {
			if err := ir.Upsert(ctx, x.in, x.el, t0); err != nil {
				t.Fatal(err)
			}
			in, el, err := ir.Get(ctx, x.in.ID)
			if err != nil || in != x.in || el != x.el {
				t.Fatalf("Get %s = %+v %+v %v\nwant %+v %+v", x.in.Symbol, in, el, err, x.in, x.el)
			}
		}
		// An update replaces the bounds (eToro's answer of the latest check), back to none.
		moved := btcEl
		moved.LongStop, moved.ShortStop, moved.CheckedAt = domain.StopRange{Min: 1500, Max: 5_000}, domain.StopRange{Min: 1, Max: 2}, t0.Add(time.Hour)
		if err := ir.Upsert(ctx, btc, moved, t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, el, err := ir.Get(ctx, btc.ID); err != nil || el != moved {
			t.Fatalf("updated bounds = %+v %v", el, err)
		}
		if err := ir.Upsert(ctx, btc, btcEl, t0); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("crypto_watchlist", func(t *testing.T) { runCryptoWatchlist(t, s, acct.ID, other.ID, btc, btcEl, t0) })

	t.Run("asset_class", func(t *testing.T) {
		or, ap := s.Orders(), s.AgentPositions()
		coin, err := domain.NewOrder(domain.Order{
			RequestID: "crypto-open-1", AccountID: acct.ID, Mode: domain.ModeDemo, Kind: domain.OrderOpen, Direction: domain.Long,
			Platform: domain.PlatformEtoro, Asset: domain.AssetCrypto, Instrument: btc.ID, Amount: 100_00,
			Entry: 50_000_000_000, StopLoss: 44_000_000_000,
		}, t0)
		if err != nil {
			t.Fatal(err)
		}
		shareOpen := newOpen(t, "crypto-share-1", acct.ID, domain.Long, t0.Add(time.Second))
		named := newOpen(t, "crypto-share-2", acct.ID, domain.Long, t0.Add(2*time.Second))
		named.Asset = domain.AssetShare
		for _, o := range []domain.Order{coin, shareOpen, named} {
			if err := or.Create(ctx, o); err != nil {
				t.Fatal(err)
			}
		}
		if g, err := or.Get(ctx, coin.RequestID); err != nil || g != coin || !g.Asset.Crypto() {
			t.Fatalf("crypto order = %+v %v", g, err)
		}
		// A share reads back as the zero value (a share; every row stored before crypto).
		if g, err := or.Get(ctx, shareOpen.RequestID); err != nil || g != shareOpen || g.Asset != "" {
			t.Fatalf("share order = %+v %v", g, err)
		}
		if g, err := or.Get(ctx, named.RequestID); err != nil || g.Asset != "" || g.Asset.Norm() != domain.AssetShare {
			t.Fatalf("named share order = %+v %v", g, err)
		}
		// The asset class survives a state change and is listed.
		sent, _ := coin.Transition(domain.OrderSent, t0.Add(time.Minute), "")
		if err := or.Update(ctx, coin, sent); err != nil {
			t.Fatal(err)
		}
		open, err := or.ListOpen(ctx, acct.ID)
		if err != nil || len(open) != 3 || !open[0].Asset.Crypto() || open[1].Asset != "" || open[2].Asset != "" {
			t.Fatalf("ListOpen = %+v %v", open, err)
		}
		bad := newOpen(t, "crypto-bad-1", acct.ID, domain.Long, t0)
		bad.Asset = "bond"
		if err := or.Create(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("unknown asset class stored: %v", err)
		}
		if _, err := or.Get(ctx, bad.RequestID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a refused order was written: %v", err)
		}

		pc := domain.AgentPosition{AccountID: acct.ID, PositionID: 5_000_000_001, OpenRequestID: coin.RequestID, Instrument: btc.ID, Direction: domain.Long, Asset: domain.AssetCrypto, OpenedAt: t0}
		ps := domain.AgentPosition{AccountID: acct.ID, PositionID: 5_000_000_002, OpenRequestID: shareOpen.RequestID, Instrument: 1001, Direction: domain.Long, OpenedAt: t0.Add(time.Second)}
		for _, p := range []domain.AgentPosition{pc, ps} {
			if err := ap.Add(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		if g, err := ap.Get(ctx, acct.ID, pc.PositionID); err != nil || g != pc {
			t.Fatalf("crypto position = %+v %v", g, err)
		}
		if g, err := ap.Get(ctx, acct.ID, ps.PositionID); err != nil || g != ps || g.Asset != "" {
			t.Fatalf("share position = %+v %v", g, err)
		}
		pc.CloseRequestID = "crypto-close-1"
		if err := ap.Update(ctx, pc); err != nil {
			t.Fatal(err)
		}
		list, err := ap.ListSince(ctx, acct.ID, t0)
		if err != nil || len(list) != 2 || list[0] != pc || list[1] != ps {
			t.Fatalf("ListSince = %+v %v", list, err)
		}
		badPos := ps
		badPos.PositionID, badPos.Asset = 5_000_000_003, "bond"
		if err := ap.Add(ctx, badPos); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("unknown asset class stored on a position: %v", err)
		}
	})
}

// runCryptoWatchlist: the crypto watchlist answers as the share watchlist does, and the two
// lists never see each other's entries.
func runCryptoWatchlist(t *testing.T, s ports.Store, acct, other string, btc domain.Instrument, btcEl domain.Eligibility, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	cw := s.CryptoWatchlist()
	shareBefore, err := s.Watchlist().List(ctx, acct)
	if err != nil {
		t.Fatal(err)
	}
	if err := cw.Add(ctx, acct, 999_999, "admin", t0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Add of an uncached instrument: %v", err)
	}
	if err := cw.Add(ctx, "no-such-account", btc.ID, "admin", t0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	if err := cw.Add(ctx, acct, 100001, "olivia", t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := cw.Add(ctx, acct, btc.ID, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := cw.Add(ctx, acct, btc.ID, "admin", t0); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate Add: %v", err)
	}
	if err := cw.Add(ctx, other, btc.ID, "admin", t0); err != nil {
		t.Fatal(err)
	}
	items, err := cw.List(ctx, acct)
	if err != nil || len(items) != 2 || items[0].Instrument != btc || items[0].Eligibility != btcEl ||
		items[0].AddedBy != "admin" || !items[0].AddedAt.Equal(t0) || items[1].Instrument.Symbol != "ETH" || items[1].AddedBy != "olivia" {
		t.Fatalf("List = %+v %v", items, err)
	}
	if ids, err := cw.Watched(ctx); err != nil || len(ids) != 2 || ids[0] != 100000 || ids[1] != 100001 {
		t.Fatalf("Watched = %v %v", ids, err)
	}
	// The share watchlist never sees a coin, and the crypto list never a share.
	if after, err := s.Watchlist().List(ctx, acct); err != nil || len(after) != len(shareBefore) {
		t.Fatalf("the share watchlist changed: %+v %v", after, err)
	}
	if ids, _ := s.Watchlist().Watched(ctx); slices.Contains(ids, 100000) || slices.Contains(ids, 100001) {
		t.Fatalf("the share watchlist's Watched lists a coin: %v", ids)
	}
	if err := s.Watchlist().Remove(ctx, acct, btc.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the share watchlist removed a coin: %v", err)
	}
	if err := cw.Remove(ctx, acct, 100001); err != nil {
		t.Fatal(err)
	}
	if err := cw.Remove(ctx, acct, 100001); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Remove missing: %v", err)
	}
	if items, _ := cw.List(ctx, acct); len(items) != 1 || items[0].Instrument.ID != btc.ID {
		t.Fatalf("after Remove = %+v", items)
	}
	if items, _ := cw.List(ctx, other); len(items) != 1 {
		t.Fatalf("the other account's list = %+v", items)
	}
	// An account's crypto watchlist goes with the account.
	if err := s.Accounts().Delete(ctx, other); err != nil {
		t.Fatal(err)
	}
	if items, err := cw.List(ctx, other); err != nil || len(items) != 0 {
		t.Fatalf("the crypto watchlist survived its account: %+v %v", items, err)
	}
}
