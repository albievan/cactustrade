package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Knowledge notes from public sources (PLAN 85.10/85.11, D80–D83). After the close (and while
// no market an account trades is open) cactusTrade reads a few fixed public sources — SEC
// EDGAR filings, the Federal Reserve's monetary-policy press releases, BLS's release schedule
// — and the IR feeds an admin added per share, and stores each item as a KnowledgeNote built
// from its structured fields only (form type, 8-K items, release name, feed title). A note is
// public data and untrusted text: it is shown as plain text, never as HTML, and the only use
// a decision makes of it is the event-day shrink (D82), which can never enlarge an entry.

// NoteSource names where a note came from.
type NoteSource string

// The sources (D80). Feeds are the company IR feeds an admin adds per share.
const (
	SourceEDGAR NoteSource = "edgar"
	SourceFed   NoteSource = "fed"
	SourceBLS   NoteSource = "bls"
	SourceFeeds NoteSource = "feeds"
	// SourceFinnhub is Finnhub's market and company news, read with the owner's API key (R119).
	SourceFinnhub NoteSource = "finnhub"
)

// NoteSources lists every source in display order.
var NoteSources = []NoteSource{SourceEDGAR, SourceFed, SourceBLS, SourceFeeds, SourceFinnhub}

// Valid reports whether s is a known source.
func (s NoteSource) Valid() bool { return slices.Contains(NoteSources, s) }

// NoteKind is what a note is.
type NoteKind string

// Note kinds: a company filing, a market-wide release (or a scheduled one), a feed item.
const (
	NoteFiling   NoteKind = "filing"
	NoteRelease  NoteKind = "release"
	NoteFeedItem NoteKind = "feed"
)

// Valid reports whether k is a known kind.
func (k NoteKind) Valid() bool { return k == NoteFiling || k == NoteRelease || k == NoteFeedItem }

// Note codes. A filing's first code is its form type, the rest its 8-K items; a release's
// code names it.
const (
	CodeFOMC     = "fomc"     // an FOMC statement
	CodeMonetary = "monetary" // another monetary-policy press release of the Fed
	CodeCPI      = "cpi"      // the Consumer Price Index release
	CodeJobs     = "jobs"     // the Employment Situation release
	Form8K       = "8-K"
)

// EventReleaseCodes are the market-wide releases that make an event day (D82).
var EventReleaseCodes = []string{CodeFOMC, CodeCPI, CodeJobs}

// Note bounds (the database columns).
const (
	MaxNoteTitle  = 300
	MaxNoteURL    = 2048
	MaxNoteCodes  = 16
	MaxNoteCode   = 16
	MaxNoteSource = 16
	// NoteRetention is how long a note is kept after it was published (D83).
	NoteRetention = 400 * 24 * time.Hour
	// MaxSourceContact bounds the User-Agent contact.
	MaxSourceContact = 200
	// MaxFeedsPerInstrument bounds the IR feeds of one share.
	MaxFeedsPerInstrument = 5
	// MaxMarketFeeds bounds the feeds for all shares (R117: instrument 0, market-wide news).
	MaxMarketFeeds = 20
	// MaxFeedError bounds a feed's or source's stored last error.
	MaxFeedError = 300
)

// KnowledgeNote is one item read from a public source. Instrument 0 = market-wide.
// ContentHash identifies it (NoteHash): the same item read again is not stored twice.
// Summary and SummaryModel are its AI summary (85.12, D81; empty = none): untrusted plain text.
type KnowledgeNote struct {
	ID           string
	Source       NoteSource
	URL          string
	Title        string
	Kind         NoteKind
	Codes        []string
	Instrument   InstrumentID
	PublishedAt  time.Time
	FetchedAt    time.Time
	ContentHash  string
	Summary      string
	SummaryModel string
}

// Validate checks a note before it is stored.
func (n KnowledgeNote) Validate() error {
	switch {
	case n.ID == "" || len(n.ID) > 64:
		return Invalid("id", "1 to 64 bytes")
	case !n.Source.Valid():
		return Invalid("source", "unknown source")
	case !n.Kind.Valid():
		return Invalid("kind", "filing, release or feed")
	case !NoteLinkOK(n.URL):
		return Invalid("url", "an http(s) link of at most 2048 bytes")
	case n.Title == "" || len(n.Title) > MaxNoteTitle || n.Title != CleanNoteText(n.Title, MaxNoteTitle):
		return Invalid("title", "1 to 300 bytes of clean text")
	case len(n.Codes) > MaxNoteCodes:
		return Invalid("codes", "at most 16")
	case n.Instrument < 0:
		return Invalid("instrument", "must not be negative")
	case n.PublishedAt.IsZero() || n.FetchedAt.IsZero():
		return Invalid("publishedAt", "the publication and fetch times are required")
	case n.ContentHash != NoteHash(n.Source, n.Kind, n.Instrument, n.URL, n.Title):
		return Invalid("contentHash", "does not match the note")
	case len(n.Summary) > 4000 || len(n.SummaryModel) > 128:
		return Invalid("summary", "too long")
	}
	for _, c := range n.Codes {
		if c == "" || c != CleanCode(c) {
			return Invalid("codes", "letters, digits, '.', '-' and '/' only, 1 to 16 bytes")
		}
	}
	return nil
}

// NoteHash is a note's identity: SHA-256 over its source, kind, instrument, link and title
// (hex). The publication time is left out, so an item without a date, seen again on the next
// fetch, is still the same note.
func NoteHash(src NoteSource, k NoteKind, inst InstrumentID, link, title string) string {
	h := sha256.New()
	for _, part := range []string{string(src), string(k), strconv.FormatInt(int64(inst), 10), link, title} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// invisible reports runes that change how text looks without showing: bidirectional
// overrides and isolates, zero-width characters and the byte-order mark.
func invisible(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0xFEFF, r == 0x2028, r == 0x2029:
		return true
	}
	return false
}

// CleanNoteText makes untrusted source text safe to store and show as plain text: invalid
// UTF-8 replaced, control and invisible characters dropped, every run of white space one
// space, trimmed, cut to at most limit bytes (domain.Truncate). Markup is not interpreted;
// it stays text (the web shows it as text, never as HTML).
func CleanNoteText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsControl(r), invisible(r):
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return Truncate(b.String(), limit)
}

// CleanCode keeps a note code's safe characters (letters, digits, '.', '-', '/'), at most
// MaxNoteCode bytes.
func CleanCode(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '/') {
			b.WriteRune(r)
		}
		if b.Len() >= MaxNoteCode {
			break
		}
	}
	return b.String()
}

// NoteLinkOK reports whether link is an absolute http(s) URL without credentials, of at
// most MaxNoteURL bytes and without white space or control characters. A note's link is
// shown as text; cactusTrade never fetches it.
func NoteLinkOK(link string) bool {
	if link == "" || len(link) > MaxNoteURL || strings.IndexFunc(link, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// SourceItem is one item a source adapter read, before it becomes a note.
type SourceItem struct {
	Kind        NoteKind
	Title       string
	URL         string
	Codes       []string
	PublishedAt time.Time // zero = the source gave none (the fetch time is used)
}

// NewNote builds a note from an item: the title cleaned, the codes cleaned (empty ones
// dropped, at most MaxNoteCodes), the publication time the fetch time when the item has none,
// the hash computed; then validated.
func NewNote(id string, src NoteSource, inst InstrumentID, it SourceItem, fetched time.Time) (KnowledgeNote, error) {
	n := KnowledgeNote{
		ID: id, Source: src, Kind: it.Kind, Instrument: inst, URL: strings.TrimSpace(it.URL),
		Title: CleanNoteText(it.Title, MaxNoteTitle), PublishedAt: it.PublishedAt.UTC(), FetchedAt: fetched.UTC(),
	}
	if n.PublishedAt.IsZero() {
		n.PublishedAt = n.FetchedAt
	}
	for _, c := range it.Codes {
		if c = CleanCode(c); c != "" && len(n.Codes) < MaxNoteCodes {
			n.Codes = append(n.Codes, c)
		}
	}
	n.ContentHash = NoteHash(n.Source, n.Kind, n.Instrument, n.URL, n.Title)
	return n, n.Validate()
}

// IsEventRelease reports whether the note is a market-wide release that makes an event day
// (D82: FOMC, CPI, jobs).
func (n KnowledgeNote) IsEventRelease() bool {
	return n.Instrument == 0 && n.Kind == NoteRelease && slices.ContainsFunc(n.Codes, func(c string) bool {
		return slices.Contains(EventReleaseCodes, c)
	})
}

// Is8K reports whether the note is an 8-K filing of the instrument's company.
func (n KnowledgeNote) Is8K(inst InstrumentID) bool {
	return inst > 0 && n.Instrument == inst && n.Kind == NoteFiling && len(n.Codes) > 0 && n.Codes[0] == Form8K
}

// EventDayFlags says whether a session has an event (D82): a market-wide release (FOMC, CPI,
// jobs) or an 8-K of the share's company published in (from, to]. The caller picks the window
// (the app: from 24 hours before the session's close to its close).
func EventDayFlags(notes []KnowledgeNote, inst InstrumentID, from, to time.Time) (release, filing bool) {
	for _, n := range notes {
		if !n.PublishedAt.After(from) || n.PublishedAt.After(to) {
			continue
		}
		release = release || n.IsEventRelease()
		filing = filing || n.Is8K(inst)
	}
	return release, filing
}

// form8KItems are short names of the 8-K items (SEC Form 8-K, General Instructions B).
var form8KItems = map[string]string{
	"1.01": "material agreement", "1.02": "agreement ended", "1.03": "bankruptcy or receivership",
	"1.04": "mine safety", "1.05": "cybersecurity incident",
	"2.01": "acquisition or disposal", "2.02": "results of operations", "2.03": "new financial obligation",
	"2.04": "obligation accelerated", "2.05": "exit or disposal costs", "2.06": "material impairment",
	"3.01": "listing notice", "3.02": "unregistered equity sale", "3.03": "holders' rights changed",
	"4.01": "accountant changed", "4.02": "financial statements not to be relied on",
	"5.01": "change in control", "5.02": "directors or officers", "5.03": "articles or bylaws",
	"5.04": "benefit plan trading suspended", "5.05": "code of ethics", "5.06": "shell company status",
	"5.07": "shareholder vote", "5.08": "director nominations",
	"7.01": "Regulation FD disclosure", "8.01": "other events", "9.01": "financial statements and exhibits",
}

// FilingTitle is a filing note's title from its structured fields: the form type, and for an
// 8-K its items with their short names ("8-K: 2.02 results of operations, 9.01 financial
// statements and exhibits").
func FilingTitle(form string, items []string) string {
	form = CleanCode(form)
	if len(items) == 0 {
		return form + " filed"
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		it = CleanCode(it)
		if it == "" {
			continue
		}
		if name, ok := form8KItems[it]; ok {
			it += " " + name
		}
		parts = append(parts, it)
	}
	if len(parts) == 0 {
		return form + " filed"
	}
	return CleanNoteText(form+": "+strings.Join(parts, ", "), MaxNoteTitle)
}

// KnowledgeFeed is a company IR feed (RSS or Atom) an admin added for a share (D80), or a
// news feed for all shares (R117: Instrument 0; its items are market-wide notes).
type KnowledgeFeed struct {
	ID         string
	Instrument InstrumentID
	URL        string
	AddedBy    string
	AddedAt    time.Time
	Enabled    bool
	LastFetch  time.Time
	LastError  string
}

// Validate checks a feed before it is stored.
func (f KnowledgeFeed) Validate() error {
	switch {
	case f.ID == "" || len(f.ID) > 64:
		return Invalid("id", "1 to 64 bytes")
	case f.Instrument < 0:
		return Invalid("instrumentId", "a share, or 0 for all shares")
	case f.AddedAt.IsZero():
		return Invalid("addedAt", "is required")
	}
	u, err := ValidateFeedURL(f.URL)
	if err != nil {
		return err
	}
	if u != f.URL {
		return Invalid("url", "not normalised")
	}
	return nil
}

// PublicAddr reports whether a is an address on the public internet: not loopback, private,
// link-local, multicast, unspecified, carrier-grade NAT (100.64/10) or the IPv6 unique-local
// or documentation ranges, and not ForbiddenHost.
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() || ForbiddenHost(a.String()) {
		return false
	}
	// An IPv4 address carried inside IPv6 (6to4, NAT64) is checked too: such a tunnel could
	// reach a private or metadata address.
	if v4, ok := embeddedIPv4(a); ok && !PublicAddr(v4) {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// Prefixes of IPv6 ranges that carry an IPv4 address.
var (
	sixToFour = netip.MustParsePrefix("2002::/16")
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
)

// embeddedIPv4 returns the IPv4 address inside a 6to4 (2002:AABB:CCDD::, RFC 3056) or a
// NAT64 well-known-prefix (64:ff9b::A.B.C.D, RFC 6052) address.
func embeddedIPv4(a netip.Addr) (netip.Addr, bool) {
	b := a.As16()
	switch {
	case !a.Is6():
		return netip.Addr{}, false
	case sixToFour.Contains(a):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	case nat64.Contains(a):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
	}
	return netip.Addr{}, false
}

// nonPublicPrefixes are ranges netip does not classify that are not on the public internet,
// or that tunnel to addresses the dial guard cannot see: IPv4-compatible (::/96), 6to4
// (2002::/16), NAT64 (64:ff9b::/96 and the local-use 64:ff9b:1::/48), Teredo and other IETF
// protocol assignments (2001::/32), site-local (fec0::/10) and discard-only (100::/64).
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
	nat64, netip.MustParsePrefix("::/96"), sixToFour, netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("100::/64"),
}

// ValidateFeedURL checks an IR feed's address and returns it normalised: https, a host name
// or public address, no credentials or fragment, port 443 or none, not this machine, not a
// local name (.local, .internal, .localhost, .home.arpa, …) and not ForbiddenHost; a port
// of 443 is dropped. What the name
// resolves to is checked again on every dial by the fetching adapter.
func ValidateFeedURL(raw string) (string, error) {
	bad := Invalid("url", "an https address of an RSS or Atom feed on the public internet")
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxNoteURL || !NoteLinkOK(raw) {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Fragment != "" || u.Opaque != "" {
		return "", bad
	}
	if p := u.Port(); p != "" && p != "443" {
		return "", bad
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || ForbiddenHost(host) || IsLoopbackHost(host) || !strings.Contains(host, ".") {
		return "", bad
	}
	for _, suffix := range []string{".local", ".internal", ".localhost", ".home.arpa", ".lan", ".intranet", ".corp"} {
		if strings.HasSuffix(host, suffix) {
			return "", bad
		}
	}
	if a, err := netip.ParseAddr(host); err == nil && !PublicAddr(a) {
		return "", bad
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Host = host // port 443 is the default: dropped
	return u.String(), nil
}

// SourceSettings are the public sources' settings (admin, D80): which sources are on and the
// contact the User-Agent carries (SEC EDGAR requires one), with each source's last fetch.
type SourceSettings struct {
	On      map[NoteSource]bool
	Contact string
	// Summaries switches the AI summaries of new notes on (D81, 85.12; admin, default off).
	Summaries bool
	UpdatedAt time.Time
	UpdatedBy string
	LastFetch map[NoteSource]time.Time
	LastError map[NoteSource]string
}

// Enabled reports whether source s is on. A source never saved by an admin takes its
// default (DefaultSourceOn); every save stores each source, so a saved "off" stays off.
func (s SourceSettings) Enabled(src NoteSource) bool {
	if v, ok := s.On[src]; ok {
		return v
	}
	return DefaultSourceOn(src)
}

// DefaultSourceOn is a source's setting before an admin saves one: only the Federal
// Reserve, whose terms were verified (public domain) and which needs no contact, is on
// (owner, 2026-12-03, R85: "learn from reputable websites"). EDGAR and BLS stay off until
// verified; IR feeds exist only once an admin adds one; AI summaries stay off (D81).
func DefaultSourceOn(src NoteSource) bool {
	_, verified := SourceTermsVerified(src)
	return src == SourceFed && verified
}

// ValidateContact checks the User-Agent contact (an e-mail address or a web address the
// source's operator can reach the owner at): printable ASCII without parentheses or
// backslashes (it sits inside the User-Agent's comment), at most MaxSourceContact bytes;
// empty = none.
func ValidateContact(c string) error {
	if c == "" {
		return nil
	}
	if len(c) > MaxSourceContact || strings.TrimSpace(c) != c {
		return Invalid("contact", "at most 200 characters, no leading or trailing spaces")
	}
	for _, r := range c {
		if r < 0x20 || r > 0x7E || r == '(' || r == ')' || r == '\\' {
			return Invalid("contact", "printable ASCII without parentheses or backslashes")
		}
	}
	if !strings.Contains(c, "@") && !strings.HasPrefix(c, "https://") {
		return Invalid("contact", "an e-mail address or an https address")
	}
	return nil
}

// SourcesUserAgent is the User-Agent cactusTrade sends to the public sources:
// "cactusTrade/<version> (<contact>)", or without the comment when there is no contact.
func SourcesUserAgent(version, contact string) string {
	v := CleanCode(version)
	if v == "" {
		v = "dev"
	}
	if contact == "" || ValidateContact(contact) != nil {
		return "cactusTrade/" + v
	}
	return "cactusTrade/" + v + " (" + contact + ")"
}

// SourceTermsVerified says when a fixed source's robots.txt and terms of use were verified
// live and recorded in docs/sources.md (D80: before it is switched on), or why not; ok is
// false for a source that may not be switched on yet. IR feeds are added one by one by an
// admin, who answers for each (audited).
//
// 2026-12-03 (coder, generic User-Agent without a contact): the Federal Reserve's robots.txt
// (none: 404) and its website policy ("in the public domain", RSS offered) were read, and
// the monetary-policy feed fetched. www.sec.gov and www.bls.gov refused the request (403)
// because the User-Agent carried no contact, so their robots.txt and terms could not be read
// live; they stay off until someone verifies them with the owner's contact set.
func SourceTermsVerified(src NoteSource) (string, bool) {
	switch src {
	case SourceFed:
		return "verified 2026-12-03", true
	case SourceFeeds:
		return "each feed is added by an admin (audited)", true
	case SourceFinnhub:
		// R119, 2026-12-21: finnhub.io/terms-of-service ("strictly for personal use"; data and
		// derived results not redistributed without Finnhub's written approval; data deleted
		// when the subscription ends), /robots.txt (allows /api/) and /static/swagger.json
		// (endpoints, the X-Finnhub-Token header, 429 over the limit) were read.
		return "verified 2026-12-21: personal use only, never redistributed (finnhub.io terms); needs the owner's API key", true
	case SourceEDGAR:
		return "not verified: www.sec.gov refuses a User-Agent without a contact (2026-12-03); verify with the contact set (docs/sources.md)", false
	case SourceBLS:
		return "not verified: www.bls.gov refuses a User-Agent without a contact (2026-12-03); verify with the contact set (docs/sources.md)", false
	}
	return "unknown source", false
}

// SourceHosts are the hosts a fixed source is read from (the sources adapter's allowlist
// must name exactly these; its test checks it). IR feeds have no fixed host.
func SourceHosts(src NoteSource) []string {
	switch src {
	case SourceEDGAR:
		return []string{"www.sec.gov", "data.sec.gov"}
	case SourceFed:
		return []string{"www.federalreserve.gov"}
	case SourceBLS:
		return []string{"www.bls.gov"}
	case SourceFinnhub:
		return []string{FinnhubHost}
	}
	return nil
}

// SourceLabel names a source for people.
func SourceLabel(src NoteSource) string {
	switch src {
	case SourceEDGAR:
		return "SEC EDGAR filings (8-K, 10-Q, 10-K …) of the watchlisted US shares"
	case SourceFed:
		return "Federal Reserve monetary policy press releases (FOMC statements)"
	case SourceBLS:
		return "BLS release schedule (CPI and the Employment Situation)"
	case SourceFeeds:
		return "News and IR feeds (RSS or Atom) added by an admin, for all shares or one share"
	case SourceFinnhub:
		return "Finnhub market and company news (with the owner's API key)"
	}
	return string(src)
}

// fixedSourceDomains are the registrable domains of the fixed sources (D80).
var fixedSourceDomains = []string{"sec.gov", "federalreserve.gov", "bls.gov", FinnhubHost}

// FixedSourceDomain reports whether host is a fixed source's registrable domain or a name
// under it (sec.gov, www.sec.gov, efts.sec.gov, …): an IR feed there is refused, since it
// would bypass the source's own endpoints and switch.
func FixedSourceDomain(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	for _, d := range fixedSourceDomains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}
