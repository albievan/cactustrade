package sources

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/albievan/cactustrade/internal/domain"
)

// Parsing: the standard library only (encoding/json, encoding/xml, plain text for the
// iCalendar schedule). Nothing is parsed as HTML; every text becomes a note only through
// domain.NewNote, which cleans it.

// Parse bounds.
const (
	maxFilings    = 100 // newest filings read per company
	maxFeedItems  = 100 // newest items read per feed
	maxICSEvents  = 5_000
	icsPast       = 7 * 24 * time.Hour   // schedule entries kept this far back
	icsAhead      = 120 * 24 * time.Hour // and this far ahead
	maxTickerRows = 50_000
)

// filingForms are the forms kept as notes.
var filingForms = []string{"8-K", "8-K/A", "10-K", "10-K/A", "10-Q", "10-Q/A", "6-K", "20-F", "40-F"}

// parseTickers reads EDGAR's company_tickers.json ({"0": {"cik_str": 320193, "ticker":
// "AAPL", "title": "Apple Inc."}, …}) into upper-case ticker → CIK.
func parseTickers(data []byte) (map[string]int64, error) {
	var raw map[string]struct {
		CIK    int64  `json:"cik_str"`
		Ticker string `json:"ticker"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("sources: company_tickers.json: %w", err)
	}
	if len(raw) > maxTickerRows {
		return nil, fmt.Errorf("sources: company_tickers.json: %d rows", len(raw))
	}
	out := make(map[string]int64, len(raw))
	for _, r := range raw {
		t := strings.ToUpper(domain.CleanCode(r.Ticker))
		if t == "" || r.CIK <= 0 || r.CIK > 9_999_999_999 {
			continue
		}
		if _, dup := out[t]; !dup {
			out[t] = r.CIK
		}
	}
	return out, nil
}

// submissions is the part of EDGAR's submissions JSON that is read: the recent filings as
// parallel arrays, newest first.
type submissions struct {
	Filings struct {
		Recent struct {
			AccessionNumber    []string `json:"accessionNumber"`
			FilingDate         []string `json:"filingDate"`
			AcceptanceDateTime []string `json:"acceptanceDateTime"`
			Form               []string `json:"form"`
			Items              []string `json:"items"`
			PrimaryDocument    []string `json:"primaryDocument"`
		} `json:"recent"`
	} `json:"filings"`
}

// parseSubmissions turns a company's recent filings published at or after since into items:
// the title from the form type and 8-K items (domain.FilingTitle), the codes the form and
// its items, the link the filing's document on www.sec.gov (shown, never fetched).
func parseSubmissions(data []byte, cik int64, since time.Time) ([]domain.SourceItem, error) {
	var s submissions
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("sources: submissions: %w", err)
	}
	r := s.Filings.Recent
	n := min(len(r.AccessionNumber), len(r.FilingDate), len(r.Form))
	var out []domain.SourceItem
	for i := range n {
		if len(out) >= maxFilings {
			break
		}
		form := strings.TrimSpace(r.Form[i])
		if !slices.Contains(filingForms, form) {
			continue
		}
		acc := r.AccessionNumber[i]
		if !accessionOK(acc) {
			continue
		}
		pub, ok := filingTime(at(r.AcceptanceDateTime, i), r.FilingDate[i])
		if !ok || pub.Before(since) {
			continue
		}
		var items []string
		if form == domain.Form8K || form == "8-K/A" {
			for it := range strings.SplitSeq(at(r.Items, i), ",") {
				if it = domain.CleanCode(strings.TrimSpace(it)); it != "" {
					items = append(items, it)
				}
			}
		}
		link := LinkSECArchives + strconv.FormatInt(cik, 10) + "/" + strings.ReplaceAll(acc, "-", "") + "/"
		if doc := at(r.PrimaryDocument, i); docOK(doc) {
			link += doc
		}
		out = append(out, domain.SourceItem{
			Kind: domain.NoteFiling, Title: domain.FilingTitle(form, items), URL: link,
			Codes: append([]string{form}, items...), PublishedAt: pub,
		})
	}
	return out, nil
}

// at is xs[i], or "" when xs is shorter.
func at(xs []string, i int) string {
	if i < len(xs) {
		return xs[i]
	}
	return ""
}

// accessionOK reports whether s is an accession number (0000320193-26-000024).
func accessionOK(s string) bool {
	if len(s) != 20 || s[10] != '-' || s[13] != '-' {
		return false
	}
	for i, r := range s {
		if i != 10 && i != 13 && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// docOK reports whether a primary document's name is safe in a link (letters, digits, '.',
// '_', '-', at most 100 bytes, no "..").
func docOK(s string) bool {
	if s == "" || len(s) > 100 || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// filingTime is a filing's acceptance time, or its filing date (UTC midnight).
func filingTime(accepted, filed string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, accepted); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.DateOnly, filed); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

// feedEntry is one item of an RSS or Atom feed.
type feedEntry struct {
	Title, Link string
	Published   time.Time // zero = none given
}

// rssItem is an RSS 2.0 or 1.0 item.
type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	GUID    string `xml:"guid"`
	PubDate string `xml:"pubDate"`
	DCDate  string `xml:"http://purl.org/dc/elements/1.1/ date"`
}

// atomEntry is an Atom 1.0 entry.
type atomEntry struct {
	Title string `xml:"title"`
	Links []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
	Published string `xml:"published"`
	Updated   string `xml:"updated"`
}

// xmlFeed is an RSS 2.0 (<rss><channel><item>), RSS 1.0 (<rdf:RDF><item>) or Atom (<feed>
// <entry>) document.
type xmlFeed struct {
	XMLName xml.Name
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	Items   []rssItem   `xml:"item"`
	Entries []atomEntry `xml:"entry"`
}

// feedDateLayouts are the date formats feeds use (RFC 822 variants, RFC 3339).
var feedDateLayouts = []string{
	time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 MST", time.RFC822Z, time.RFC822, time.RFC3339, time.RFC3339Nano,
	"Mon, 2 Jan 2006 15:04 -0700", "Mon, 2 Jan 2006 15:04 MST", time.DateOnly,
}

// feedDate reads a feed's date (zero when none is readable).
func feedDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, l := range feedDateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// latin1Reader decodes ISO-8859-1, the one non-UTF-8 charset a feed may declare.
func latin1Reader(charset string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "latin-1", "us-ascii", "ascii":
	default:
		return nil, fmt.Errorf("sources: charset %q: %w", charset, ErrNotFeed)
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, c := range b {
		out.WriteRune(rune(c))
	}
	return &out, nil
}

// parseFeed reads an RSS or Atom feed (encoding/xml, strict, HTML entity names known, no DTD
// or external entity expanded) into at most maxFeedItems entries in document order. Anything
// else — an HTML page among them — is ErrNotFeed.
func parseFeed(data []byte) ([]feedEntry, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	head := bytes.ToLower(bytes.TrimSpace(data[:min(len(data), 512)]))
	if bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html")) {
		return nil, fmt.Errorf("sources: an HTML page: %w", ErrNotFeed)
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	d.Entity = xml.HTMLEntity
	d.CharsetReader = latin1Reader
	var f xmlFeed
	if err := d.Decode(&f); err != nil {
		return nil, fmt.Errorf("sources: %w: %w", ErrNotFeed, err)
	}
	var out []feedEntry
	switch strings.ToLower(f.XMLName.Local) {
	case "rss", "rdf":
		items := f.Channel.Items
		if len(items) == 0 {
			items = f.Items
		}
		for _, it := range items {
			link := strings.TrimSpace(it.Link)
			if link == "" {
				link = strings.TrimSpace(it.GUID)
			}
			pub := it.PubDate
			if pub == "" {
				pub = it.DCDate
			}
			out = append(out, feedEntry{Title: it.Title, Link: link, Published: feedDate(pub)})
		}
	case "feed":
		for _, e := range f.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = strings.TrimSpace(l.Href)
					break
				}
			}
			pub := e.Published
			if pub == "" {
				pub = e.Updated
			}
			out = append(out, feedEntry{Title: e.Title, Link: link, Published: feedDate(pub)})
		}
	default:
		return nil, fmt.Errorf("sources: root element %q: %w", domain.CleanCode(f.XMLName.Local), ErrNotFeed)
	}
	if len(out) > maxFeedItems {
		out = out[:maxFeedItems]
	}
	return out, nil
}

// linkOn returns link when it is an https link on host, else fallback (a fixed source's
// note links only to its own site).
func linkOn(link, host, fallback string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, host) || !domain.NoteLinkOK(link) {
		return fallback
	}
	return link
}

// parseICS reads an iCalendar schedule (RFC 5545, plain text) and keeps the CPI and
// Employment Situation releases starting within [now − icsPast, now + icsAhead], titled with
// their name and scheduled time in New York.
func parseICS(data []byte, now time.Time, ny *time.Location) ([]domain.SourceItem, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("sources: the schedule is not UTF-8")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\n ", ""), "\n\t", "") // unfold
	if !strings.HasPrefix(strings.TrimSpace(text), "BEGIN:VCALENDAR") {
		return nil, fmt.Errorf("sources: not an iCalendar schedule")
	}
	var out []domain.SourceItem
	var summary, start string
	in, events := false, 0
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case line == "BEGIN:VEVENT":
			in, summary, start = true, "", ""
			events++
			if events > maxICSEvents {
				return out, nil
			}
		case line == "END:VEVENT":
			in = false
			if it, ok := icsRelease(summary, start, now, ny); ok {
				out = append(out, it)
			}
		case !in:
		case strings.HasPrefix(line, "SUMMARY"):
			if _, v, ok := strings.Cut(line, ":"); ok {
				summary = icsUnescape(v)
			}
		case strings.HasPrefix(line, "DTSTART"):
			start = line
		}
	}
	return out, nil
}

// icsUnescape undoes iCalendar's text escapes.
func icsUnescape(s string) string {
	return strings.NewReplacer(`\,`, ",", `\;`, ";", `\n`, " ", `\N`, " ", `\\`, `\`).Replace(s)
}

// icsRelease turns one event into a release item when it is CPI or the Employment
// Situation and starts in the window.
func icsRelease(summary, dtstart string, now time.Time, ny *time.Location) (domain.SourceItem, bool) {
	lower := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(summary)), "the ")
	var code string
	switch {
	case strings.HasPrefix(lower, "consumer price index"):
		code = domain.CodeCPI
	case strings.HasPrefix(lower, "employment situation") && !strings.Contains(lower, "veteran"):
		code = domain.CodeJobs
	default:
		return domain.SourceItem{}, false
	}
	t, ok := icsTime(dtstart, ny)
	if !ok || t.Before(now.Add(-icsPast)) || t.After(now.Add(icsAhead)) {
		return domain.SourceItem{}, false
	}
	title := domain.CleanNoteText(summary, domain.MaxNoteTitle-40) + " (scheduled " + t.In(ny).Format("2006-01-02 15:04 MST") + ")"
	return domain.SourceItem{Kind: domain.NoteRelease, Title: title, URL: EndpointBLSSchedule.URL(), Codes: []string{code}, PublishedAt: t}, true
}

// icsTime reads a DTSTART line: UTC ("…Z"), local time in New York (no zone, or an Eastern
// one), or a date (midnight in New York). Any other zone is not read.
func icsTime(line string, ny *time.Location) (time.Time, bool) {
	params, v, ok := strings.Cut(line, ":")
	if !ok {
		return time.Time{}, false
	}
	v = strings.TrimSpace(v)
	if tz := icsParam(params, "TZID"); tz != "" && !strings.Contains(strings.ToLower(tz), "eastern") && tz != "America/New_York" {
		return time.Time{}, false
	}
	switch len(v) {
	case 16:
		t, err := time.Parse("20060102T150405Z", v)
		return t.UTC(), err == nil
	case 15:
		t, err := time.ParseInLocation("20060102T150405", v, ny)
		return t.UTC(), err == nil
	case 8:
		t, err := time.ParseInLocation("20060102", v, ny)
		return t.UTC(), err == nil
	}
	return time.Time{}, false
}

// icsParam returns a property parameter's value ("" when absent).
func icsParam(params, name string) string {
	for p := range strings.SplitSeq(params, ";") {
		if k, v, ok := strings.Cut(p, "="); ok && strings.EqualFold(k, name) {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}
