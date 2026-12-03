package sources

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// What the client reads (ports.PublicSources). Every method returns structured items only;
// the app turns them into notes (domain.NewNote).

const (
	acceptJSON = "application/json"
	acceptFeed = "application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.8"
	acceptICS  = "text/calendar"
)

// edgarContact checks the contact EDGAR requires in the User-Agent.
func edgarContact(contact string) error {
	if contact == "" || domain.ValidateContact(contact) != nil {
		return ErrNoContact
	}
	return nil
}

// TickerCIKs reads EDGAR's ticker → CIK map (upper-case tickers). Refused without a contact.
func (c *Client) TickerCIKs(ctx context.Context, contact string) (map[string]int64, error) {
	if err := edgarContact(contact); err != nil {
		return nil, err
	}
	body, _, err := c.get(ctx, EndpointTickers.URL(), contact, policy{}, acceptJSON)
	if err != nil {
		return nil, err
	}
	return parseTickers(body)
}

// Filings reads the company's filings published at or after since (EDGAR submissions).
// Refused without a contact.
func (c *Client) Filings(ctx context.Context, contact string, cik int64, since time.Time) ([]domain.SourceItem, error) {
	if err := edgarContact(contact); err != nil {
		return nil, err
	}
	if cik <= 0 || cik > 9_999_999_999 {
		return nil, fmt.Errorf("sources: CIK %d: %w", cik, domain.ErrInvalid)
	}
	body, _, err := c.get(ctx, EndpointSubmissions.URL()+fmt.Sprintf("%010d.json", cik), contact, policy{}, acceptJSON)
	if err != nil {
		return nil, err
	}
	return parseSubmissions(body, cik, since)
}

// FedReleases reads the Federal Reserve's monetary-policy press releases: an FOMC statement
// gets the code "fomc", any other release "monetary". A link off the Fed's site is replaced
// by the feed's address.
func (c *Client) FedReleases(ctx context.Context, contact string) ([]domain.SourceItem, error) {
	body, _, err := c.get(ctx, EndpointFedMonetary.URL(), contact, policy{}, acceptFeed)
	if err != nil {
		return nil, err
	}
	entries, err := parseFeed(body)
	if err != nil {
		return nil, err
	}
	out := make([]domain.SourceItem, 0, len(entries))
	for _, e := range entries {
		code := domain.CodeMonetary
		if strings.Contains(strings.ToLower(e.Title), "fomc statement") {
			code = domain.CodeFOMC
		}
		out = append(out, domain.SourceItem{
			Kind: domain.NoteRelease, Title: e.Title, URL: linkOn(e.Link, HostFed, EndpointFedMonetary.URL()),
			Codes: []string{code}, PublishedAt: e.Published,
		})
	}
	return out, nil
}

// BLSSchedule reads BLS's release schedule: the CPI and Employment Situation releases of
// the last week and the next four months.
func (c *Client) BLSSchedule(ctx context.Context, contact string) ([]domain.SourceItem, error) {
	body, _, err := c.get(ctx, EndpointBLSSchedule.URL(), contact, policy{}, acceptICS)
	if err != nil {
		return nil, err
	}
	return parseICS(body, c.now(), c.ny)
}

// Feed reads an IR feed at feedURL (domain.ValidateFeedURL; redirects only on its host). An
// HTML answer is ErrNotFeed. An item's link that is not an http(s) link is replaced by the
// feed's address.
func (c *Client) Feed(ctx context.Context, contact, feedURL string) ([]domain.SourceItem, error) {
	norm, err := domain.ValidateFeedURL(feedURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(norm)
	if err != nil {
		return nil, fmt.Errorf("sources: %w", err)
	}
	body, mt, err := c.get(ctx, norm, contact, policy{feedHost: strings.ToLower(u.Hostname())}, acceptFeed)
	if err != nil {
		return nil, err
	}
	if mt == "text/html" || mt == "application/xhtml+xml" {
		return nil, fmt.Errorf("sources: %s answered %s: %w", u.Host, mt, ErrNotFeed)
	}
	entries, err := parseFeed(body)
	if err != nil {
		return nil, err
	}
	out := make([]domain.SourceItem, 0, len(entries))
	for _, e := range entries {
		link := strings.TrimSpace(e.Link)
		if !domain.NoteLinkOK(link) {
			link = norm
		}
		out = append(out, domain.SourceItem{Kind: domain.NoteFeedItem, Title: e.Title, URL: link, PublishedAt: e.Published})
	}
	return out, nil
}
