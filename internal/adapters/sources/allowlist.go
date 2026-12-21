// Package sources reads cactusTrade's public sources (PLAN 85.10, D80): SEC EDGAR filings,
// the Federal Reserve's monetary-policy press releases, BLS's release schedule, and the
// company IR feeds an admin adds per share. This file is its allowlist: the ONLY hosts and
// paths the client may fetch (GET only). allowlist_test.go fails the build when any other
// URL or host literal appears in this package, or a method other than GET.
//
// Verified live on 2026-12-03 (docs/sources.md). home.treasury.gov is not listed: it offers
// no machine-readable release calendar or feed (checked 2026-12-03), so nothing of it is
// fetched.
package sources

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// The fixed hosts.
const (
	HostSEC     = "www.sec.gov"
	HostSECData = "data.sec.gov"
	HostFed     = "www.federalreserve.gov"
	HostBLS     = "www.bls.gov"
	// HostFinnhub is Finnhub's API (R119, verified 2026-12-21): read only with the owner's key,
	// under its own policy (allowedFinnhub), never through allowedFixed.
	HostFinnhub = "finnhub.io"
)

// Endpoint is one allowlisted GET: a host and an exact path, or a path prefix.
type Endpoint struct {
	Source  domain.NoteSource
	Host    string
	Path    string
	Prefix  bool // Path is a prefix (the rest is built from a validated number)
	Purpose string
}

// URL is the endpoint's address (for a prefix: its start).
func (e Endpoint) URL() string { return "https://" + e.Host + e.Path }

// The endpoints the client uses, by name.
var (
	// EndpointTickers is EDGAR's ticker → CIK map.
	EndpointTickers = Endpoint{domain.SourceEDGAR, HostSEC, "/files/company_tickers.json", false, "EDGAR ticker to CIK map (JSON)"}
	// EndpointSubmissions is a company's filings: the prefix + CIK (10 digits) + ".json".
	EndpointSubmissions = Endpoint{domain.SourceEDGAR, HostSECData, "/submissions/CIK", true, "EDGAR submissions of one company (JSON)"}
	// EndpointFedMonetary is the Fed's monetary-policy press releases.
	EndpointFedMonetary = Endpoint{domain.SourceFed, HostFed, "/feeds/press_monetary.xml", false, "Federal Reserve monetary policy press releases (RSS)"}
	// EndpointBLSSchedule is BLS's release schedule.
	EndpointBLSSchedule = Endpoint{domain.SourceBLS, HostBLS, "/schedule/news_release/bls.ics", false, "BLS release schedule (iCalendar)"}
	// EndpointFinnhubNews is Finnhub's Market News: ?category=<one of domain.FinnhubCategories>.
	EndpointFinnhubNews = Endpoint{domain.SourceFinnhub, HostFinnhub, "/api/v1/news", false, "Finnhub market news (JSON)"}
	// EndpointFinnhubCompany is Finnhub's Company News: ?symbol=<ticker>&from=<date>&to=<date>.
	EndpointFinnhubCompany = Endpoint{domain.SourceFinnhub, HostFinnhub, "/api/v1/company-news", false, "Finnhub company news (JSON)"}
)

// Allowlist is every fixed endpoint. A company IR feed is not listed: it is fetched only at
// the address an admin stored (domain.ValidateFeedURL), with redirects kept on its host.
var Allowlist = []Endpoint{EndpointTickers, EndpointSubmissions, EndpointFedMonetary, EndpointBLSSchedule, EndpointFinnhubNews, EndpointFinnhubCompany}

// RobotsPath is read on every host (allowlisted or a feed's) before anything else, once a day.
const RobotsPath = "/robots.txt"

// LinkSECArchives starts the link of an EDGAR filing in a note. It is shown as text and never
// fetched.
const LinkSECArchives = "https://www.sec.gov/Archives/edgar/data/"

// allowedFixed reports whether u is an allowlisted endpoint (or a fixed host's robots.txt):
// https, an allowlisted host on the default port, no credentials, query or fragment.
func allowedFixed(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		return false
	}
	for _, e := range Allowlist {
		if u.Host != e.Host || e.Source == domain.SourceFinnhub { // Finnhub: allowedFinnhub only
			continue
		}
		switch {
		case u.Path == RobotsPath, u.Path == e.Path:
			return true
		case e.Prefix && strings.HasPrefix(u.Path, e.Path):
			return cikFile(strings.TrimPrefix(u.Path, e.Path))
		}
	}
	return false
}

// cikFile reports whether s is "<10 digits>.json", the rest of a submissions path.
func cikFile(s string) bool {
	digits, ok := strings.CutSuffix(s, ".json")
	if !ok || len(digits) != 10 {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// allowedFinnhub reports whether u may be fetched under the Finnhub policy (R119): https to
// finnhub.io on the default port, no credentials or fragment, and either its robots.txt (no
// query) or one of the two news endpoints with exactly its parameters, each checked: a
// Market News category, or a Company News ticker (domain.FinnhubSymbol) and two dates.
func allowedFinnhub(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" || u.Host != HostFinnhub {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	one := func(k string) string {
		if v := q[k]; len(v) == 1 {
			return v[0]
		}
		return ""
	}
	switch u.Path {
	case RobotsPath:
		return u.RawQuery == ""
	case EndpointFinnhubNews.Path:
		return len(q) == 1 && slices.Contains(domain.FinnhubCategories, one("category"))
	case EndpointFinnhubCompany.Path:
		return len(q) == 3 && domain.FinnhubSymbol(one("symbol")) && isDate(one("from")) && isDate(one("to"))
	}
	return false
}

// isDate reports whether s is a YYYY-MM-DD date.
func isDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil && len(s) == len(time.DateOnly)
}
