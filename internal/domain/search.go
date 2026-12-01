package domain

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tickerRoot is a bare ticker as eToro spells it on any market: "CBA", "BARC", "BRK".
var tickerRoot = regexp.MustCompile(`^[A-Za-z0-9]{1,6}$`)

// SearchQueries turns what a user typed into the searches that find the company on every
// market cactusTrade trades (R60): the text as typed first (eToro matches names and symbols),
// then, when it is or ends in a ticker, that ticker on New York (bare), London (".L") and
// Sydney (".ASX"), so "BHP" also finds BHP.L and BHP.ASX and "CBA.ASX" also finds CBA. Each
// query appears once (case-insensitive); the first is always the trimmed text.
func SearchQueries(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	out := []string{text}
	root := strings.ToUpper(text)
	for _, suffix := range []string{".ASX", ".L"} {
		if r, ok := strings.CutSuffix(root, suffix); ok {
			root = r
			break
		}
	}
	if !tickerRoot.MatchString(root) {
		return out
	}
	for _, q := range []string{root, root + ".L", root + ".ASX"} {
		if !strings.EqualFold(q, text) {
			out = append(out, q)
		}
	}
	return out
}

// A question asked in the watchlist search (R61): plain language answered by the research
// LLM with web search, e.g. "the top 10 electric automotive companies".
const (
	MaxQuestionRunes   = 300
	DefaultQuestionMax = 10 // shares asked for when the question names no number
)

// ValidateQuestion trims a question and checks it: 3-300 characters, no control characters.
func ValidateQuestion(q string) (string, error) {
	q = strings.TrimSpace(q)
	if n := utf8.RuneCountInString(q); n < 3 || n > MaxQuestionRunes || strings.ContainsFunc(q, unicode.IsControl) {
		return "", Invalid("question", "3-300 characters, no control characters")
	}
	return q, nil
}

// QuestionCount is how many shares a question asks for: the first whole number in it from 1
// to MaxResearchShares ("top 10" = 10, "5 banks" = 5); DefaultQuestionMax otherwise. A larger
// number is capped at MaxResearchShares.
func QuestionCount(q string) int {
	for _, f := range strings.FieldsFunc(q, func(r rune) bool { return r < '0' || r > '9' }) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 {
			continue
		}
		return min(n, MaxResearchShares)
	}
	return DefaultQuestionMax
}
