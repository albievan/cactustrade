package domain

import (
	"slices"
	"strings"
	"time"
)

// Finnhub (R119, owner 2026-12-21): market and company news read from finnhub.io with the
// owner's API key, as notes of SourceFinnhub. Terms (verified 2026-12-21): personal use only,
// never redistributed; the data goes when the subscription does (ClearFinnhubKey).

// FinnhubHost is the only host Finnhub is read from.
const FinnhubHost = "finnhub.io"

// CredFinnhubKey is the owner's Finnhub API key: write-only, encrypted like every secret, sent
// only in the X-Finnhub-Token header to FinnhubHost.
const CredFinnhubKey CredentialName = "knowledge.finnhub_key"

// Finnhub bounds.
const (
	// MaxFinnhubKey bounds the API key (Finnhub's keys are about 20 letters and digits).
	MaxFinnhubKey = 128
	// MaxFinnhubCompanies bounds the shares whose company news one read asks for (at 1.5 s
	// a request, under four minutes and well inside the free plan's per-minute limit).
	MaxFinnhubCompanies = 150
	// FinnhubCompanyBack is how far back company news is asked for the first time; later
	// reads go back to the previous read minus FinnhubCompanyOverlap.
	FinnhubCompanyBack    = 3 * 24 * time.Hour
	FinnhubCompanyOverlap = 24 * time.Hour
)

// FinnhubCategories are the Market News categories Finnhub serves, in display order.
var FinnhubCategories = []string{"general", "forex", "crypto", "merger"}

// FinnhubSettings is what an admin set for Finnhub (the key is stored apart, write-only):
// the Market News categories read (market-wide notes) and whether the watched US shares'
// Company News is read.
type FinnhubSettings struct {
	Categories []string
	Company    bool
}

// DefaultFinnhubSettings is the setting before an admin saves one: general market news and
// the watched shares' company news.
func DefaultFinnhubSettings() FinnhubSettings {
	return FinnhubSettings{Categories: []string{"general"}, Company: true}
}

// Normalize checks the settings and returns them with the categories de-duplicated in
// display order.
func (f FinnhubSettings) Normalize() (FinnhubSettings, error) {
	out := FinnhubSettings{Company: f.Company, Categories: []string{}}
	for _, c := range f.Categories {
		if !slices.Contains(FinnhubCategories, c) {
			return FinnhubSettings{}, Invalid("categories", "general, forex, crypto or merger")
		}
	}
	for _, c := range FinnhubCategories {
		if slices.Contains(f.Categories, c) {
			out.Categories = append(out.Categories, c)
		}
	}
	return out, nil
}

// NormalizeFinnhubKey trims a pasted key and checks it: letters and digits only, at most
// MaxFinnhubKey (so it can never break out of the header it is sent in).
func NormalizeFinnhubKey(k string) (string, error) {
	k = strings.TrimSpace(k)
	if k == "" || len(k) > MaxFinnhubKey {
		return "", Invalid("apiKey", "the Finnhub API key: 1 to 128 letters and digits")
	}
	for _, r := range k {
		if !isASCIILetter(r) && !isASCIIDigit(r) {
			return "", Invalid("apiKey", "the Finnhub API key: 1 to 128 letters and digits")
		}
	}
	return k, nil
}

// FinnhubSymbol reports whether sym can be asked for in Company News: an upper-case US
// ticker of letters, digits, '.' and '-' (BRK.B), 1 to 10 characters.
func FinnhubSymbol(sym string) bool {
	if sym == "" || len(sym) > 10 {
		return false
	}
	for _, r := range sym {
		if (r < 'A' || r > 'Z') && !isASCIIDigit(r) && r != '.' && r != '-' {
			return false
		}
	}
	return true
}

func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }
