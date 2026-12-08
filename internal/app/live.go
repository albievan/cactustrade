package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/strategy"
)

// The live view of an account (PLAN 6.6b): what the dashboard stream sends. It is built from
// the portfolio view cache and the database only; it never calls eToro (WarmLiveView does,
// through the cache) and no decision is ever taken on it (CLAUDE.md §2.2, §2.6).

const (
	// liveStaleAfter: a snapshot whose portfolio is older than this is marked stale.
	liveStaleAfter = 30 * time.Second
	// liveRecentOrders is how many of the latest orders a snapshot carries.
	liveRecentOrders = 20
	// liveReviews is how many of the latest reviews are searched for each share's regime.
	liveReviews = 500
)

// LivePosition is an open position as the dashboard shows it. Its Asset (domain.Position's)
// labels it a share or crypto (R96): crypto when its cached instrument is, or, for ours, when
// the class stored with it before the open was sent is; Market is CRYPTO for a coin.
type LivePosition struct {
	domain.Position
	Symbol string
	Market domain.Market
	// Ours: cactusTrade opened it (OD1; only these are ever closed by cactusTrade), with the
	// request id of its open order.
	Ours          bool
	OpenRequestID string
	// FlattenAt is when the supervisor closes it today (ours only; zero = its market does
	// not trade today or is unknown).
	FlattenAt time.Time
	// Held: ours, a long open past a close of its market (domain.HeldPastClose, D84).
	Held bool
}

// LiveRegime is the latest regime read for a watchlist share (from its latest review).
type LiveRegime struct {
	Instrument domain.InstrumentID
	Symbol     string
	Market     domain.Market // the share's exchange (for the live order messages)
	// Known: there is a review with regime probabilities; Regime is the most likely one.
	Known  bool
	Regime domain.Regime
	Probs  map[domain.Regime]float64
	At     time.Time
	// Mood is the most likely regime for people (R28: "Trending", "moving steadily one way").
	Mood domain.RegimeText
	// Stance and MayDo say which playbooks may act at the account's current thresholds
	// (its effective aggressiveness and whether shorts are allowed).
	Stance strategy.Stance
	MayDo  string
	// Plans is each playbook's rule on this share and whether it may act now (R108); Check
	// and CheckAt the latest review's summary and time ("" when never reviewed).
	Plans   []strategy.PlaybookPlan
	Check   string
	CheckAt time.Time
}

// LiveSnapshot is an account's live view.
type LiveSnapshot struct {
	Account domain.AccountView
	At      time.Time // when it was built
	// PortfolioKnown: a portfolio is in the view cache, read at PortfolioAt. Stale: there is
	// none, or it is older than liveStaleAfter. Figures and Positions need a portfolio.
	PortfolioKnown bool
	PortfolioAt    time.Time
	Stale          bool
	Figures        domain.LiveFigures
	Positions      []LivePosition
	// OpenOrders are our orders that are not final (oldest first); RecentOrders the latest
	// liveRecentOrders (newest first).
	OpenOrders   []OrderView
	RecentOrders []OrderView
	Regimes      []LiveRegime
	// RegimeLegend explains the market moods (R28).
	RegimeLegend []domain.RegimeText
	State        domain.AgentState
	// CryptoState is the account's crypto agent (R96, D94; stopped on Trading 212, which has
	// none).
	CryptoState domain.AgentState
	// Reconciliation is the latest in this process; Killed the kill switch (stored or
	// latched in memory) with its reason; DayStopped the daily loss latch of today's risk day.
	Reconciliation Reconciliation
	Killed         bool
	KillReason     string
	DayStopped     bool
	Lease          LeaseStatus
	// ExchangesDay is the risk day whose entries Exchanges show (domain.InvestedDay: today's,
	// or the latest with an entry when today has none yet).
	ExchangesDay domain.RiskDate
	// Exchanges are the invested amounts per exchange (R88): today's filled entries (since
	// the start of the risk day) and the open positions (when a portfolio is known).
	Exchanges []domain.ExchangeInvested
	// ByAsset splits cactusTrade's own trading into shares and crypto (R98): the open positions
	// it opened, the entries of ExchangesDay and each agent's state; Trading 212 has no crypto
	// row; an "unknown" row only when an asset class could not be read.
	ByAsset []domain.AssetSplit
	// Currency of the money figures: USD on eToro, the Trading 212 account's own ("" = not
	// known yet).
	Currency string
}

// LiveSnapshot returns the live view of an account the caller can view (accountID "" = the
// current account): the limit distances, positions, orders, regimes, agent state,
// reconciliation, kill switch, latch, lease and how fresh the portfolio is. It uses only the
// view cache and stored data: it never calls eToro.
func (s *Service) LiveSnapshot(ctx context.Context, p Principal, accountID string) (LiveSnapshot, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return LiveSnapshot{}, err
	}
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return LiveSnapshot{}, err
	}
	now := s.d.Clock.Now()
	out := LiveSnapshot{
		Account: v, At: now.UTC(), State: s.agentState(ctx, v.ID), CryptoState: domain.AgentStopped,
		Reconciliation: s.Reconciled(v.ID), Currency: s.viewCurrency(v.Account),
	}
	if v.OnPlatform() != domain.PlatformTrading212 {
		out.CryptoState = s.agentStateOf(ctx, v.ID, domain.AgentCrypto)
	}
	rs, err := s.d.Store.RiskStates().Get(ctx, v.ID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		rs = domain.AccountRiskState{AccountID: v.ID}
	case err != nil:
		return LiveSnapshot{}, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	killed, err := s.isKilled(ctx, v.ID)
	if err != nil {
		return LiveSnapshot{}, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	out.Killed, out.KillReason = killed, rs.KillReason
	out.DayStopped = rs.State.DayStopped && rs.State.Day == domain.RiskDay(now)
	if l, err := s.d.Store.AgentLeases().Get(ctx, v.ID); err == nil && now.Before(l.ExpiresAt) {
		out.Lease = LeaseStatus{Mine: l.Holder == s.leaseHolder(), Other: l.Holder != s.leaseHolder(), ExpiresAt: l.ExpiresAt}
	}
	if err := s.liveOrders(ctx, v.ID, &out); err != nil {
		return LiveSnapshot{}, err
	}
	today, err := s.d.Store.Orders().ListSince(ctx, v.ID, domain.RiskDayStart(now).AddDate(0, 0, -domain.InvestedLookbackDays))
	if err != nil {
		return LiveSnapshot{}, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	day := domain.InvestedDay(today, now)
	out.ExchangesDay = domain.RiskDay(day)
	out.RegimeLegend = slices.Clone(domain.RegimeLegend)
	if out.Regimes, err = s.liveRegimes(ctx, v.Account); err != nil {
		return LiveSnapshot{}, err
	}
	pf, at, ok := s.rt.views.peek(v.ID)
	out.PortfolioKnown, out.PortfolioAt = ok, at.UTC()
	out.Stale = !ok || now.Sub(at) > liveStaleAfter
	split := domain.AssetSplitInput{
		Orders: today, Since: domain.InvestedDay(sharesOnly(today), now), Today: domain.RiskDayStart(now), Shares: out.State, Crypto: out.CryptoState,
		WithCrypto: v.OnPlatform() != domain.PlatformTrading212,
	}
	if !ok {
		out.Exchanges = domain.InvestedByExchange(today, day, nil, s.orderMarkets(ctx, today, nil))
		out.ByAsset = domain.InvestedByAsset(split)
		return out, nil
	}
	l := s.riskLimits(ctx, v.ID)
	res, err := s.reservations(ctx, v.ID, pf, now)
	if err != nil {
		return LiveSnapshot{}, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	sessions := s.marketSessions(ctx, now)
	out.Figures = domain.LimitDistances(pf, rs, l, res, now, sessions)
	if out.Positions, err = s.livePositions(ctx, v.ID, pf, s.withCryptoSessions(ctx, sessions, now), l, now); err != nil {
		return LiveSnapshot{}, err
	}
	out.Exchanges = domain.InvestedByExchange(today, day, pf.Positions, s.orderMarkets(ctx, today, out.Positions))
	split.Positions = make([]domain.Position, 0, len(out.Positions))
	for _, lp := range out.Positions {
		if lp.Ours { // cactusTrade's own trading only (D96): the holder's positions are left out
			split.Positions = append(split.Positions, lp.Position) // with the asset class livePositions gave it
		}
	}
	out.ByAsset = domain.InvestedByAsset(split)
	return out, nil
}

// sharesOnly is the orders that are not crypto: the shares column counts from the last day
// with a share fill, whatever crypto (which trades every day) did since.
func sharesOnly(orders []domain.Order) []domain.Order {
	out := make([]domain.Order, 0, len(orders))
	for _, o := range orders {
		if !o.Asset.Crypto() {
			out = append(out, o)
		}
	}
	return out
}

// orderMarkets gives the exchange of every instrument among the orders and positions.
func (s *Service) orderMarkets(ctx context.Context, orders []domain.Order, ps []LivePosition) map[domain.InstrumentID]domain.Market {
	out := make(map[domain.InstrumentID]domain.Market, len(orders)+len(ps))
	for _, p := range ps {
		out[p.Instrument] = p.Market
	}
	tags := s.instrumentTags(ctx)
	for _, o := range orders {
		if _, ok := out[o.Instrument]; !ok && o.Instrument > 0 {
			out[o.Instrument] = tags(o.Instrument).Market
		}
	}
	return out
}

// WarmLiveView makes sure the view cache holds a recent portfolio of the account (view
// access): at most one eToro read per account every viewCacheTTL, shared with every other
// view. The live stream calls it on connect, for accounts the supervisor does not read.
func (s *Service) WarmLiveView(ctx context.Context, p Principal, accountID string) error {
	if err := s.authorize(p, domain.PermView); err != nil {
		return err
	}
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return err
	}
	switch {
	case v.T212Trading() && s.d.T212 == nil:
		return fmt.Errorf("the Trading 212 client is not configured: %w", domain.ErrUnavailable)
	case v.T212Trading():
		if !s.hasKeys(ctx, v.Account) {
			return fmt.Errorf("the account's Trading 212 keys are not set: %w", domain.ErrUnavailable)
		}
	case s.d.Broker == nil:
		return fmt.Errorf("the eToro client is not configured: %w", domain.ErrUnavailable)
	case !s.hasKeys(ctx, v.Account):
		return fmt.Errorf("the account's eToro keys are not set: %w", domain.ErrUnavailable)
	}
	if _, _, err := s.viewPortfolio(ctx, v); err != nil {
		return fmt.Errorf("app.WarmLiveView: %w", err)
	}
	return nil
}

// LiveFilter returns the ids of the accounts the caller may view (viewer): a live stream
// passes on a bus event only when its account is one of them (system-wide events, account
// "", are passed by the caller's choice). An API key sees what its owner sees, within its
// role.
func (s *Service) LiveFilter(ctx context.Context, p Principal) (map[string]bool, error) {
	vs, err := s.Accounts(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(vs))
	for _, v := range vs {
		if v.Access.AtLeast(domain.AccessView) {
			out[v.ID] = true
		}
	}
	return out, nil
}

// SubscribeLive subscribes to the live bus (PLAN 6.9) with a buffer of the given size: the
// stream filters what it receives with LiveFilter and BusAccount. ok is false when no bus is
// configured (the stream then sends snapshots only). cancel ends the subscription and closes
// the channel. It is a view only: nothing is ever decided on what it carries.
func (s *Service) SubscribeLive(buffer int) (events <-chan ports.Event, cancel func(), ok bool) {
	if s.d.Bus == nil {
		return nil, func() {}, false
	}
	events, cancel = s.d.Bus.Subscribe(buffer)
	return events, cancel, true
}

func (s *Service) liveOrders(ctx context.Context, accountID string, out *LiveSnapshot) error {
	open, err := s.d.Store.Orders().ListOpen(ctx, accountID)
	if err != nil {
		return fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	recent, err := s.d.Store.Orders().List(ctx, accountID, liveRecentOrders)
	if err != nil {
		return fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	tags := s.instrumentTags(ctx)
	view := func(os []domain.Order) []OrderView {
		vs := make([]OrderView, 0, len(os))
		for _, o := range os {
			var in domain.Instrument
			if o.Instrument > 0 {
				in = tags(o.Instrument)
			}
			vs = append(vs, OrderView{Order: o, Symbol: in.Symbol, Market: in.Market})
		}
		return vs
	}
	out.OpenOrders, out.RecentOrders = view(open), view(recent)
	s.withInvested(ctx, accountID, out.OpenOrders)
	s.withInvested(ctx, accountID, out.RecentOrders)
	return nil
}

// liveRegimes gives the latest regime of every watchlist share, from its latest review, with
// what the agent may do in it at the account's current thresholds.
func (s *Service) liveRegimes(ctx context.Context, a domain.Account) ([]LiveRegime, error) {
	accountID := a.ID
	wl, err := s.d.Store.Watchlist().List(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	if len(wl) == 0 {
		return []LiveRegime{}, nil
	}
	rv, err := s.d.Store.Reviews().List(ctx, accountID, liveReviews)
	if err != nil {
		return nil, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	cfg := s.strategyConfig(ctx, a, s.riskLimits(ctx, accountID))
	out := make([]LiveRegime, 0, len(wl))
	for _, w := range wl {
		r := LiveRegime{Instrument: w.Instrument.ID, Symbol: w.Instrument.Symbol, Market: w.Instrument.Market}
		for _, x := range rv { // newest first
			if x.Instrument == w.Instrument.ID {
				r.Check, r.CheckAt = x.Summary, x.At
				break
			}
		}
		for _, x := range rv { // newest first: the first with probabilities is the latest
			if x.Instrument == w.Instrument.ID && len(x.Probs) > 0 {
				r.Known, r.Regime, r.Probs, r.At = true, mostLikely(x.Probs), x.Probs, x.At
				r.Mood, _ = domain.RegimeTextOf(r.Regime)
				break
			}
		}
		r.Stance, r.MayDo = strategy.MayDo(r.Probs, cfg)
		r.Plans = strategy.Plans(r.Probs, cfg)
		out = append(out, r)
	}
	return out, nil
}

// WatchlistStrategies is the trading strategy of every share on the caller's current
// account's watchlist (R108; owner, 2026-12-08: "show the trading strategy for each of the
// stock items in the watch list"): the regime model's latest probabilities and mood, what
// the agent may do, each playbook's rule with the account's numbers and whether it may act
// now, and the latest review. It reads only stored reviews and settings: no broker call.
type WatchlistStrategies struct {
	Account     domain.AccountView
	Shares      []LiveRegime
	Sizing      string
	EntryProb   float64
	HighVolStop float64
	Legend      []domain.RegimeText
}

// WatchlistStrategies reads them (viewer of the current account).
func (s *Service) WatchlistStrategies(ctx context.Context, p Principal) (WatchlistStrategies, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessView)
	if err != nil {
		return WatchlistStrategies{}, err
	}
	shares, err := s.liveRegimes(ctx, v.Account)
	if err != nil {
		return WatchlistStrategies{}, err
	}
	cfg := strategy.EffectiveConfig(s.strategyConfig(ctx, v.Account, s.riskLimits(ctx, v.ID)))
	return WatchlistStrategies{
		Account: v, Shares: shares, Sizing: strategy.SizingRule(cfg),
		EntryProb: cfg.EntryProb, HighVolStop: cfg.HighVolStop, Legend: slices.Clone(domain.RegimeLegend),
	}, nil
}

// mostLikely is the regime with the highest probability (ties: the first by name).
func mostLikely(probs map[domain.Regime]float64) domain.Regime {
	keys := make([]domain.Regime, 0, len(probs))
	for k := range probs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	best := keys[0]
	for _, k := range keys[1:] {
		if probs[k] > probs[best] {
			best = k
		}
	}
	return best
}

// marketSessions is today's session of every supported market at now (a market whose
// calendar answer fails, or without a calendar, is unknown).
func (s *Service) marketSessions(ctx context.Context, now time.Time) map[domain.Market]domain.MarketSession {
	out := make(map[domain.Market]domain.MarketSession, len(domain.Markets))
	for _, m := range domain.Markets {
		if s.d.Calendar == nil {
			out[m] = domain.MarketSession{}
			continue
		}
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		if err != nil {
			s.d.Log.WarnContext(ctx, "market calendar", "market", string(m), "err", err)
			out[m] = domain.MarketSession{}
			continue
		}
		out[m] = domain.MarketSession{Known: true, Trading: trading, Open: open, Close: closeAt}
	}
	return out
}

// withCryptoSessions is sessions with today's session of every crypto market added (for the
// positions' flatten times; the live figures' market clocks stay the share markets').
func (s *Service) withCryptoSessions(ctx context.Context, sessions map[domain.Market]domain.MarketSession, now time.Time) map[domain.Market]domain.MarketSession {
	out := maps.Clone(sessions)
	for _, m := range domain.CryptoMarkets {
		out[m] = domain.MarketSession{}
		if s.d.Calendar == nil {
			continue
		}
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		if err != nil {
			s.d.Log.WarnContext(ctx, "market calendar", "market", string(m), "err", err)
			continue
		}
		out[m] = domain.MarketSession{Known: true, Trading: trading, Open: open, Close: closeAt}
	}
	return out
}

// livePositions marks the portfolio's positions as ours or not, labels each a share or crypto
// and adds each of ours its flatten time today.
func (s *Service) livePositions(ctx context.Context, accountID string, pf domain.Portfolio, sessions map[domain.Market]domain.MarketSession, l domain.RiskLimits, now time.Time) ([]LivePosition, error) {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("app.LiveSnapshot: %w", err)
	}
	byID := make(map[int64]domain.AgentPosition, len(ours))
	for _, ap := range ours {
		byID[ap.PositionID] = ap
	}
	out := make([]LivePosition, 0, len(pf.Positions))
	for _, p := range pf.Positions {
		lp := LivePosition{Position: p}
		lp.Asset = lp.Asset.Norm()
		if in, _, err := s.d.Store.Instruments().Get(ctx, p.Instrument); err == nil {
			lp.Symbol, lp.Market, lp.Asset = in.Symbol, viewMarket(in), in.Asset()
		}
		if ap, ok := byID[p.ID]; ok {
			lp.Ours, lp.OpenRequestID = true, ap.OpenRequestID
			if ap.Asset.Crypto() {
				lp.Asset = domain.AssetCrypto // ours: the class stored before the open was sent
			}
			lp.Held = domain.HeldPastClose(p, sessions[lp.Market], now)
			if ses := sessions[lp.Market]; ses.Known && ses.Trading {
				lp.FlattenAt = domain.FlattenAt(ses.Close, l).UTC()
			}
		}
		out = append(out, lp)
	}
	slices.SortFunc(out, func(a, b LivePosition) int {
		return cmp.Or(a.OpenedAt.Compare(b.OpenedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}
