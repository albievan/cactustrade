package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// Finnhub (R119): Market News and Company News, read with the owner's API key under the
// Finnhub policy (allowedFinnhub). Only each item's headline, link and time are kept: a note
// is built from structured fields, never from the article or Finnhub's summary.

// maxFinnhubItems bounds the items kept from one answer.
const maxFinnhubItems = 500

// finnhubItem is one news item as Finnhub's OpenAPI schema describes it (MarketNews and
// CompanyNews: the same fields).
type finnhubItem struct {
	Datetime int64  `json:"datetime"`
	Headline string `json:"headline"`
	URL      string `json:"url"`
}

// FinnhubMarketNews reads Finnhub's Market News of one category (domain.FinnhubCategories).
func (c *Client) FinnhubMarketNews(ctx context.Context, key, category string) ([]domain.SourceItem, error) {
	k, err := domain.NormalizeFinnhubKey(key)
	if err != nil {
		return nil, err
	}
	q := url.Values{"category": {category}}
	return c.finnhub(ctx, EndpointFinnhubNews.URL()+"?"+q.Encode(), k)
}

// FinnhubCompanyNews reads Finnhub's Company News of one US ticker published from from to to
// (UTC dates, both included).
func (c *Client) FinnhubCompanyNews(ctx context.Context, key, symbol string, from, to time.Time) ([]domain.SourceItem, error) {
	k, err := domain.NormalizeFinnhubKey(key)
	if err != nil {
		return nil, err
	}
	if !domain.FinnhubSymbol(symbol) || to.Before(from) {
		return nil, fmt.Errorf("sources: Finnhub company news of %q: %w", symbol, domain.ErrInvalid)
	}
	q := url.Values{"symbol": {symbol}, "from": {from.UTC().Format(time.DateOnly)}, "to": {to.UTC().Format(time.DateOnly)}}
	return c.finnhub(ctx, EndpointFinnhubCompany.URL()+"?"+q.Encode(), k)
}

func (c *Client) finnhub(ctx context.Context, rawURL, key string) ([]domain.SourceItem, error) {
	body, _, err := c.getKey(ctx, rawURL, "", policy{finnhub: true}, acceptJSON, key)
	if err != nil {
		return nil, err
	}
	return parseFinnhub(body)
}

// parseFinnhub reads a JSON array of news items into feed items: the headline as the title,
// the article's http(s) link (an item without one is left out) and its time (Unix seconds).
func parseFinnhub(body []byte) ([]domain.SourceItem, error) {
	var items []finnhubItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("sources: Finnhub's answer is not a list of news: %w", err)
	}
	out := make([]domain.SourceItem, 0, min(len(items), maxFinnhubItems))
	for _, it := range items {
		if len(out) == maxFinnhubItems {
			break
		}
		link := strings.TrimSpace(it.URL)
		if !domain.NoteLinkOK(link) || it.Datetime <= 0 {
			continue
		}
		out = append(out, domain.SourceItem{
			Kind: domain.NoteFeedItem, Title: it.Headline, URL: link, PublishedAt: time.Unix(it.Datetime, 0).UTC(),
		})
	}
	return out, nil
}
