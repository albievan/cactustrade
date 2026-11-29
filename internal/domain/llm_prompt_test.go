package domain

import (
	"strings"
	"testing"
)

func TestReviewerSystemPrompt(t *testing.T) {
	def := ReviewerSystemPrompt("")
	if !strings.HasPrefix(def, DefaultReviewerInstructions) || !strings.HasSuffix(def, ReviewerRules) {
		t.Errorf("default prompt = %q", def)
	}
	if got := ReviewerSystemPrompt("  \r\n "); got != def {
		t.Errorf("blank instructions must mean the built-in ones: %q", got)
	}
	got := ReviewerSystemPrompt(" Be strict about\r\npenny stocks. ")
	if got != "Be strict about\npenny stocks.\n\n"+ReviewerRules {
		t.Errorf("custom prompt = %q", got)
	}
	// the rules can never be dropped by the instructions
	if !strings.Contains(ReviewerRules, "never increase") || !strings.Contains(ReviewerRules, `"verdict"`) {
		t.Error("the fixed rules lost the no-increase rule or the JSON shape")
	}
}

func TestValidateReviewerInstructions(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		ok   bool
	}{
		{"empty", "", true},
		{"text with breaks and tabs", "Line one\n\tLine two", true},
		{"unicode letters", "Prüfe Aktien sorgfältig — 株式", true},
		{"at the limit", strings.Repeat("é", MaxReviewerInstructions), true},
		{"over the limit", strings.Repeat("a", MaxReviewerInstructions+1), false},
		{"carriage return", "a\rb", false},
		{"nul", "a\x00b", false},
		{"zero-width space", "a\u200bb", false},
		{"bidi override", "a\u202eb", false},
		{"invalid utf-8", "a\xffb", false},
	} {
		err := ValidateReviewerInstructions(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
	if got := NormalizeReviewerInstructions(" a\r\nb "); got != "a\nb" {
		t.Errorf("normalize = %q", got)
	}
}
