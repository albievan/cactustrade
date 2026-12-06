package app

import (
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestLiveSnapshotByAsset (R98): the live view splits the open positions and the day's entries
// into shares and crypto, with each agent's state; the rows add up to the invested-by-exchange
// totals; there is no unknown row.
func TestLiveSnapshotByAsset(t *testing.T) {
	cases := []struct {
		name      string
		portfolio bool
	}{
		{"without a portfolio: the entries only", false},
		{"with a portfolio: entries and positions", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ce := newCryptoTickEnv(t)
			if tr := ce.tick(t); tr.Entries != 2 {
				t.Fatalf("trace = %+v", tr)
			}
			if c.portfolio {
				ce.supervise(t)
			} else {
				ce.svc.rt.views = newViewCache()
			}
			snap, err := ce.svc.LiveSnapshot(ce.ctx, ce.admin, ce.a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.ByAsset) != 2 || snap.ByAsset[0].Asset != domain.AssetShare || snap.ByAsset[1].Asset != domain.AssetCrypto {
				t.Fatalf("rows = %+v", snap.ByAsset)
			}
			share, crypto := snap.ByAsset[0], snap.ByAsset[1]
			if share.Agent != snap.State || crypto.Agent != snap.CryptoState || crypto.Agent != domain.AgentRunning {
				t.Fatalf("agents = %+v / %+v", share, crypto)
			}
			if share.Trades != 1 || crypto.Trades != 1 || share.Traded <= 0 || crypto.Traded <= 0 {
				t.Fatalf("entries = %+v / %+v", share, crypto)
			}
			if crypto.Since.IsZero() || crypto.Since != share.Since || share.Refused != 0 || crypto.Refused != 0 {
				t.Fatalf("days and refusals = %+v / %+v", share, crypto) // both filled today, none refused
			}
			var positions, trades int
			var open, traded domain.Cents
			for _, x := range snap.Exchanges {
				positions, trades, open, traded = positions+x.Positions, trades+x.Trades, open+x.Open, traded+x.Traded
			}
			if share.Positions+crypto.Positions != positions || share.Invested+crypto.Invested != open ||
				share.Trades+crypto.Trades != trades || share.Traded+crypto.Traded != traded {
				t.Fatalf("rows %+v do not add up to the exchanges %+v", snap.ByAsset, snap.Exchanges)
			}
			if !c.portfolio {
				if share.Positions != 0 || crypto.Positions != 0 {
					t.Fatalf("positions without a portfolio: %+v", snap.ByAsset)
				}
				return
			}
			if share.Positions != 1 || crypto.Positions != 1 || crypto.Invested <= 0 {
				t.Fatalf("positions = %+v / %+v", share, crypto)
			}
			for _, p := range snap.Positions {
				row := share
				if p.Asset == domain.AssetCrypto {
					row = crypto
				}
				if row.Invested != p.Amount || row.Unrealised != p.UnrealisedPnL || row.Value != p.Amount+p.UnrealisedPnL {
					t.Fatalf("%s row %+v for %+v", p.Symbol, row, p.Position)
				}
			}
		})
	}
}

// TestLiveSnapshotByAssetT212 (R98): a Trading 212 practice account has no crypto: one shares
// row with its position and its entry.
func TestLiveSnapshotByAssetT212(t *testing.T) {
	x := newT212X(t)
	if _, err := x.place(t, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := x.svc.WarmLiveView(x.ctx, x.owner, x.a.ID); err != nil {
		t.Fatal(err)
	}
	ls, err := x.svc.LiveSnapshot(x.ctx, x.owner, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls.ByAsset) != 1 || ls.ByAsset[0].Asset != domain.AssetShare || ls.ByAsset[0].Positions != 1 || ls.ByAsset[0].Agent != ls.State {
		t.Fatalf("by asset %+v", ls.ByAsset)
	}
}
