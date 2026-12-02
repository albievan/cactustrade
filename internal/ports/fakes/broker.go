package fakes

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Broker is an in-memory ports.Broker and ports.MarketData. Set Err to make every call
// fail. It never places orders: Open, Cancel and Close are always refused (use SimBroker to
// simulate execution).
type Broker struct {
	mu          sync.Mutex
	Err         error
	Account     domain.Portfolio
	Known       map[domain.InstrumentID]domain.Instrument
	Eligible    map[domain.InstrumentID]domain.Eligibility
	Prices      map[domain.InstrumentID]domain.Quote
	SearchCalls int
	Searches    []string // every query Search was asked, in order
	// SearchFor answers a query (exact text) instead of Known; SearchErr fails one query.
	SearchFor map[string][]domain.Instrument
	SearchErr map[string]error
	// SeeAccount makes Portfolio record the account in the context (LastAccount).
	SeeAccount  bool
	LastAccount domain.Account
	// Bars are the candles per instrument; Inds and Screened feed Industries / Screen.
	Bars      map[domain.InstrumentID][]domain.Candle
	Inds      []domain.Industry
	Screened  map[int64][]domain.Instrument
	EligCalls int
	// History is the trade history: TradeHistory returns the trades closed at or after its
	// since (HistoryErr instead, when set, or Err). HistoryCalls records each call.
	History      []domain.ClosedTrade
	HistoryErr   error
	HistoryCalls []HistoryCall
	// Hook runs at the start of every Instruments call (e.g. to hold a background job).
	Hook func()
}

// HistoryCall is one TradeHistory call: the account it was for and its since.
type HistoryCall struct {
	Account domain.Account
	Since   time.Time
}

var _ ports.Research = (*Broker)(nil)

// Industries returns Inds.
func (b *Broker) Industries(context.Context) ([]domain.Industry, error) { return b.Inds, b.fail() }

// Screen returns Screened[industry].
func (b *Broker) Screen(_ context.Context, industry int64, _ int) ([]domain.Instrument, error) {
	return b.Screened[industry], b.fail()
}

var (
	_ ports.Broker     = (*Broker)(nil)
	_ ports.MarketData = (*Broker)(nil)
)

func (b *Broker) fail() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Err
}

// Portfolio returns Account.
func (b *Broker) Portfolio(ctx context.Context) (domain.Portfolio, error) {
	if b.SeeAccount {
		b.mu.Lock()
		b.LastAccount, _ = ports.AccountFrom(ctx)
		b.mu.Unlock()
	}
	if err := b.fail(); err != nil {
		return domain.Portfolio{}, err
	}
	return b.Account, nil
}

// Eligibility returns Eligible entries (unknown ids: not eligible, "instrument not found").
func (b *Broker) Eligibility(_ context.Context, ids []domain.InstrumentID) ([]domain.Eligibility, error) {
	b.mu.Lock()
	b.EligCalls++
	b.mu.Unlock()
	if err := b.fail(); err != nil {
		return nil, err
	}
	var out []domain.Eligibility
	for _, id := range ids {
		el, ok := b.Eligible[id]
		if !ok {
			el = domain.Eligibility{Instrument: id, Reason: "instrument not found"}
		}
		out = append(out, el)
	}
	return out, nil
}

// Costs returns a fixed spread line.
func (b *Broker) Costs(_ context.Context, _ domain.InstrumentID, _ domain.Direction, _ domain.Cents) ([]domain.CostItem, error) {
	if err := b.fail(); err != nil {
		return nil, err
	}
	return []domain.CostItem{{Type: "marketSpread", Value: 100000, Currency: "USD"}}, nil
}

// TradeHistory returns the History trades closed at or after since.
func (b *Broker) TradeHistory(ctx context.Context, since time.Time) ([]domain.ClosedTrade, error) {
	a, _ := ports.AccountFrom(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.HistoryCalls = append(b.HistoryCalls, HistoryCall{Account: a, Since: since})
	switch {
	case b.HistoryErr != nil:
		return nil, b.HistoryErr
	case b.Err != nil:
		return nil, b.Err
	}
	var out []domain.ClosedTrade
	for _, t := range b.History {
		if !t.ClosedAt.Before(since) {
			out = append(out, t)
		}
	}
	return out, nil
}

// Open is refused.
func (b *Broker) Open(context.Context, domain.OrderIntent) (domain.OrderStatus, error) {
	return domain.OrderStatus{}, domain.ErrUnavailable
}

// Lookup reports unknown.
func (b *Broker) Lookup(_ context.Context, id string, orderID int64) (domain.OrderStatus, error) {
	return domain.OrderStatus{RequestID: id, OrderID: orderID, State: domain.OrderUnknown}, domain.ErrNotFound
}

// Cancel is refused.
func (b *Broker) Cancel(context.Context, int64, string) error { return domain.ErrUnavailable }

// Close is refused.
func (b *Broker) Close(context.Context, int64, domain.InstrumentID, string) (domain.OrderStatus, error) {
	return domain.OrderStatus{}, domain.ErrUnavailable
}

// CloseOrder knows no close order.
func (b *Broker) CloseOrder(context.Context, int64) (domain.OrderStatus, error) {
	return domain.OrderStatus{}, domain.ErrNotFound
}

// Quotes returns Prices for the ids that have one.
func (b *Broker) Quotes(_ context.Context, ids []domain.InstrumentID) ([]domain.Quote, error) {
	if err := b.fail(); err != nil {
		return nil, err
	}
	var out []domain.Quote
	for _, id := range ids {
		if q, ok := b.Prices[id]; ok {
			out = append(out, q)
		}
	}
	return out, nil
}

// Candles returns Bars[id], or an error when there are none.
func (b *Broker) Candles(_ context.Context, id domain.InstrumentID, _ time.Duration, _ int) ([]domain.Candle, error) {
	if err := b.fail(); err != nil {
		return nil, err
	}
	bs, ok := b.Bars[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return bs, nil
}

// Search returns every Known instrument (sorted by id).
func (b *Broker) Search(_ context.Context, query string) ([]domain.Instrument, error) {
	b.mu.Lock()
	b.SearchCalls++
	b.Searches = append(b.Searches, query)
	res, answered := b.SearchFor[query]
	qerr := b.SearchErr[query]
	b.mu.Unlock()
	if err := b.fail(); err != nil {
		return nil, err
	}
	if qerr != nil {
		return nil, qerr
	}
	if answered {
		return slices.Clone(res), nil
	}
	var out []domain.Instrument
	for _, in := range b.Known {
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, c domain.Instrument) int { return int(a.ID - c.ID) })
	return out, nil
}

// Instruments returns the Known ones among ids.
func (b *Broker) Instruments(_ context.Context, ids []domain.InstrumentID) ([]domain.Instrument, error) {
	if b.Hook != nil {
		b.Hook()
	}
	if err := b.fail(); err != nil {
		return nil, err
	}
	var out []domain.Instrument
	for _, id := range ids {
		if in, ok := b.Known[id]; ok {
			out = append(out, in)
		}
	}
	return out, nil
}

// Holdings is an in-memory read-only ports.Holdings. ByAccount answers per account id; an
// account without an entry has no keys (ErrCredentialsMissing), like the real client.
type Holdings struct {
	mu        sync.Mutex
	ByAccount map[string]domain.Holdings
	Errs      map[string]error
	Calls     int
}

var _ ports.Holdings = (*Holdings)(nil)

// Holdings answers for the account in ctx; without one it refuses.
func (h *Holdings) Holdings(ctx context.Context) (domain.Holdings, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Calls++
	a, ok := ports.AccountFrom(ctx)
	if !ok {
		return domain.Holdings{}, domain.ErrUnavailable
	}
	if err := h.Errs[a.ID]; err != nil {
		return domain.Holdings{}, err
	}
	x, ok := h.ByAccount[a.ID]
	if !ok {
		return domain.Holdings{}, fmt.Errorf("keys: %w: %w", domain.ErrCredentialsMissing, domain.ErrUnavailable)
	}
	return x, nil
}

// OAuthConnector is a fake browser sign-in. AuthorizeURL answers
// "https://auth.example/authorize?redirect_uri=…&code_challenge=…&state=…" (state last);
// Exchange records the code and the PKCE verifier and fails with Err when set.
type OAuthConnector struct {
	mu        sync.Mutex
	Err       error
	Exchanged []string // "accountID:code:redirectURI"
	Verifiers []string // the code verifier of each exchange, in order
}

var _ ports.OAuthConnector = (*OAuthConnector)(nil)

// AuthorizeURL returns a fixed address carrying the challenge and state.
func (o *OAuthConnector) AuthorizeURL(ctx context.Context, redirectURI, state, codeChallenge string) (string, error) {
	if _, ok := ports.AccountFrom(ctx); !ok {
		return "", domain.ErrUnavailable
	}
	return "https://auth.example/authorize?redirect_uri=" + redirectURI + "&code_challenge=" + codeChallenge + "&state=" + state, nil
}

// Exchange records the code for the account in ctx.
func (o *OAuthConnector) Exchange(ctx context.Context, code, redirectURI, codeVerifier string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	a, ok := ports.AccountFrom(ctx)
	if !ok {
		return domain.ErrUnavailable
	}
	if o.Err != nil {
		return o.Err
	}
	o.Exchanged = append(o.Exchanged, a.ID+":"+code+":"+redirectURI)
	o.Verifiers = append(o.Verifiers, codeVerifier)
	return nil
}

// Watchlists is a fake ports.PlatformWatchlists: the lists it holds, or Err.
type Watchlists struct {
	Lists []domain.PlatformWatchlist
	Err   error
	Calls int
}

// Watchlists returns the lists (read-only, like eToro's GET).
func (w *Watchlists) Watchlists(context.Context) ([]domain.PlatformWatchlist, error) {
	w.Calls++
	if w.Err != nil {
		return nil, w.Err
	}
	return w.Lists, nil
}
