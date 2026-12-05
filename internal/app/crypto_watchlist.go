package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
)

// The crypto watchlist (R96 96.14; owner's decision D91: "add a crypto watch list and must work
// the same as the stock watch list i.e. ask and search"). Its own list per eToro account
// (ports.CryptoWatchlist), with the share watchlist's search, Ask, add and remove rules,
// limited to crypto coins: a coin is crypto on eToro's crypto exchange and not a pair
// (domain.IsCryptoCoin), and eligible as the coin itself (real, long, leverage 1). Shares,
// ETFs, indices and pairs are refused here, as coins are refused on the share watchlist
// (domain.IsShare is unchanged). Nothing here sends an order; the LLM only names coins.

// cryptoAccount resolves the account of a crypto watchlist action: the share watchlist's
// access rule (need), and an eToro account (Trading 212 has no crypto).
func (s *Service) cryptoAccount(ctx context.Context, p Principal, accountID string, need domain.AccountAccess) (domain.AccountView, error) {
	v, err := s.agentAccount(ctx, p, accountID, need)
	if err != nil {
		return domain.AccountView{}, err
	}
	if v.OnPlatform() == domain.PlatformTrading212 {
		return domain.AccountView{}, fmt.Errorf("%s: %s: %w", v.Name, msgCryptoT212, domain.ErrInvalid)
	}
	return v, nil
}

// CryptoWatchlist lists the coins an account's crypto agent may trade, by symbol (view access;
// accountID "" is the caller's current account).
func (s *Service) CryptoWatchlist(ctx context.Context, p Principal, accountID string) ([]domain.WatchItem, error) {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return nil, err
	}
	items, err := s.d.Store.CryptoWatchlist().List(ctx, v.ID)
	if err != nil {
		return nil, fmt.Errorf("app.CryptoWatchlist: %w", err)
	}
	return items, nil
}

// SearchCrypto searches eToro for coins with the account's keys (trade access, like the share
// watchlist's search, whose search it runs) and returns only the coins: pairs (BTCEUR), ETFs,
// ETPs, indices and shares found by the same text are left out.
func (s *Service) SearchCrypto(ctx context.Context, p Principal, accountID, query string) ([]domain.Instrument, error) {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return nil, err
	}
	if err := s.needBroker(); err != nil {
		return nil, err
	}
	q := strings.TrimSpace(query)
	if n := len([]rune(q)); n < 1 || n > 100 {
		return nil, domain.Invalid("query", "must be 1-100 characters")
	}
	// The text as typed (eToro matches names and symbols); the share markets' ticker variants
	// (".L", ".ASX") find no coin.
	found, err := s.runSearches(ctx, brokerCtx(ctx, v), []string{q})
	if err != nil {
		return nil, fmt.Errorf("app.SearchCrypto: %w", err)
	}
	out := make([]domain.Instrument, 0, len(found))
	for _, in := range found {
		if ok, _ := in.IsCoin(); ok && in.ID > 0 {
			in.Market = domain.MarketCrypto
			out = append(out, in)
		}
	}
	return out, nil
}

// AddToCryptoWatchlist adds a coin to an account's crypto watchlist (trade access, like the
// share watchlist): eToro's instrument must be a coin (domain.IsCryptoCoin: never a pair, an
// ETF, an index or a share) and eToro's eligibility must offer it as the coin itself (real,
// long, leverage 1). The instrument is cached with that eligibility, its stop bounds included,
// either way (so the UI can show why it was refused). Audited, with an event.
func (s *Service) AddToCryptoWatchlist(ctx context.Context, p Principal, accountID string, id domain.InstrumentID) (domain.WatchItem, error) {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return domain.WatchItem{}, err
	}
	if err := s.needBroker(); err != nil {
		return domain.WatchItem{}, err
	}
	if id <= 0 {
		return domain.WatchItem{}, domain.Invalid("instrumentId", "must be positive")
	}
	bctx := brokerCtx(ctx, v)
	ins, err := s.d.Market.Instruments(bctx, []domain.InstrumentID{id})
	if err != nil {
		return domain.WatchItem{}, fmt.Errorf("app.AddToCryptoWatchlist: %w", err)
	}
	i := slices.IndexFunc(ins, func(in domain.Instrument) bool { return in.ID == id })
	if i < 0 {
		return domain.WatchItem{}, domain.Invalid("instrumentId", "eToro does not know this instrument")
	}
	in := ins[i]
	if ok, why := in.IsCoin(); !ok {
		return domain.WatchItem{}, domain.Invalid("instrumentId", "only crypto coins can be added to the crypto watchlist ("+why+")")
	}
	in.Market = domain.MarketCrypto
	els, err := s.d.Broker.Eligibility(bctx, []domain.InstrumentID{id})
	if err != nil {
		return domain.WatchItem{}, fmt.Errorf("app.AddToCryptoWatchlist: %w", err)
	}
	el := domain.Eligibility{Instrument: id, Reason: "eToro gave no eligibility answer"}
	if j := slices.IndexFunc(els, func(e domain.Eligibility) bool { return e.Instrument == id }); j >= 0 {
		el = els[j]
	}
	now := s.d.Clock.Now().UTC()
	if el.CheckedAt.IsZero() {
		el.CheckedAt = now
	}
	if err := s.d.Store.Instruments().Upsert(ctx, in, el, now); err != nil {
		return domain.WatchItem{}, fmt.Errorf("app.AddToCryptoWatchlist: %w", err)
	}
	if !el.RealLong {
		return domain.WatchItem{}, domain.Invalid("instrumentId", "not tradable as the coin itself (real, long, leverage 1): "+cmp.Or(el.Reason, "eToro does not offer it"))
	}
	if err := s.d.Store.CryptoWatchlist().Add(ctx, v.ID, id, p.Username, now); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.WatchItem{}, fmt.Errorf("%s is already on the crypto watchlist: %w", in.Symbol, domain.ErrConflict)
		}
		return domain.WatchItem{}, fmt.Errorf("app.AddToCryptoWatchlist: %w", err)
	}
	s.audit(ctx, p, "crypto_watchlist.add", v.ID+"/"+strconv.FormatInt(int64(id), 10), in.Symbol)
	s.emitFor(ctx, v.ID, p.Username, "crypto_watchlist.added", domain.SeverityInfo, in.Symbol+" added to the crypto watchlist of "+v.Name, in.Name+" (crypto)")
	return domain.WatchItem{Instrument: in, Eligibility: el, AddedBy: p.Username, AddedAt: now}, nil
}

// RemoveFromCryptoWatchlist removes a coin from an account's crypto watchlist (trade access),
// by the share watchlist's rule (R69): not while it is in use, i.e. while cactusTrade holds an
// open position in it or an order of cactusTrade in it is still in flight; what cannot be read
// counts as in use. Audited, with an event.
func (s *Service) RemoveFromCryptoWatchlist(ctx context.Context, p Principal, accountID string, id domain.InstrumentID) error {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return err
	}
	in, _, _ := s.d.Store.Instruments().Get(ctx, id)
	inUse, err := s.watchlistInUse(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("could not check whether %s is in use, so it was not removed: %w: %w",
			cmp.Or(in.Symbol, "the coin"), err, domain.ErrUnavailable)
	}
	if why, ok := inUse[id]; ok {
		return fmt.Errorf("%s is in use and was not removed: %s. Remove it once its positions are closed and no order is in flight: %w",
			cmp.Or(in.Symbol, "the coin"), why, domain.ErrConflict)
	}
	if err := s.d.Store.CryptoWatchlist().Remove(ctx, v.ID, id); err != nil {
		return fmt.Errorf("app.RemoveFromCryptoWatchlist: %w", err)
	}
	s.audit(ctx, p, "crypto_watchlist.remove", v.ID+"/"+strconv.FormatInt(int64(id), 10), in.Symbol)
	s.emitFor(ctx, v.ID, p.Username, "crypto_watchlist.removed", domain.SeverityInfo,
		cmp.Or(in.Symbol, "#"+strconv.FormatInt(int64(id), 10))+" removed from the crypto watchlist of "+v.Name, "")
	return nil
}

// AskCrypto starts answering a plain-language question with crypto coins (trade access, like
// SearchCrypto) and returns the running job at once, as AskInstruments does for shares: the
// research LLM, whose only tool is its provider's web search, is told to name coins only; every
// coin it names is checked (domain.ValidateCryptoPick) and must be one eToro lists as a coin
// (pickCoin). Asking adds nothing: the user adds what they choose. The LLM never reaches the
// broker. It shares the account's question limits with the share watchlist's questions.
func (s *Service) AskCrypto(ctx context.Context, p Principal, accountID, question string) (AskJob, error) {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return AskJob{}, err
	}
	return s.startAsk(ctx, p, v, question, true)
}

// CryptoAskJobs lists an account's latest crypto questions, newest first (trade access).
func (s *Service) CryptoAskJobs(ctx context.Context, p Principal, accountID string) ([]AskJob, error) {
	v, err := s.cryptoAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return nil, err
	}
	return s.asks.list(askJobsKey(v.ID, true)), nil
}

// pickCoin finds the coin a crypto answer names on eToro: an instrument with the pick's
// symbol that is a coin (domain.IsCryptoCoin). Anything else is refused with why.
func (s *Service) pickCoin(ctx, mctx context.Context, v domain.AccountView, p domain.ResearchPick) (domain.Instrument, string) {
	res, err := s.d.Market.Search(mctx, p.Symbol)
	if err != nil {
		s.d.Log.WarnContext(ctx, "crypto question: eToro search failed", "account", v.ID, "symbol", p.Symbol, "err", err)
		return domain.Instrument{}, "eToro could not be asked just now"
	}
	why := "eToro lists no coin " + p.Symbol
	for _, in := range res {
		if !strings.EqualFold(in.Symbol, p.Symbol) || in.ID <= 0 {
			continue
		}
		ok, no := in.IsCoin()
		if ok {
			in.Market = domain.MarketCrypto
			return in, ""
		}
		why = "eToro's " + in.Symbol + " is not a coin: " + no
	}
	return domain.Instrument{}, why
}
