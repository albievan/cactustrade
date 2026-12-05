package app

import (
	"cmp"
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

// Learning after the close (PLAN R85, D76–D83). After every market an account trades has
// closed for the day, with nothing of ours open, cactusTrade syncs the account's closed trades,
// joins each new closed trade of ours with the decision that opened it (a domain.TradeOutcome),
// folds the outcomes into the previous version's track records and stores the result as a new
// knowledge version. On eToro the closed trades come from eToro's trade history; on a Trading
// 212 practice account from cactusTrade's own closed positions and their fills in Trading
// 212's order history (85.15, learning_t212.go). It only reads from the broker; it never
// sends, closes or cancels an order. A failure stores nothing new and keeps the previous version. A track
// record describes past trades only; it says nothing about future results.
//
// At decision time (learnTick) the agent reads the account's mode and latest records once per
// tick: in observe mode it only writes what learning would have done into the trace and the
// decision; in apply mode it ranks the watchlist, may skip a candidate and scales its size
// by 50–150 % — before the cost gate, the reviewer and domain.AssessEntry, which are unchanged
// (D77), so learning can never pass a §2 limit.

// Learning timing.
const (
	// LearnAfterClose is how long after a market's close it counts as closed for learning
	// (late fills, eToro's trade history catching up).
	LearnAfterClose = 30 * time.Minute
	// learnLookback is how far before the previous version the closed trades are read again:
	// a trade eToro reports late (or a run that failed after storing its outcomes) is still
	// learnt from once.
	learnLookback = 7 * 24 * time.Hour
	// learnCloseSteps × learnCloseStep is how far back a market's last close is searched
	// (10 days in half-day steps, so no local day is skipped across a DST change).
	learnCloseSteps = 20
	learnCloseStep  = 12 * time.Hour
	// learnPage is the page size reading trades and outcomes.
	learnPage = 1_000
	// learnTimeout bounds one account's learning in LearnAll (its trade sync included).
	learnTimeout = 3 * time.Minute
	// learnNoteMax bounds the position list in a version's note (domain.MaxKnowledgeNote).
	learnNoteMax = domain.MaxKnowledgeNote
	// learnAuditMax bounds the audit row's details.
	learnAuditMax = 2_000
)

// LearnRun is what one account's learning did.
type LearnRun struct {
	AccountID string
	Mode      domain.LearnMode
	// Why says why it did not learn ("" = it learnt and stored Version).
	Why string
	// Sync is the trade sync that ran first.
	Sync    TradeSync
	Version domain.KnowledgeVersion
	// Positions are the closed positions whose outcomes were folded into Version, in close
	// order; Skipped counts the trades of ours that gave no outcome, by reason.
	Positions []int64
	Skipped   map[domain.OutcomeSkip]int
	Err       error // set by LearnAll when the run failed
}

// Learned reports whether the run stored a new version.
func (r LearnRun) Learned() bool { return r.Why == "" && r.Err == nil && r.Version.ID != "" }

// LearnAll learns for every eToro account and Trading 212 practice account with keys that is
// due (system; the learn loop), one after the other, each bounded by learnTimeout. A real
// Trading 212 account never learns (it is never traded, D41 g). A failing account is logged
// and reported in its run; the error is only for a store failure listing the accounts or a
// cancelled ctx.
func (s *Service) LearnAll(ctx context.Context) ([]LearnRun, error) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.LearnAll: %w", err)
	}
	var out []LearnRun
	for _, a := range as {
		if err := ctx.Err(); err != nil {
			return out, fmt.Errorf("app.LearnAll: %w", err)
		}
		if !a.Agentable() || !s.hasKeys(ctx, a) {
			continue
		}
		actx, cancel := context.WithTimeout(ports.WithAccount(ctx, a), learnTimeout)
		r, err := s.Learn(actx, a.ID)
		cancel()
		r.AccountID, r.Err = a.ID, err
		switch {
		case err != nil:
			s.d.Log.WarnContext(ctx, "learning after the close failed: the previous knowledge version stays", "account", a.ID, "err", err)
		case r.Learned():
			s.d.Log.InfoContext(ctx, "learnt after the close", "account", a.ID, "version", r.Version.Seq, "outcomes", len(r.Positions))
		}
		out = append(out, r)
	}
	return out, nil
}

// Learn learns from an eToro account's or a Trading 212 practice account's closed trades when
// it is due (system): its mode learns
// (observe or apply), every market it trades has closed for the day (LearnAfterClose after
// the close; a market that does not trade today counts as closed), it has not learnt since
// the latest of those closes, and no position or order of ours is open. Then it syncs an eToro
// account's trades (read-only), turns each new closed trade of ours into an outcome, stores
// them, folds them onto the previous version's records and stores the new version with an
// audit row and an event. Not due = Why set and no error. A failure returns the error and
// keeps the previous version (outcomes stored before it are folded by the next run).
func (s *Service) Learn(ctx context.Context, accountID string) (LearnRun, error) {
	a, err := s.d.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return LearnRun{AccountID: accountID}, fmt.Errorf("app.Learn: %w", err)
	}
	run := LearnRun{AccountID: a.ID}
	if why := s.learnPlatform(a); why != "" {
		run.Why = why
		return run, nil
	}
	set, err := s.d.Store.Knowledge().Settings(ctx, a.ID)
	if err != nil {
		return run, fmt.Errorf("app.Learn: reading the learning setting: %w", err)
	}
	run.Mode = set.Mode
	if !set.Mode.Learns() {
		run.Why = "learning is off"
		return run, nil
	}
	// The claim refuses while a data reset runs, and a reset refuses while a claim is held
	// (both under rt.mu): a reset can never wipe the records under a run that then writes.
	if why := s.rt.claimLearn(a.ID); why != "" {
		run.Why = why
		return run, nil
	}
	defer s.rt.releaseLearn(a.ID)
	latest, has, err := s.latestKnowledge(ctx, a.ID)
	if err != nil {
		return run, fmt.Errorf("app.Learn: %w", err)
	}
	now := s.d.Clock.Now().UTC().Truncate(time.Microsecond)
	why, err := s.learnDue(ctx, a, now, latest, has)
	if err != nil {
		return run, fmt.Errorf("app.Learn: %w", err)
	}
	if why != "" {
		run.Why = why
		return run, nil
	}
	if a.Tradable() {
		if run.Sync, err = s.SyncTrades(ctx, a.ID); err != nil {
			return run, fmt.Errorf("app.Learn: syncing the closed trades first: %w", err)
		}
	}
	return s.learnFrom(ctx, a, now, latest, has, run, Principal{})
}

// learnPlatform says why account a cannot learn on its platform ("" = it can): only eToro
// accounts and Trading 212 practice accounts learn (a real Trading 212 account is never
// traded, D41 g), and a Trading 212 account needs the Trading 212 client.
func (s *Service) learnPlatform(a domain.Account) string {
	switch {
	case !a.Agentable():
		return "only eToro accounts and Trading 212 practice accounts learn after the close"
	case a.T212Trading() && s.d.T212 == nil:
		return "the Trading 212 client is not configured"
	}
	return ""
}

// learnTrades reads the account's closed trades of ours closed at or after from (zero = all),
// oldest first: eToro's synced trade history, or a Trading 212 practice account's own closed
// positions with their fills (t212LearnTrades, with the positions it cannot learn from).
func (s *Service) learnTrades(ctx context.Context, a domain.Account, from time.Time) ([]domain.Trade, map[domain.OutcomeSkip]int, error) {
	if a.T212Trading() {
		return s.t212LearnTrades(ctx, a, from)
	}
	ts, err := s.ourTradesSince(ctx, a.ID, from)
	return ts, nil, err
}

// learnFrom builds the new outcomes, folds them and stores the version (Learn's second half).
// by is who started it: the zero Principal for the scheduled learning, the user for "learn
// now" (LearnNow); it is the version's By, the audit row's actor and the event's actor.
func (s *Service) learnFrom(ctx context.Context, a domain.Account, now time.Time, latest domain.KnowledgeVersion, has bool, run LearnRun, by Principal) (LearnRun, error) {
	var prev []domain.TrackRecord
	from := time.Time{}
	if has {
		var err error
		if prev, err = s.d.Store.Knowledge().Records(ctx, a.ID, latest.ID); err != nil {
			return run, fmt.Errorf("app.Learn: reading the previous records: %w", err)
		}
		from = latest.CreatedAt.Add(-learnLookback)
	}
	trades, skipped, err := s.learnTrades(ctx, a, from)
	if err != nil {
		return run, fmt.Errorf("app.Learn: %w", err)
	}
	for k, n := range skipped {
		if run.Skipped == nil {
			run.Skipped = map[domain.OutcomeSkip]int{}
		}
		run.Skipped[k] += n
	}
	learnt, err := s.learntOutcomes(ctx, a.ID, from)
	if err != nil {
		return run, fmt.Errorf("app.Learn: %w", err)
	}
	tags := s.instrumentTags(ctx)
	var news []domain.TradeOutcome
	for _, t := range trades {
		// Folded already: stored by a run whose version was written (a run that failed after
		// storing its outcomes left them newer than the latest version: folded again now).
		if at, ok := learnt[t.PositionID]; ok && has && !at.After(latest.CreatedAt) {
			continue
		}
		// Learning is off for crypto (R96): a coin's trade is never folded into the records
		// the share agent reads (its playbooks' records are shares only).
		if s.cryptoTrade(ctx, t, tags(t.Instrument)) {
			if run.Skipped == nil {
				run.Skipped = map[domain.OutcomeSkip]int{}
			}
			run.Skipped[domain.SkipCrypto]++
			continue
		}
		d, err := s.d.Store.Decisions().ByRequestID(ctx, a.ID, t.OpenRequestID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			d = domain.Decision{}
		case err != nil:
			return run, fmt.Errorf("app.Learn: reading the decision of position %d: %w", t.PositionID, err)
		}
		o, skip := domain.OutcomeFrom(t, d, tags(t.Instrument).Market)
		if skip != "" {
			if run.Skipped == nil {
				run.Skipped = map[domain.OutcomeSkip]int{}
			}
			run.Skipped[skip]++
			continue
		}
		o.LearnedAt = now
		news = append(news, o)
	}
	// beginReset refuses while this run holds its claim; checked again before any write all
	// the same (fail closed: nothing is written during a reset).
	if s.rt.resetting.Load() {
		return run, fmt.Errorf("app.Learn: %s: nothing stored: %w", msgResetting, domain.ErrConflict)
	}
	// The outcomes first: a failure from here on stores no version, and the next run folds
	// what was stored (their LearnedAt is after the latest version).
	for _, o := range news {
		if err := s.d.Store.Knowledge().UpsertOutcome(ctx, o); err != nil {
			return run, fmt.Errorf("app.Learn: storing the outcome of position %d: %w", o.PositionID, err)
		}
		run.Positions = append(run.Positions, o.PositionID)
	}
	v := domain.KnowledgeVersion{
		ID: s.d.Random.ID(), AccountID: a.ID, CreatedAt: now, Outcomes: int64(len(news)), Note: learnNote(run.Positions, learnNoteMax),
		By: by.UserID,
	}
	if s.rt.resetting.Load() {
		return run, fmt.Errorf("app.Learn: %s: no version stored: %w", msgResetting, domain.ErrConflict)
	}
	if v, err = s.d.Store.Knowledge().CreateVersion(ctx, v, domain.Fold(prev, news)); err != nil {
		return run, fmt.Errorf("app.Learn: storing the knowledge version: %w", err)
	}
	run.Version = v
	details := fmt.Sprintf("version %d (%s): %d outcome(s), %s; skipped %s; mode %s", v.Seq, v.ID, len(news),
		learnNote(run.Positions, learnAuditMax), skippedText(run.Skipped), run.Mode)
	s.audit(ctx, by, "knowledge.learn", a.ID, details)
	s.emitFor(ctx, a.ID, by.Username, "knowledge.learned", domain.SeverityInfo, "Learnt after the close on "+a.Name,
		fmt.Sprintf("Knowledge version %d: %d closed trade(s) of ours added to the track records (%s mode).", v.Seq, len(news), run.Mode))
	return run, nil
}

// cryptoTrade reports whether a closed trade is crypto: its instrument (in, from the cache) is
// crypto, or its open order is stored with the crypto asset class.
func (s *Service) cryptoTrade(ctx context.Context, t domain.Trade, in domain.Instrument) bool {
	if in.Asset().Crypto() || in.Market == domain.MarketCrypto {
		return true
	}
	if t.OpenRequestID == "" {
		return false
	}
	o, err := s.d.Store.Orders().Get(ctx, t.OpenRequestID)
	return err == nil && o.Asset.Crypto()
}

// latestKnowledge returns the account's latest version (has = false when it has none).
func (s *Service) latestKnowledge(ctx context.Context, accountID string) (domain.KnowledgeVersion, bool, error) {
	v, err := s.d.Store.Knowledge().LatestVersion(ctx, accountID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.KnowledgeVersion{}, false, nil
	case err != nil:
		return domain.KnowledgeVersion{}, false, fmt.Errorf("reading the latest knowledge version: %w", err)
	}
	return v, true, nil
}

// learnDue says why the account may not learn at now ("" = it may): a market it trades is
// in session or closed less than LearnAfterClose ago, no market closed recently, it learnt
// after the latest close already, or a position or order of ours is open. On an eToro account
// whose lever holds longs at a loss (D84/D85) an open long does not hold learning up (it is
// learnt from once it is closed); a short, a Trading 212 position, a long on an account that
// closes longs at a loss, or any order not final (a close in flight) does.
func (s *Service) learnDue(ctx context.Context, a domain.Account, now time.Time, latest domain.KnowledgeVersion, has bool) (string, error) {
	if s.d.Calendar == nil {
		return "no market calendar", nil
	}
	ms, err := s.learnMarkets(ctx, a.ID)
	if err != nil {
		return "", err
	}
	var last time.Time
	for _, m := range ms {
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		if err != nil {
			return fmt.Sprintf("the %s calendar cannot be read: %v", m, err), nil
		}
		if trading && !now.Before(open) && now.Before(closeAt.Add(LearnAfterClose)) {
			return fmt.Sprintf("%s has not closed for the day (learning starts %s after the close)", m, LearnAfterClose), nil
		}
		if c, ok := s.lastClose(m, now); ok && c.After(last) {
			last = c
		}
	}
	switch {
	case last.IsZero():
		return "no market the account trades closed in the last days", nil
	case has && !latest.CreatedAt.Before(last.Add(LearnAfterClose)):
		return "already learnt after the latest close", nil
	}
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return "", fmt.Errorf("reading our positions: %w", err)
	}
	hold := s.holdLosingLongs(ctx, a.ID) // the lever (D85; Trading 212 too, R94)
	blocking := 0
	for _, p := range ours {
		if p.Direction == domain.Long && hold {
			continue // D84: held past the close at a loss (a close in flight is an order, below)
		}
		blocking++
	}
	if blocking > 0 {
		return fmt.Sprintf("%d position(s) of ours are open", blocking), nil
	}
	open, err := s.d.Store.Orders().ListOpen(ctx, a.ID)
	if err != nil {
		return "", fmt.Errorf("reading our orders: %w", err)
	}
	if len(open) > 0 {
		return fmt.Sprintf("%d order(s) of ours are not final", len(open)), nil
	}
	return "", nil
}

// learnMarkets are the markets the account trades: those of its watchlist that take entries,
// or every supported market when it has none (learning then waits until all have closed).
func (s *Service) learnMarkets(ctx context.Context, accountID string) ([]domain.Market, error) {
	wl, err := s.d.Store.Watchlist().List(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("reading the watchlist: %w", err)
	}
	var ms []domain.Market
	for _, w := range wl {
		if ok, _ := domain.EntriesAllowed(w.Instrument.Market); ok && !slices.Contains(ms, w.Instrument.Market) {
			ms = append(ms, w.Instrument.Market)
		}
	}
	if len(ms) == 0 {
		ms = slices.Clone(domain.Markets)
	}
	slices.Sort(ms)
	return ms, nil
}

// lastClose is market m's latest close at least LearnAfterClose before now, searched back
// over the last days (ok = false when none was found or the calendar failed).
func (s *Service) lastClose(m domain.Market, now time.Time) (time.Time, bool) {
	for k := range learnCloseSteps {
		_, closeAt, trading, err := s.d.Calendar.Session(m, now.Add(-time.Duration(k)*learnCloseStep))
		if err != nil {
			return time.Time{}, false
		}
		if trading && !closeAt.Add(LearnAfterClose).After(now) {
			return closeAt, true
		}
	}
	return time.Time{}, false
}

// learnPageOf is the page size reading trades and outcomes.
func (s *Service) learnPageOf() int {
	if s.learnPageSize > 0 {
		return s.learnPageSize
	}
	return learnPage
}

// ourTradesSince reads the account's closed trades of ours closed at or after from (zero =
// all), oldest first. It pages with the keyset (close time, position id), so trades sharing
// one close time are never skipped at a page boundary, however many there are.
func (s *Service) ourTradesSince(ctx context.Context, accountID string, from time.Time) ([]domain.Trade, error) {
	ours, size := true, s.learnPageOf()
	var out []domain.Trade
	f := ports.TradeFilter{From: from, Ours: &ours, Limit: size}
	for {
		page, err := s.d.Store.Trades().List(ctx, accountID, f)
		if err != nil {
			return nil, fmt.Errorf("reading our closed trades: %w", err)
		}
		out = append(out, page...)
		if len(page) < size {
			break
		}
		last := page[len(page)-1]
		f.Before, f.BeforePosition = last.ClosedAt, last.PositionID
	}
	slices.SortFunc(out, func(a, b domain.Trade) int {
		return cmp.Or(a.ClosedAt.Compare(b.ClosedAt), cmp.Compare(a.PositionID, b.PositionID))
	})
	return out, nil
}

// learntOutcomes maps the position ids of the account's stored outcomes closed at or after
// from (zero = all) to when each was learnt. It pages with the keyset (close time, position
// id), as ourTradesSince.
func (s *Service) learntOutcomes(ctx context.Context, accountID string, from time.Time) (map[int64]time.Time, error) {
	out := map[int64]time.Time{}
	size := s.learnPageOf()
	var before time.Time
	var beforePos int64
	for {
		page, err := s.d.Store.Knowledge().Outcomes(ctx, accountID, before, beforePos, size)
		if err != nil {
			return nil, fmt.Errorf("reading the stored outcomes: %w", err)
		}
		for _, o := range page {
			if !from.IsZero() && o.ClosedAt.Before(from) {
				return out, nil
			}
			out[o.PositionID] = o.LearnedAt
		}
		if len(page) < size {
			return out, nil
		}
		last := page[len(page)-1]
		before, beforePos = last.ClosedAt, last.PositionID
	}
}

// learnNote lists the positions a version used, cut to at most limit bytes ("… and N more").
func learnNote(ps []int64, limit int) string {
	if len(ps) == 0 {
		return "no new closed trade of ours"
	}
	var b strings.Builder
	b.WriteString("positions ")
	for i, p := range ps {
		part := strconv.FormatInt(p, 10)
		if i > 0 {
			part = ", " + part
		}
		tail := ""
		if rest := len(ps) - i - 1; rest > 0 {
			tail = fmt.Sprintf(" … and %d more", rest)
		}
		if b.Len()+len(part)+len(tail) > limit {
			// The previous step left room for exactly this tail.
			fmt.Fprintf(&b, " … and %d more", len(ps)-i)
			return b.String()
		}
		b.WriteString(part)
	}
	return b.String()
}

// skippedText names the skip reasons and their counts, sorted ("none" when there are none).
func skippedText(m map[domain.OutcomeSkip]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, string(k))
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[domain.OutcomeSkip(k)])
	}
	return strings.Join(parts, ", ")
}

// msgLearning is why an account's learning (or its reset) waits for the run in progress.
const msgLearning = "learning for this account is already running"

// claimLearn claims the account's learning slot; it says why not ("" = claimed): a data reset
// runs (checked under rt.mu, as beginReset checks the claims), or the account's learning
// runs already.
func (r *runtimeState) claimLearn(accountID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resetting.Load() {
		return msgResetting
	}
	if r.learning == nil {
		r.learning = map[string]bool{}
	}
	if r.learning[accountID] {
		return msgLearning
	}
	r.learning[accountID] = true
	return ""
}

// beginReset marks a data reset as running, unless one runs already or an account's learning
// runs (its run would write outcomes and a version folded from records the reset wipes).
// Checked under rt.mu, as claimLearn checks resetting.
func (r *runtimeState) beginReset() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.learning); n > 0 {
		return fmt.Errorf("learning after the close runs for %d account(s): reset when it has finished (a few minutes): %w", n, domain.ErrConflict)
	}
	if !r.resetting.CompareAndSwap(false, true) {
		return fmt.Errorf("%s: %w", msgResetting, domain.ErrConflict)
	}
	return nil
}

func (r *runtimeState) releaseLearn(accountID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.learning, accountID)
}

// ---------------------------------------------------------------------------------------
// Decision time (85.6).
// ---------------------------------------------------------------------------------------

// learnTick is what an agent tick knows of the account's learning, read once per tick.
type learnTick struct {
	mode    domain.LearnMode // "" = the setting could not be read
	version domain.KnowledgeVersion
	records []domain.TrackRecord
	err     error // the setting or the records could not be read
	// maxPosition is the playbooks' own position cap (the aggressiveness level's MaxPosition,
	// the same the strategy sizes with): an enlargement never passes it (CapEnlargement).
	maxPosition domain.BasisPoints
	// notes are the public notes that can make today an event day (D82), windows each
	// market's session window for them.
	notes   []domain.KnowledgeNote
	windows map[domain.Market]eventWindow
}

// readLearning reads the account's learning setting and, unless it is off, the latest
// version's records (none stored = no records, every action neutral).
func (s *Service) readLearning(ctx context.Context, accountID string) learnTick {
	set, err := s.d.Store.Knowledge().Settings(ctx, accountID)
	if err != nil {
		return learnTick{err: fmt.Errorf("reading the learning setting: %w", err)}
	}
	lt := learnTick{mode: set.Mode}
	if !set.Mode.Learns() {
		return lt
	}
	// The event days (D82) come from the public notes; unreadable notes are unreadable
	// knowledge (D78: no entry in apply mode).
	if lt.notes, lt.windows, err = s.readEventNotes(ctx); err != nil {
		lt.err = fmt.Errorf("reading the knowledge notes: %w", err)
		return lt
	}
	v, has, err := s.latestKnowledge(ctx, accountID)
	if err != nil {
		lt.err = err
		return lt
	}
	if !has {
		return lt
	}
	recs, err := s.d.Store.Knowledge().Records(ctx, accountID, v.ID)
	if err != nil {
		lt.err = fmt.Errorf("reading the track records: %w", err)
		return lt
	}
	lt.version, lt.records = v, recs
	return lt
}

// unreadable reports whether the tick's knowledge (setting, records or notes) could not be
// read.
func (lt learnTick) unreadable() bool { return lt.err != nil }

// blocksEntries says why the tick may make no entry because of learning ("" = it may): in
// apply mode, or when the mode itself is unknown, unreadable knowledge means no entry (D78,
// fail closed); in observe and off it changes nothing.
func (lt learnTick) blocksEntries() string {
	if lt.err == nil || lt.mode == domain.LearnOff || lt.mode == domain.LearnObserve {
		return ""
	}
	return "the knowledge cannot be read in apply mode: no entries this tick (D78): " + lt.err.Error()
}

// rankScore is a watchlist share's ranking score: its instrument record's score once it has
// LearnMinSample trades, otherwise 0 (neutral).
func (lt learnTick) rankScore(id domain.InstrumentID) domain.BasisPoints {
	return domain.LearnDecide(lt.records, domain.LearnRefs(id, "", "", "", "")).Score
}

// rank orders the watchlist by the learned ranking score, highest first; ties and unknown
// shares keep their order (stable). Only apply mode reorders; observe describes the order it
// would use in the trace. It returns the list to walk.
func (lt learnTick) rank(wl []domain.WatchItem, tr *AgentTrace) []domain.WatchItem {
	if lt.err != nil || !lt.mode.Learns() || len(lt.records) == 0 {
		return wl
	}
	ranked := slices.Clone(wl)
	slices.SortStableFunc(ranked, func(a, b domain.WatchItem) int {
		sa, sb := lt.rankScore(a.Instrument.ID), lt.rankScore(b.Instrument.ID)
		switch {
		case sa > sb:
			return -1
		case sa < sb:
			return 1
		}
		return 0
	})
	changed := !slices.EqualFunc(wl, ranked, func(a, b domain.WatchItem) bool { return a.Instrument.ID == b.Instrument.ID })
	if !changed {
		return wl
	}
	syms := make([]string, len(ranked))
	for i, w := range ranked {
		syms[i] = w.Instrument.Symbol
	}
	if lt.mode.Applies() {
		tr.Learning = "ranked by the track records: " + strings.Join(syms, ", ")
		return ranked
	}
	tr.Learning = "observe: would rank " + strings.Join(syms, ", ")
	return wl
}

// action is what the records would do to candidate c of share in, with the event day (D82:
// a market-wide release or an 8-K of the share in the session shrinks, never enlarges);
// event says what made it an event day ("" = none).
func (lt learnTick) action(in domain.Instrument, c domain.Candidate) (a domain.LearnAction, event string) {
	refs := domain.LearnRefs(c.Instrument, c.Playbook, domain.LoggedRegime(c.RegimeProbs), c.Direction, in.Market)
	factor, event := lt.eventDay(in)
	return domain.WithEventDay(domain.LearnDecide(lt.records, refs), factor), event
}

// describeAction says what an action does to size (after is the factored size).
func describeAction(a domain.LearnAction, size, after domain.Cents) string {
	switch {
	case a.Skip:
		return fmt.Sprintf("skip it (record score %d bp R over %d trades)", a.Score, a.Sample)
	case a.FactorBp == domain.FullSize:
		if a.Sample == 0 {
			return fmt.Sprintf("keep $%s (no track record yet)", size)
		}
		return fmt.Sprintf("keep $%s (record score %d bp R over %d trades)", size, a.Score, a.Sample)
	case a.FactorBp < domain.FullSize:
		return fmt.Sprintf("shrink $%s to $%s (%d %%, record score %d bp R over %d trades)", size, after, a.FactorBp/100, a.Score, a.Sample)
	}
	return fmt.Sprintf("enlarge $%s to $%s (%d %%, record score %d bp R over %d trades)", size, after, a.FactorBp/100, a.Score, a.Sample)
}

// recordStep runs the step "record" for a candidate sized size (= min(suggested, sizing)),
// right before the cost gate, the reviewer and AssessEntry. Off: no step. Observe: the step
// passes with what learning would have done and the size is unchanged. Apply: a skip refuses
// the candidate (ok = false); otherwise the size is scaled by the record's factor (50–150 %),
// an enlargement capped at the playbooks' own position cap of sizing (domain.PlaybookCap).
// dl gets the line for the decision log.
func recordStep(lt learnTick, in domain.Instrument, c domain.Candidate, size, sizing domain.Cents, dl *decisionLog, it *InstrumentTrace) (domain.Cents, bool) {
	switch {
	case lt.mode == domain.LearnOff:
		return size, true
	case lt.err != nil:
		// Only observe gets here (blocksEntries stops apply and an unknown mode).
		dl.learn = "observe: the knowledge cannot be read; nothing would change"
		it.pass(StepRecord, dl.learn)
		return size, true
	}
	a, event := lt.action(in, c)
	factored, capAt := domain.ApplyFactor(size, a.FactorBp), domain.PlaybookCap(sizing, lt.maxPosition)
	after := domain.CapEnlargement(size, factored, capAt)
	what := describeAction(a, size, after)
	if after < factored {
		what += fmt.Sprintf("; capped at the playbook's largest position $%s", capAt)
	}
	if event != "" {
		what += "; event day: " + event + " (shrink only)"
	}
	if !lt.mode.Applies() {
		dl.learn = "observe: would " + what
		it.pass(StepRecord, dl.learn)
		return size, true
	}
	dl.learn = "apply: " + what
	if a.Skip {
		return 0, it.fail(StepRecord, "the track record skips it: %s", what)
	}
	if after <= 0 {
		return 0, it.fail(StepRecord, "the track record leaves no size: %s", what)
	}
	it.pass(StepRecord, what)
	return after, true
}
