package fakes

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Sources is an in-memory ports.PublicSources (85.11): fixed answers per source, an error
// per source, and every call recorded. EDGAR is refused without a contact, as the adapter
// does.
type Sources struct {
	mu      sync.Mutex
	Tickers map[string]int64
	Filed   map[int64][]domain.SourceItem
	Fed     []domain.SourceItem
	BLS     []domain.SourceItem
	Feeds   map[string][]domain.SourceItem
	// FinnhubNews are the market news per category, FinnhubCompany the news per ticker
	// (R119); FinnhubKeys records the key of every Finnhub call.
	FinnhubNews    map[string][]domain.SourceItem
	FinnhubCompany map[string][]domain.SourceItem
	FinnhubKeys    []string
	// Err fails every call of a source (domain.SourceEDGAR, …); FeedErr one feed's address.
	Err     map[domain.NoteSource]error
	FeedErr map[string]error
	// OnCall runs at every call, before its answer (e.g. a test moving its clock).
	OnCall func(call string)
	calls  []string
}

var _ ports.PublicSources = (*Sources)(nil)

// Calls returns the calls made so far ("tickers", "filings 320193", "fed", "bls", "feed
// <url>").
func (f *Sources) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *Sources) record(call string, src domain.NoteSource) error {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	hook, err := f.OnCall, f.Err[src]
	f.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	return err
}

// TickerCIKs implements ports.PublicSources.
func (f *Sources) TickerCIKs(_ context.Context, contact string) (map[string]int64, error) {
	if contact == "" {
		return nil, domain.ErrCredentialsMissing
	}
	if err := f.record("tickers", domain.SourceEDGAR); err != nil {
		return nil, err
	}
	return f.Tickers, nil
}

// Filings implements ports.PublicSources.
func (f *Sources) Filings(_ context.Context, contact string, cik int64, since time.Time) ([]domain.SourceItem, error) {
	if contact == "" {
		return nil, domain.ErrCredentialsMissing
	}
	if err := f.record("filings "+strconv.FormatInt(cik, 10), domain.SourceEDGAR); err != nil {
		return nil, err
	}
	var out []domain.SourceItem
	for _, it := range f.Filed[cik] {
		if !it.PublishedAt.Before(since) {
			out = append(out, it)
		}
	}
	return out, nil
}

// FedReleases implements ports.PublicSources.
func (f *Sources) FedReleases(context.Context) ([]domain.SourceItem, error) {
	if err := f.record("fed", domain.SourceFed); err != nil {
		return nil, err
	}
	return f.Fed, nil
}

// BLSSchedule implements ports.PublicSources.
func (f *Sources) BLSSchedule(context.Context) ([]domain.SourceItem, error) {
	if err := f.record("bls", domain.SourceBLS); err != nil {
		return nil, err
	}
	return f.BLS, nil
}

// Feed implements ports.PublicSources.
func (f *Sources) Feed(_ context.Context, feedURL string) ([]domain.SourceItem, error) {
	if err := f.record("feed "+feedURL, domain.SourceFeeds); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.FeedErr[feedURL]; err != nil {
		return nil, err
	}
	return f.Feeds[feedURL], nil
}

// FinnhubMarketNews implements ports.PublicSources: refused without a key, as the adapter
// does; the call is "finnhub news <category>".
func (f *Sources) FinnhubMarketNews(_ context.Context, key, category string) ([]domain.SourceItem, error) {
	if key == "" {
		return nil, domain.ErrCredentialsMissing
	}
	f.mu.Lock()
	f.FinnhubKeys = append(f.FinnhubKeys, key)
	f.mu.Unlock()
	if err := f.record("finnhub news "+category, domain.SourceFinnhub); err != nil {
		return nil, err
	}
	return f.FinnhubNews[category], nil
}

// FinnhubCompanyNews implements ports.PublicSources: the call is "finnhub company <symbol>
// <from> <to>" (dates).
func (f *Sources) FinnhubCompanyNews(_ context.Context, key, symbol string, from, to time.Time) ([]domain.SourceItem, error) {
	if key == "" {
		return nil, domain.ErrCredentialsMissing
	}
	f.mu.Lock()
	f.FinnhubKeys = append(f.FinnhubKeys, key)
	f.mu.Unlock()
	if err := f.record("finnhub company "+symbol+" "+from.Format(time.DateOnly)+" "+to.Format(time.DateOnly), domain.SourceFinnhub); err != nil {
		return nil, err
	}
	return f.FinnhubCompany[symbol], nil
}
