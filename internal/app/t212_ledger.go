package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The Trading 212 holder ledger at work (PLAN R97 97.8, owner's decision D96, R97-c, Q1).
// Trading 212 pools a ticker's shares, so cactusTrade tells its own from the account holder's
// by counting (domain.T212TickerLedger): every reading of the account (the supervisor's, the
// reconciliation's, and the one before every sale) is folded into the ticker's ledger; a hand
// buy is the holder's, a hand sale takes cactusTrade's shares first. Every sell of ours — a
// stop or a sale, on every path (session exits, the kill switch, a force close, a failed stop)
// — is capped at what is left of cactusTrade's shares (domain.T212SellCap); a resting stop
// above that is cancelled and placed again at the cap; positions whose shares the holder's
// hand sales took are released (recorded closed, nothing sent). A reading that stays
// undecidable for domain.T212UndecidedHoldAfter holds the ticker (an ownership hold: no buy
// in it) until a person resolves it. An undecidable reading short of what is explained bounds
// cactusTrade's shares at what it leaves room for (domain.T212Bound): sells and stops are
// capped by it, and the next decided reading counts anything above it as taken by the holder
// (so a later hand buy never masks a hand sale). "ours" applies the Q1 reading once and lets cactusTrade
// go on trading the ticker; "holder" makes the whole ticker the holder's (permanent):
// cactusTrade cancels its own stops there, releases its positions and never trades it again.

// t212LedgerKey keys the runtime's t212Undecided map.
func t212LedgerKey(accountID, ticker string) string { return "ledger|" + accountID + "|" + ticker }

// t212LedgerOf reads a ticker's ledger; none stored reads as zero.
func (s *Service) t212LedgerOf(ctx context.Context, accountID, ticker string) (domain.T212TickerLedger, error) {
	l, err := s.d.Store.T212Ledgers().Get(ctx, accountID, ticker)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.T212TickerLedger{AccountID: accountID, Ticker: ticker}, nil
	}
	if err != nil {
		return l, fmt.Errorf("reading the holder ledger of %s: %w", ticker, err)
	}
	return l, nil
}

// t212Recorded is what the open positions of ours in ticker bought and have not sold.
func t212Recorded(ours []domain.AgentPosition, ticker string) domain.Micros {
	var q domain.Micros
	for _, ap := range ours {
		if ap.Open() && ap.Ticker == ticker {
			q += ap.Unsold()
		}
	}
	return q
}

// t212TickerHold reads the ownership hold of a Trading 212 ticker (found false: none).
func (s *Service) t212TickerHold(ctx context.Context, accountID, ticker string) (domain.OwnershipHold, bool, error) {
	h, err := s.d.Store.OwnershipHolds().Get(ctx, accountID, 0, ticker)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.OwnershipHold{}, false, nil
	case err != nil:
		return domain.OwnershipHold{}, false, fmt.Errorf("reading the ownership hold of %s: %w", ticker, err)
	}
	return h, true, nil
}

// t212TickerBlocked says why no buy may be made in ticker ("" = may): an open hold, a hold
// resolved as the holder's (permanent), or an unreadable hold store (fail closed).
func (s *Service) t212TickerBlocked(ctx context.Context, accountID, ticker string) string {
	h, held, err := s.t212TickerHold(ctx, accountID, ticker)
	switch {
	case err != nil:
		return err.Error()
	case held && h.Open():
		return ticker + " is under an ownership hold: a person must say whose its shares are"
	case held && h.Resolution == domain.HoldHolder:
		return ticker + " is the account holder's (ownership hold resolved): cactusTrade never trades it"
	}
	return ""
}

// t212TickerOpenHold reports whether ticker's hold is open (its sells of ours keep working,
// capped; only buys wait).
func (s *Service) t212TickerOpenHold(ctx context.Context, accountID, ticker string) bool {
	h, held, err := s.t212TickerHold(ctx, accountID, ticker)
	return err == nil && held && h.Open()
}

// t212Reading is one reading of a Trading 212 account for the ledger: the account (positions)
// read first, the open orders after it, and our records.
type t212Reading struct {
	acct domain.T212Account
	open []domain.BrokerOrder
	ours []domain.AgentPosition // the open agent positions
	mine []domain.Order         // our orders that are not final and the newest recentOrders
}

// t212Read completes a reading from acct (already read): Trading 212's open orders (read now,
// after the positions) and our records.
func (s *Service) t212Read(ctx context.Context, a domain.Account, acct domain.T212Account) (t212Reading, error) {
	open, err := s.d.T212.OpenOrders(ports.WithAccount(ctx, a))
	if err != nil {
		return t212Reading{}, fmt.Errorf("reading the open orders: %w", err)
	}
	r := t212Reading{acct: acct, open: open}
	return r, s.t212Records(ctx, a.ID, &r)
}

// t212Records (re)reads our side of a reading from the store.
func (s *Service) t212Records(ctx context.Context, accountID string, r *t212Reading) error {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, accountID)
	if err != nil {
		return fmt.Errorf("reading our positions: %w", err)
	}
	pending, err := s.d.Store.Orders().ListOpen(ctx, accountID)
	if err != nil {
		return fmt.Errorf("reading our orders: %w", err)
	}
	recent, err := s.d.Store.Orders().List(ctx, accountID, recentOrders)
	if err != nil {
		return fmt.Errorf("reading our orders: %w", err)
	}
	mine := pending
	for _, o := range recent {
		if !slices.ContainsFunc(mine, func(m domain.Order) bool { return m.RequestID == o.RequestID }) {
			mine = append(mine, o)
		}
	}
	r.ours, r.mine = ours, mine
	return nil
}

// tickerOrders are our Trading 212 orders in ticker.
func (r t212Reading) tickerOrders(ticker string) []domain.Order {
	var out []domain.Order
	for _, o := range r.mine {
		if o.Ticker == ticker && o.OnPlatform() == domain.PlatformTrading212 {
			out = append(out, o)
		}
	}
	return out
}

// resting is what the sells of ours that are not final may still sell in ticker.
func (r t212Reading) resting(ticker string) domain.Micros {
	var q domain.Micros
	for _, o := range r.tickerOrders(ticker) {
		if !o.State.Final() && (o.Kind == domain.OrderStop || o.Kind == domain.OrderClose) {
			q += max(o.Quantity-o.Filled, 0)
		}
	}
	return q
}

// t212ObserveTicker folds the reading into the ticker's ledger and stores it when it changed
// (compare-and-set: a save that loses to another observer leaves the stored ledger, and the
// reading counts as undecided this time). A hold resolved "ours" after the ledger's last
// change decides the reading once (the person's Q1 reading). An undecidable reading that does
// not match holds the ticker after domain.T212UndecidedHoldAfter.
func (s *Service) t212ObserveTicker(ctx context.Context, a domain.Account, r t212Reading, ticker string) (domain.T212TickerLedger, domain.T212Observed, error) {
	l, err := s.t212LedgerOf(ctx, a.ID, ticker)
	if err != nil {
		return l, domain.T212Observed{}, err
	}
	h, held, err := s.t212TickerHold(ctx, a.ID, ticker)
	if err != nil {
		return l, domain.T212Observed{}, err
	}
	settled := domain.T212ObservationSettled(r.tickerOrders(ticker), r.open, r.acct.AsOf)
	// A person resolved the ticker's hold "ours" after the ledger last changed: this reading
	// is decided by Q1, once (97.8).
	forced := held && h.Resolution == domain.HoldOurs && h.ResolvedAt.After(l.UpdatedAt)
	pos, _ := r.acct.Position(ticker)
	recorded := t212Recorded(r.ours, ticker)
	key := t212LedgerKey(a.ID, ticker)
	bound, hasBound := s.t212BoundOf(key, recorded)
	obs := domain.T212Observation{
		Quantity: pos.Quantity, Recorded: recorded, Settled: settled, SurplusSettled: domain.T212SurplusSettled(r.tickerOrders(ticker)),
		Forced: forced, Bound: bound, HasBound: hasBound, At: r.acct.AsOf,
	}
	if held && h.Open() {
		obs.Settled, obs.SurplusSettled = false, false // frozen while a person decides (bounds still tighten)
	}
	res := l.Observe(obs)
	if res.Change == domain.T212LedgerUndecidable {
		fresh := domain.T212FreshBuy(r.tickerOrders(ticker), r.acct.AsOf)
		if res.Deficit && !fresh {
			// Short of what is explained, and not by a fill of ours Trading 212 may not list
			// yet: cactusTrade has at most what this reading leaves room for, whatever comes
			// next (a later hand buy never masks it; Q1).
			s.t212SetBound(key, domain.T212Bound(l, pos.Quantity, bound, hasBound), recorded)
		}
		since := s.t212UndecidedSince(key)
		if pos.Quantity == 0 && recorded > 0 && settled && !fresh {
			// Nothing listed although cactusTrade records shares and no order of ours explains
			// it: a fill listed late and a hand sale of everything read the same — a person
			// decides (D96); the ledger waits frozen meanwhile.
			s.t212HoldTicker(ctx, a, ticker, fmt.Sprintf("Trading 212 lists no %s although cactusTrade records %s of its own there: "+
				"the holder may have sold them by hand, or Trading 212 lists a fill late", ticker, recorded))
		} else if s.d.Clock.Now().Sub(since) >= domain.T212UndecidedHoldAfter {
			s.t212HoldTicker(ctx, a, ticker, fmt.Sprintf("Trading 212 holds %s of %s; cactusTrade counts %s of the holder's and %s of its own: "+
				"the difference cannot be put on hand trades or on cactusTrade's orders (an order of ours in the ticker was working or not listed for %s)",
				pos.Quantity, ticker, l.Holder, l.Ours(recorded), domain.T212UndecidedHoldAfter))
		}
		return l, res, nil
	}
	s.t212Decided(key)
	if forced && res.Ledger == l {
		res.Ledger.UpdatedAt = r.acct.AsOf // the person's decision is used once
	}
	if res.Ledger != l {
		saved, err := s.d.Store.T212Ledgers().Save(ctx, res.Ledger)
		if errors.Is(err, domain.ErrConflict) {
			cur, gerr := s.t212LedgerOf(ctx, a.ID, ticker)
			if gerr != nil {
				return l, domain.T212Observed{}, gerr
			}
			return cur, domain.T212Observed{Ledger: cur, Change: domain.T212LedgerUndecidable}, nil
		}
		if err != nil {
			return l, domain.T212Observed{}, fmt.Errorf("storing the holder ledger of %s: %w", ticker, err)
		}
		res.Ledger = saved
	}
	if recorded > 0 && (res.Change == domain.T212LedgerHandBuy || res.Change == domain.T212LedgerHandSale) {
		n := res.Ledger
		what := fmt.Sprintf("the account holder bought %s by hand", res.Bought)
		if res.Change == domain.T212LedgerHandSale {
			what = fmt.Sprintf("%s were sold by hand, %s of them counted as cactusTrade's (a hand sale takes cactusTrade's shares first)", res.Sold, res.FromOurs)
		}
		s.orderEvent(ctx, a, domain.Long, domain.AssetShare, "position.hand_trade", domain.SeverityWarning, "Hand trade in "+ticker,
			fmt.Sprintf("%s. Trading 212 holds %s: the holder keeps %s (cactusTrade never sells them), cactusTrade has %s left and sells or stops only those.",
				what, pos.Quantity, n.Holder, n.Ours(recorded)))
	}
	return res.Ledger, res, nil
}

// t212UndecidedSince records that key's reading is undecided now and returns since when.
func (s *Service) t212UndecidedSince(key string) time.Time {
	now := s.d.Clock.Now()
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	if s.rt.t212Undecided == nil {
		s.rt.t212Undecided = map[string]time.Time{}
	}
	since, ok := s.rt.t212Undecided[key]
	if !ok {
		s.rt.t212Undecided[key] = now
		return now
	}
	return since
}

// t212Decided forgets that key's reading was undecided, and its bound.
func (s *Service) t212Decided(key string) {
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	delete(s.rt.t212Undecided, key)
	delete(s.rt.t212Bounds, key)
}

// t212BoundAt is a bound on cactusTrade's shares in a ticker and what cactusTrade recorded
// there when it was set.
type t212BoundAt struct {
	bound, recorded domain.Micros
}

// t212BoundOf returns key's bound on cactusTrade's shares as it stands while cactusTrade
// records recorded (domain.T212BoundNow), if one is set and not stale.
func (s *Service) t212BoundOf(key string, recorded domain.Micros) (domain.Micros, bool) {
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	b, ok := s.rt.t212Bounds[key]
	if !ok {
		return 0, false
	}
	now, ok := domain.T212BoundNow(b.bound, b.recorded, recorded)
	if !ok {
		delete(s.rt.t212Bounds, key) // a new position of ours: the bound was about another
	}
	return now, ok
}

// t212SetBound sets key's bound on cactusTrade's shares, set while it records recorded.
func (s *Service) t212SetBound(key string, b, recorded domain.Micros) {
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	if s.rt.t212Bounds == nil {
		s.rt.t212Bounds = map[string]t212BoundAt{}
	}
	s.rt.t212Bounds[key] = t212BoundAt{bound: b, recorded: recorded}
}

// t212HoldTicker puts ticker under an open ownership hold (no buy in it until a person
// resolves it), or opens one resolved "ours" again; a hold already open or the holder's stays.
func (s *Service) t212HoldTicker(ctx context.Context, a domain.Account, ticker, why string) {
	h := domain.OwnershipHold{AccountID: a.ID, Platform: domain.PlatformTrading212, Ticker: ticker, Reason: truncate(why, domain.MaxHoldReason), CreatedAt: s.d.Clock.Now().UTC()}
	hr := s.d.Store.OwnershipHolds()
	err := hr.Add(ctx, h)
	if errors.Is(err, domain.ErrConflict) {
		err = hr.Reopen(ctx, h)
	}
	switch {
	case errors.Is(err, domain.ErrConflict):
		return // open already, or the holder's
	case err != nil:
		s.d.Log.ErrorContext(ctx, "holding a Trading 212 ticker failed", "account", a.ID, "ticker", ticker, "err", err)
		return
	}
	s.d.Log.WarnContext(ctx, "Trading 212 ticker held: its shares cannot be told apart", "account", a.ID, "ticker", ticker)
	s.orderEvent(ctx, a, domain.Long, domain.AssetShare, "position.unproven", domain.SeverityWarning, "Ticker "+ticker+" held: cactusTrade cannot tell its shares from yours",
		why+". cactusTrade buys nothing in it until a person says whose the shares are (Ownership holds); its sells there stay capped at what is surely its own.")
}

// t212LedgerUpkeep folds a fresh reading of the account (acct, read just before; the open
// orders are read now) into the ledger of every ticker of ours and every ticker with a
// ledger, records a stop of ours Trading 212 lists with more filled than recorded, releases
// the tickers resolved as the holder's, and fits our resting stops to what is left of
// cactusTrade's shares. It returns problems (a failed read: decided on the next pass).
func (s *Service) t212LedgerUpkeep(ctx context.Context, a domain.Account, acct domain.T212Account) []string {
	r, err := s.t212Read(ctx, a, acct)
	if err != nil {
		return []string{"holder ledger: " + err.Error()}
	}
	return s.t212LedgerUpkeepWith(ctx, a, r)
}

// t212LedgerUpkeepWith is t212LedgerUpkeep on a reading.
func (s *Service) t212LedgerUpkeepWith(ctx context.Context, a domain.Account, r t212Reading) []string {
	// A stop Trading 212 lists with more filled than we recorded: recorded first, so the
	// reading is decided on what is known.
	applied := false
	for _, o := range r.mine {
		if o.Kind != domain.OrderStop || o.State.Final() || o.EtoroOrderID <= 0 || o.OnPlatform() != domain.PlatformTrading212 {
			continue
		}
		if i := slices.IndexFunc(r.open, func(b domain.BrokerOrder) bool { return b.ID == o.EtoroOrderID }); i >= 0 && r.open[i].FilledQuantity > o.Filled {
			if _, err := s.applyT212Stop(ctx, a, o, r.open[i]); err != nil {
				return []string{fmt.Sprintf("holder ledger: recording stop %s: %v", o.RequestID, err)}
			}
			applied = true
		}
	}
	if applied {
		if err := s.t212Records(ctx, a.ID, &r); err != nil {
			return []string{"holder ledger: " + err.Error()}
		}
	}
	ledgers, err := s.d.Store.T212Ledgers().List(ctx, a.ID)
	if err != nil {
		return []string{"holder ledger: reading the ledgers: " + err.Error()}
	}
	var tickers []string
	for _, ap := range r.ours {
		if ap.Ticker != "" && !slices.Contains(tickers, ap.Ticker) {
			tickers = append(tickers, ap.Ticker)
		}
	}
	for _, l := range ledgers {
		if !slices.Contains(tickers, l.Ticker) {
			tickers = append(tickers, l.Ticker)
		}
	}
	slices.Sort(tickers)
	var problems []string
	for _, ticker := range tickers {
		h, held, err := s.t212TickerHold(ctx, a.ID, ticker)
		if err != nil {
			problems = append(problems, "holder ledger: "+err.Error())
			continue
		}
		if held && h.Resolution == domain.HoldHolder {
			if p := s.t212ReleaseTicker(ctx, a, ticker); p != "" {
				problems = append(problems, p)
			}
			continue
		}
		l, _, err := s.t212ObserveTicker(ctx, a, r, ticker)
		if err != nil {
			problems = append(problems, "holder ledger: "+err.Error())
			continue
		}
		// Also on an undecided reading (97.10): the stored ledger and the quantity seen bound
		// the stop by both readings, so it only ever shrinks there (nothing is released).
		if p := s.t212FitStops(ctx, a, r, l, ticker); p != "" {
			problems = append(problems, p)
		}
	}
	return problems
}

// t212FitStops fits our resting stops in ticker to the ledger and the quantity Trading 212
// shows: a stop that rests on more than is surely cactusTrade's (after a hand sale; also while
// the reading is undecided: the lesser of both readings) could sell the holder's, so it is
// cancelled (ours) and placed again at the cap; with nothing of cactusTrade's left by the
// ledger, its positions there are released. It takes the account's exit lock. It returns a
// problem.
func (s *Service) t212FitStops(ctx context.Context, a domain.Account, r t212Reading, l domain.T212TickerLedger, ticker string) string {
	recorded := t212Recorded(r.ours, ticker)
	if recorded == 0 {
		return ""
	}
	pos, _ := r.acct.Position(ticker)
	resting := r.resting(ticker)
	fits := domain.T212StopsFit(l, recorded, pos.Quantity, resting)
	if b, ok := s.t212BoundOf(t212LedgerKey(a.ID, ticker), recorded); ok && resting > b {
		fits = false // an undecided reading left room for less: the stop shrinks to it
	}
	// A stop smaller than what is cactusTrade's is never protection enough (second review,
	// BLOCKER 2): it is placed again in full, or the position is sold.
	step := domain.T212QuantityStep(s.t212Fractional(ctx, a))
	var short []domain.AgentPosition
	if fits && !slices.ContainsFunc(r.tickerOrders(ticker), func(o domain.Order) bool { return o.Kind == domain.OrderClose && !o.State.Final() }) {
		for _, ap := range r.ours {
			// Only a listed stop that is short: a stop listed nowhere is t212CheckStops' (sold).
			if c := t212Covered(r, ap); ap.Ticker == ticker && s.d.Clock.Now().Sub(ap.OpenedAt) >= t212StopConfirm && c > 0 && c < s.t212Need(a, r, l, ap, step) {
				short = append(short, ap)
			}
		}
	}
	if fits && len(short) == 0 && (l.Ours(recorded) > 0 || resting > 0) {
		return ""
	}
	ctx, unlock, err := s.t212ExitLock(ctx, a.ID)
	if err != nil {
		return "holder ledger: " + err.Error()
	}
	defer unlock()
	if !fits {
		for _, o := range r.tickerOrders(ticker) {
			if o.Kind == domain.OrderClose && !o.State.Final() {
				return "" // a sale of ours works in the ticker: it is followed first
			}
		}
		for _, st := range r.tickerOrders(ticker) {
			if st.Kind != domain.OrderStop || st.State.Final() || st.EtoroOrderID <= 0 {
				continue
			}
			gone, fired, err := s.cancelT212Stop(ctx, a, st, "a hand sale took cactusTrade's shares: the stop is placed again at what is left")
			switch {
			case err != nil:
				return fmt.Sprintf("holder ledger: cancelling the stop %s: %v", st.RequestID, err)
			case !gone && !fired:
				return fmt.Sprintf("holder ledger: the stop %s is not confirmed gone yet", st.RequestID)
			}
		}
		s.orderEvent(ctx, a, domain.Long, domain.AssetShare, "order.stop_resized", domain.SeverityWarning, "Stop in "+ticker+" placed again at cactusTrade's shares",
			fmt.Sprintf("a hand sale left cactusTrade %s of %s (the holder keeps %s): its stop of %s could have sold the holder's shares", l.Ours(recorded), ticker, l.Holder, resting))
	}
	if fits && len(short) > 0 {
		var problems []string
		for _, ap := range short {
			if p := s.t212FixShortStop(ctx, a, r, l, ap, t212Covered(r, ap), s.t212Need(a, r, l, ap, step)); p != "" {
				problems = append(problems, p)
			}
		}
		return strings.Join(problems, "; ")
	}
	if s.t212ReleaseIfTaken(ctx, a, ticker) {
		return ""
	}
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return "holder ledger: reading our positions: " + err.Error()
	}
	for _, ap := range ours {
		if ap.Ticker != ticker || ap.Unsold() <= 0 {
			continue
		}
		if _, err := s.placeT212Stop(ctx, a, ap, s.t212StopOf(ctx, ap)); err != nil {
			return fmt.Sprintf("holder ledger: placing the stop of position %d again: %v", ap.PositionID, err)
		}
	}
	return ""
}

// t212ReleaseIfTaken records closed, in cactusTrade's records only, its open positions in
// ticker when nothing of cactusTrade's is left there (the holder's hand sales took it: Q1)
// and no sell of ours rests on it. Nothing is sent. It reports whether it released any.
func (s *Service) t212ReleaseIfTaken(ctx context.Context, a domain.Account, ticker string) bool {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return false
	}
	recorded := t212Recorded(ours, ticker)
	if recorded == 0 {
		return false
	}
	l, err := s.t212LedgerOf(ctx, a.ID, ticker)
	if err != nil || l.Ours(recorded) > 0 {
		return false
	}
	resting, err := s.t212RestingSells(ctx, a.ID, ticker, "")
	if err != nil || resting > 0 {
		return false
	}
	for _, ap := range ours {
		if ap.Ticker == ticker {
			s.markClosed(ctx, a, ap, fmt.Sprintf("released: the account holder's hand sales took cactusTrade's %s of %s (a hand sale counts against cactusTrade's shares first); nothing was sent",
				ap.Unsold(), ticker))
		}
	}
	return true
}

// t212ReleaseTicker hands a ticker resolved as the holder's over (97.8): every stop of ours in
// it is cancelled and confirmed gone, then its open positions of ours are recorded closed
// (nothing is sold). A sale of ours still working there is followed first. It takes the
// account's exit lock. It returns a problem ("" = released, or nothing to release).
func (s *Service) t212ReleaseTicker(ctx context.Context, a domain.Account, ticker string) string {
	ctx, unlock, err := s.t212ExitLock(ctx, a.ID)
	if err != nil {
		return "holder ledger: " + err.Error()
	}
	defer unlock()
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return "holder ledger: reading our positions: " + err.Error()
	}
	if !slices.ContainsFunc(ours, func(ap domain.AgentPosition) bool { return ap.Ticker == ticker }) {
		return ""
	}
	open, err := s.d.Store.Orders().ListOpen(ctx, a.ID)
	if err != nil {
		return "holder ledger: reading our orders: " + err.Error()
	}
	for _, o := range open {
		if o.Ticker != ticker || o.OnPlatform() != domain.PlatformTrading212 {
			continue
		}
		switch {
		case o.Kind == domain.OrderClose, o.Kind == domain.OrderOpen:
			return fmt.Sprintf("%s is the holder's: an order of ours (%s) still works there", ticker, o.RequestID)
		case o.Kind == domain.OrderStop && o.EtoroOrderID <= 0:
			return fmt.Sprintf("%s is the holder's: our stop %s is being matched first", ticker, o.RequestID)
		case o.Kind == domain.OrderStop:
			gone, fired, err := s.cancelT212Stop(ctx, a, o, "the ticker is the account holder's (ownership hold resolved)")
			if err != nil || (!gone && !fired) {
				return fmt.Sprintf("%s is the holder's: our stop %s is not confirmed gone yet", ticker, o.RequestID)
			}
		}
	}
	for _, ap := range ours {
		if ap.Ticker != ticker {
			continue
		}
		if cur, err := s.d.Store.AgentPositions().Get(ctx, a.ID, ap.PositionID); err != nil || !cur.Open() {
			continue
		}
		s.markClosed(ctx, a, ap, "released: a person said the shares in "+ticker+" are the account holder's; cactusTrade sold nothing and never trades it again")
	}
	return ""
}

// t212Need is what of position ap a stop of ours must cover on reading rd: its unsold shares,
// at most what is left of cactusTrade's in the ticker (the ledger, and an undecided reading's
// bound: beyond them the shares may be the holder's), in whole steps.
func (s *Service) t212Need(a domain.Account, rd t212Reading, l domain.T212TickerLedger, ap domain.AgentPosition, step domain.Micros) domain.Micros {
	rec := t212Recorded(rd.ours, ap.Ticker)
	need := min(ap.Unsold(), l.Ours(rec))
	if b, ok := s.t212BoundOf(t212LedgerKey(a.ID, ap.Ticker), rec); ok {
		need = min(need, b)
	}
	if step > 0 {
		need -= need % step
	}
	return max(need, 0)
}

// t212Covered is what the stops of ours on position ap that Trading 212 lists as active still
// cover on reading rd.
func t212Covered(rd t212Reading, ap domain.AgentPosition) domain.Micros {
	var q domain.Micros
	for _, o := range rd.mine {
		if o.Kind != domain.OrderStop || o.PositionID != ap.PositionID || o.State.Final() || o.EtoroOrderID <= 0 {
			continue
		}
		if i := slices.IndexFunc(rd.open, func(b domain.BrokerOrder) bool { return b.ID == o.EtoroOrderID }); i >= 0 {
			q += max(rd.open[i].Quantity-rd.open[i].FilledQuantity, 0)
		}
	}
	return q
}

// t212FixShortStop deals with a position of ours whose listed stops cover less than is
// cactusTrade's (t212Need): when a stop of the whole need can be placed now, the short stop is
// cancelled (ours) and that one placed; otherwise, in session, it is a stop failure (sold as
// far as it can be, the instrument blocked); out of session the short stop is kept (better
// than none) and an alert says so until it can be fixed. The caller holds the exit lock.
func (s *Service) t212FixShortStop(ctx context.Context, a domain.Account, rd t212Reading, l domain.T212TickerLedger, ap domain.AgentPosition, covered, need domain.Micros) string {
	step := domain.T212QuantityStep(s.t212Fractional(ctx, a))
	pos, _ := rd.acct.Position(ap.Ticker)
	limit, _, err := s.t212CapFor(ctx, a, rd, ap, 0, step)
	if err != nil {
		return "holder ledger: " + err.Error()
	}
	// Our own short stop locks some of what Trading 212 calls available: it is freed on cancel.
	// Only in session (third review): out of session the partial stop is never cancelled before
	// a full one is certain, and nothing could be sold if the new one failed.
	inSession, _ := s.t212InSession(ctx, ap.Instrument, s.d.Clock.Now())
	if inSession && limit+covered >= need && min(ap.Unsold(), pos.Quantity-max(l.Holder, 0)) >= need {
		for _, st := range rd.mine {
			if st.Kind != domain.OrderStop || st.PositionID != ap.PositionID || st.State.Final() || st.EtoroOrderID <= 0 {
				continue
			}
			gone, fired, err := s.cancelT212Stop(ctx, a, st, fmt.Sprintf("the stop covers %s of the %s of cactusTrade's: placed again in full", covered, need))
			switch {
			case err != nil:
				return fmt.Sprintf("cancelling the short stop %s: %v", st.RequestID, err)
			case fired:
				return ""
			case !gone:
				return fmt.Sprintf("the short stop %s is not confirmed gone yet", st.RequestID)
			}
		}
		if _, err := s.placeT212Stop(ctx, a, ap, s.t212StopOf(ctx, ap)); err != nil {
			return fmt.Sprintf("placing the stop of position %d in full: %v", ap.PositionID, err)
		}
		return ""
	}
	why := fmt.Sprintf("its stop covers %s of the %s of cactusTrade's and Trading 212 makes %s available", covered, need, pos.QuantityAvailable)
	if inSession {
		s.t212StopFailed(ctx, a, ap, why)
		return ""
	}
	s.warnOnce(ctx, a, domain.Order{RequestID: "short-stop-" + strconv.FormatInt(ap.PositionID, 10)}, "order.stop_short",
		"Stop of "+s.t212Label(ctx, ap.Instrument, ap.Ticker)+" does not cover all of cactusTrade's shares", why+": the stop is kept; it is placed again in full or sold at the next open")
	return fmt.Sprintf("the stop of position %d covers only %s of %s", ap.PositionID, covered, need)
}

// t212CapFor is the most a new sell of ours of position ap may sell on a reading: ap's
// unsold quantity, what is left of cactusTrade's shares in its ticker, Trading 212's quantity
// less the holder's shares, what is available, less our resting sells, cut to step. The
// ticker's ledger is observed on the reading first.
func (s *Service) t212CapFor(ctx context.Context, a domain.Account, r t212Reading, ap domain.AgentPosition, resting, step domain.Micros) (domain.Micros, domain.T212TickerLedger, error) {
	l, _, err := s.t212ObserveTicker(ctx, a, r, ap.Ticker)
	if err != nil {
		return 0, l, err
	}
	pos, _ := r.acct.Position(ap.Ticker)
	in := domain.T212SellInput{
		Unsold: ap.Unsold(), Recorded: t212Recorded(r.ours, ap.Ticker), Quantity: pos.Quantity, Available: pos.QuantityAvailable,
		Resting: resting, Step: step,
	}
	if b, ok := s.t212BoundOf(t212LedgerKey(a.ID, ap.Ticker), in.Recorded); ok {
		in.Unsold = min(in.Unsold, b) // an undecided reading left room for no more
	}
	return domain.T212SellCap(l, in), l, nil
}
