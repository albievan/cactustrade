package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestFinnhubChecks (R119): settings, the key and the tickers asked for.
func TestFinnhubChecks(t *testing.T) {
	f, err := FinnhubSettings{Categories: []string{"merger", "general", "merger"}, Company: true}.Normalize()
	if err != nil || !slices.Equal(f.Categories, []string{"general", "merger"}) || !f.Company {
		t.Fatalf("normalize %+v %v", f, err)
	}
	if f, err := (FinnhubSettings{}).Normalize(); err != nil || f.Categories == nil || len(f.Categories) != 0 {
		t.Fatalf("empty %+v %v", f, err)
	}
	if _, err := (FinnhubSettings{Categories: []string{"sports"}}).Normalize(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown category: %v", err)
	}
	if d := DefaultFinnhubSettings(); !slices.Equal(d.Categories, []string{"general"}) || !d.Company {
		t.Fatalf("default %+v", d)
	}
	if k, err := NormalizeFinnhubKey(" abc123XYZ\n"); err != nil || k != "abc123XYZ" {
		t.Fatalf("key %q %v", k, err)
	}
	for _, bad := range []string{"", "  ", "abc def", "abc\r\nX-Evil: 1", "abc-123", strings.Repeat("a", MaxFinnhubKey+1)} {
		if _, err := NormalizeFinnhubKey(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("key %q: %v", bad, err)
		}
	}
	for sym, ok := range map[string]bool{"AAPL": true, "BRK.B": true, "BF-B": true, "": false, "aapl": false, "A/B": false, "AAPL&X=1": false, "ABCDEFGHIJK": false} {
		if FinnhubSymbol(sym) != ok {
			t.Errorf("symbol %q", sym)
		}
	}
	if !FixedSourceDomain("finnhub.io") || !FixedSourceDomain("api.finnhub.io") || len(SourceHosts(SourceFinnhub)) != 1 || DefaultSourceOn(SourceFinnhub) {
		t.Fatal("finnhub is a fixed source, off by default")
	}
}
