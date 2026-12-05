package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestCryptoSession: the crypto session (D88) is 01:00–22:00 UTC on every day, weekends and
// share holidays included, in any year (no table), with the close exclusive.
func TestCryptoSession(t *testing.T) {
	c := mustNew(t)
	for _, tt := range []struct {
		name, at string
		open     bool
		day      string // the session's UTC date
	}{
		{"weekday", "2026-12-07T12:00:00Z", true, "2026-12-07"},
		{"Saturday", "2026-12-05T12:00:00Z", true, "2026-12-05"},
		{"Sunday", "2026-12-06T12:00:00Z", true, "2026-12-06"},
		{"Christmas (shares shut)", "2026-12-25T12:00:00Z", true, "2026-12-25"},
		{"00:59 shut", "2026-12-07T00:59:59Z", false, "2026-12-07"},
		{"01:00 open", "2026-12-07T01:00:00Z", true, "2026-12-07"},
		{"21:59 open", "2026-12-07T21:59:59Z", true, "2026-12-07"},
		{"22:00 shut", "2026-12-07T22:00:00Z", false, "2026-12-07"},
		{"23:30 shut, still that day", "2026-12-07T23:30:00Z", false, "2026-12-07"},
		{"2030 open", "2030-06-15T12:00:00Z", true, "2030-06-15"},
		{"2099 open", "2099-02-28T03:00:00Z", true, "2099-02-28"},
		{"leap day", "2028-02-29T10:00:00Z", true, "2028-02-29"},
		{"a zone other than UTC", "2026-12-07T08:30:00+09:00", false, "2026-12-06"}, // 23:30 UTC on the 6th
	} {
		t.Run(tt.name, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tt.at)
			if err != nil {
				t.Fatal(err)
			}
			open, closeAt, trading, err := c.Session(domain.MarketCrypto, at)
			if err != nil || !trading {
				t.Fatalf("Session = trading %v, %v: crypto trades every day", trading, err)
			}
			if got := open.UTC().Format(time.RFC3339); got != tt.day+"T01:00:00Z" {
				t.Errorf("open = %s", got)
			}
			if got := closeAt.UTC().Format(time.RFC3339); got != tt.day+"T22:00:00Z" {
				t.Errorf("close = %s", got)
			}
			if got := c.IsOpen(domain.MarketCrypto, at); got != tt.open {
				t.Errorf("IsOpen = %v, want %v", got, tt.open)
			}
		})
	}
	if y := c.Years(domain.MarketCrypto); len(y) != 0 {
		t.Fatalf("crypto has holiday tables: %v", y)
	}
}

// TestCryptoSessionLeavesSharesAlone: adding the crypto session changed no share market: the
// same markets with tables, closed at weekends, and a year without a table still fails closed.
func TestCryptoSessionLeavesSharesAlone(t *testing.T) {
	c := mustNew(t)
	if len(c.markets) != len(domain.Markets) {
		t.Fatalf("%d share markets, want %d", len(c.markets), len(domain.Markets))
	}
	for _, m := range domain.Markets {
		if _, ok := c.everyDay[m]; ok {
			t.Fatalf("%s trades every day", m)
		}
		if _, _, trading, err := c.Session(m, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)); trading || err != nil {
			t.Fatalf("%s on a Saturday: trading %v %v", m, trading, err)
		}
		if _, _, trading, err := c.Session(m, time.Date(2030, 6, 17, 12, 0, 0, 0, time.UTC)); trading || err == nil {
			t.Fatalf("%s in 2030: trading %v %v (no table: fail closed)", m, trading, err)
		}
	}
	for _, m := range domain.CryptoMarkets {
		if _, ok := c.markets[m]; ok {
			t.Fatalf("%s has a share table", m)
		}
	}
}

// TestCryptoFlattenAndRiskDay cross-checks the crypto session with the risk rules on every day
// of 2026–2030: flatten due from 21:50 UTC (close−10 min) and not at 21:49, entries refused
// from 21:30 (close−30 min) and allowed at 21:29, and the session inside one risk day (it ends
// at the 22:00 UTC start of the next).
func TestCryptoFlattenAndRiskDay(t *testing.T) {
	c := mustNew(t)
	l := domain.DefaultRiskLimits
	days := 0
	for d := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC); d.Year() < 2031; d = d.AddDate(0, 0, 1) {
		open, closeAt, trading, err := c.Session(domain.MarketCrypto, d)
		if err != nil || !trading {
			t.Fatalf("%s: trading %v %v", d.Format(time.DateOnly), trading, err)
		}
		days++
		day := d.Format(time.DateOnly)
		if closeAt.Sub(open) != 21*time.Hour {
			t.Fatalf("%s: session %s–%s", day, open, closeAt)
		}
		if !domain.FlattenDue(closeAt.Add(-10*time.Minute), closeAt, true, l) || domain.FlattenDue(closeAt.Add(-11*time.Minute), closeAt, true, l) {
			t.Fatalf("%s: flatten not due exactly from close−10 min", day)
		}
		if fa := domain.FlattenAt(closeAt, l).UTC(); fa.Hour() != 21 || fa.Minute() != 50 {
			t.Fatalf("%s: flatten at %s, want 21:50 UTC", day, fa)
		}
		pos := []domain.Position{{ID: 1, Instrument: 1, OpenRate: 100_000_000, StopLossRate: 88_000_000, RealAsset: true, Long: true, Leverage: 1, Asset: domain.AssetCrypto}}
		sess := map[domain.InstrumentID]domain.MarketSession{1: {Known: true, Trading: true, Open: open, Close: closeAt}}
		if len(domain.ExitsDue(pos, sess, closeAt.Add(-10*time.Minute), l, true)) != 1 || len(domain.ExitsDue(pos, sess, closeAt.Add(-11*time.Minute), l, true)) != 0 {
			t.Fatalf("%s: ExitsDue disagrees with FlattenDue", day)
		}
		at30 := closeAt.Add(-30 * time.Minute)
		if dec := domain.AssessEntry(entryAt(at30, open, closeAt)); dec.Allowed || !strings.Contains(dec.Reason, "too close to the close") {
			t.Fatalf("%s: entry at 21:30: %+v", day, dec)
		}
		if dec := domain.AssessEntry(entryAt(at30.Add(-time.Minute), open, closeAt)); !dec.Allowed {
			t.Fatalf("%s: entry at 21:29 refused: %s", day, dec.Reason)
		}
		if domain.AssessEntry(entryAt(open.Add(-time.Minute), open, closeAt)).Allowed {
			t.Fatalf("%s: entry at 00:59 allowed", day)
		}
		if domain.RiskDay(open) != domain.RiskDay(closeAt.Add(-time.Nanosecond)) || domain.RiskDay(open) == domain.RiskDay(closeAt) {
			t.Fatalf("%s: session %s–%s is not one risk day ending at the 22:00 UTC boundary", day, open, closeAt)
		}
	}
	if days != 1826 {
		t.Fatalf("%d days checked, want every day of 2026-2030", days)
	}
}
