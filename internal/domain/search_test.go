package domain

import (
	"slices"
	"testing"
)

func TestSearchQueries(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"bhp", []string{"bhp", "BHP.L", "BHP.ASX"}},
		{"CBA.ASX", []string{"CBA.ASX", "CBA", "CBA.L"}},
		{" barc.l ", []string{"barc.l", "BARC", "BARC.ASX"}},
		{"BHP", []string{"BHP", "BHP.L", "BHP.ASX"}},
		{"Commonwealth Bank", []string{"Commonwealth Bank"}},
		{"BRK.B", []string{"BRK.B"}},
		{"Alphabet", []string{"Alphabet"}},
		{"SAP.DE", []string{"SAP.DE"}},
	} {
		if got := SearchQueries(c.in); !slices.Equal(got, c.want) {
			t.Errorf("SearchQueries(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
