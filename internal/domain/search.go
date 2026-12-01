package domain

import (
	"regexp"
	"strings"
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
