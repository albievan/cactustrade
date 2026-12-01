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

func TestQuestion(t *testing.T) {
	if q, err := ValidateQuestion("  the top 10 electric automotive companies "); err != nil || q != "the top 10 electric automotive companies" {
		t.Errorf("ValidateQuestion = %q %v", q, err)
	}
	for _, bad := range []string{"", "ab", "a\x00bc", string(make([]rune, 301))} {
		if _, err := ValidateQuestion(bad); err == nil {
			t.Errorf("ValidateQuestion(%q) passed", bad)
		}
	}
	long := ""
	for range 300 {
		long += "é"
	}
	if _, err := ValidateQuestion(long); err != nil {
		t.Errorf("300 runes refused: %v", err)
	}
	for q, want := range map[string]int{
		"the top 10 electric automotive companies": 10,
		"5 UK banks":          5,
		"top 50 miners":       MaxResearchShares,
		"electric car makers": DefaultQuestionMax,
		"0 companies, top 3":  3,
	} {
		if got := QuestionCount(q); got != want {
			t.Errorf("QuestionCount(%q) = %d, want %d", q, got, want)
		}
	}
}
