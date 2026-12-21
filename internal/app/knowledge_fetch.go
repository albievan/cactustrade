package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Reading the public sources (PLAN 85.11, D80–D83). While no market a watchlist trades is in
// session (after the close, and before the open), cactusTrade reads the sources an admin
// switched on — EDGAR filings of the watchlisted US shares, the Fed's monetary-policy
// releases, BLS's schedule, the IR feeds — and stores each item as a note built from its
// structured fields (domain.NewNote). It never calls a broker; it only reads public data
// through ports.PublicSources. Notes are kept 400 days after publication.
//
// A decision uses notes twice, and neither can enlarge an entry: the event-day shrink (D82:
// a market-wide release (FOMC, CPI, jobs; FOMC also from the dated table in domain/fomc.go)
// or an 8-K of the share within the session shrinks an entry's factor to at most 75 % / 50 %,
// only in apply mode), and the LLM reviewer's context (85.13: up to five recent notes inside
// the delimited untrusted block; the reviewer can still only shrink or reject). New notes may
// get an AI summary (85.12, knowledge_summary.go).

// Knowledge fetch timing.
const (
	// KnowledgeFetchEvery is the least time between two reads of one source (or feed).
	KnowledgeFetchEvery = 4 * time.Hour
	// knowledgeFilingsBack is how far back filings are read the first time; later reads go
	// back to the previous read minus knowledgeFilingsOverlap.
	knowledgeFilingsBack    = 30 * 24 * time.Hour
	knowledgeFilingsOverlap = 48 * time.Hour
	// knowledgeCIKMaxAge is how long EDGAR's ticker → CIK map is cached.
	knowledgeCIKMaxAge = 24 * time.Hour
	// knowledgeAhead is the latest publication time stored (a scheduled release).
	knowledgeAhead = 180 * 24 * time.Hour
	// knowledgeEventNotesMax bounds the notes read per agent tick for the event days.
	knowledgeEventNotesMax = 5_000
	// knowledgeFetchTimeout bounds one whole FetchKnowledgeAll.
	knowledgeFetchTimeout = 20 * time.Minute
	// knowledgeAuditMax bounds the fetch's audit details.
	knowledgeAuditMax = 2_000
)

// knowledgeFetchState is this process's fetch bookkeeping: one fetch at a time, and the
// cached ticker → CIK map.
type knowledgeFetchState struct {
	running atomic.Bool
	mu      sync.Mutex
	ciks    map[string]int64
	ciksAt  time.Time
}

// KnowledgeFetch is what one FetchKnowledgeAll did.
type KnowledgeFetch struct {
	// Why says why nothing was read ("" = it ran).
	Why string
	// Read are the sources read now; Added the new notes per source.
	Read   []domain.NoteSource
	Added  map[domain.NoteSource]int
	Feeds  int // IR feeds read
	Purged int64
	// Stopped says why the fetch stopped early ("" = it read everything due): a market
	// opened while it ran.
	Stopped string
	// Errors are the failures (a source, a share or a feed each); the rest went on.
	Errors []string
	// Summaries are the AI summaries of the new notes (85.12); their failures are not
	// fetch errors.
	Summaries SummaryRun
}

// AddedTotal is the number of new notes.
func (f KnowledgeFetch) AddedTotal() int {
	n := 0
	for _, v := range f.Added {
		n += v
	}
	return n
}

// FetchKnowledgeAll reads the public sources that are switched on, verified and due (system;
// the knowledge loop): only while no market a watchlist trades is in session, each source at
// most every KnowledgeFetchEvery. It stores new notes (the same item once), records each
// source's and feed's last read, purges notes published more than 400 days ago, and writes an
// audit row and an event. It never calls a broker. Not due = Why set and no error; the error
// is for a store failure or a cancelled ctx.
func (s *Service) FetchKnowledgeAll(ctx context.Context) (KnowledgeFetch, error) {
	out := KnowledgeFetch{Added: map[domain.NoteSource]int{}}
	if s.d.Sources == nil {
		out.Why = "the public sources are not available in this process"
		return out, nil
	}
	if !s.kfetch.running.CompareAndSwap(false, true) {
		out.Why = "a fetch of the public sources is running"
		return out, nil
	}
	defer s.kfetch.running.Store(false)
	// The whole fetch is bounded (each request has its own 15 s besides).
	ctx, cancel := context.WithTimeout(ctx, knowledgeFetchTimeout)
	defer cancel()
	k := s.d.Store.Knowledge()
	set, err := k.SourceSettings(ctx)
	if err != nil {
		return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
	}
	now := s.d.Clock.Now().UTC().Truncate(time.Microsecond)
	due := func(src domain.NoteSource) bool {
		_, verified := s.termsVerified(src)
		return set.Enabled(src) && verified && now.Sub(set.LastFetch[src]) >= KnowledgeFetchEvery
	}
	var feeds []domain.KnowledgeFeed
	if set.Enabled(domain.SourceFeeds) {
		all, err := k.Feeds(ctx)
		if err != nil {
			return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
		}
		for _, f := range all {
			if f.Enabled && now.Sub(f.LastFetch) >= KnowledgeFetchEvery {
				feeds = append(feeds, f)
			}
		}
	}
	srcs := slices.DeleteFunc(slices.Clone(domain.NoteSources), func(src domain.NoteSource) bool {
		return src == domain.SourceFeeds || !due(src)
	})
	if len(srcs) == 0 && len(feeds) == 0 {
		out.Why = "no source is switched on and due"
		return out, nil
	}
	wl, err := s.watchedInstruments(ctx)
	if err != nil {
		return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
	}
	if why := s.marketsInSession(wl, now); why != "" {
		out.Why = why
		return out, nil
	}
	// A market may open while the sources are read: checked again before each source and
	// each feed; once one is in session the fetch stops (what was read is kept).
	stillClosed := func() bool {
		if why := s.marketsInSession(wl, s.d.Clock.Now().UTC()); why != "" {
			out.Stopped = why
			return false
		}
		return true
	}
	var stored []domain.KnowledgeNote // the new notes, for the AI summaries
	store := func(src domain.NoteSource, inst domain.InstrumentID, items []domain.SourceItem) error {
		for _, it := range items {
			if !it.PublishedAt.IsZero() && (it.PublishedAt.Before(now.Add(-domain.NoteRetention)) || it.PublishedAt.After(now.Add(knowledgeAhead))) {
				continue
			}
			n, err := domain.NewNote(s.d.Random.ID(), src, inst, it, now)
			if err != nil {
				continue // an item without a usable title or link is not stored
			}
			added, err := k.AddNote(ctx, n)
			if err != nil {
				return fmt.Errorf("storing a %s note: %w", src, err)
			}
			if added {
				out.Added[src]++
				stored = append(stored, n)
			}
		}
		return nil
	}
	for _, src := range srcs {
		if err := ctx.Err(); err != nil {
			return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
		}
		if !stillClosed() {
			break
		}
		var errs []string
		switch src {
		case domain.SourceEDGAR:
			errs, err = s.fetchFilings(ctx, set, wl, now, store)
		case domain.SourceFed:
			errs, err = fetchOne(ctx, src, store, func() ([]domain.SourceItem, error) { return s.d.Sources.FedReleases(ctx) })
		case domain.SourceBLS:
			errs, err = fetchOne(ctx, src, store, func() ([]domain.SourceItem, error) { return s.d.Sources.BLSSchedule(ctx) })
		case domain.SourceFinnhub:
			errs, err = s.fetchFinnhub(ctx, set, wl, now, stillClosed, store)
		}
		if err != nil {
			return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
		}
		out.Read = append(out.Read, src)
		out.Errors = append(out.Errors, errs...)
		if err := k.SourceFetched(ctx, src, now, strings.Join(errs, "; ")); err != nil {
			return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
		}
	}
	if len(feeds) > 0 && out.Stopped == "" {
		var ferrs []string
		for _, f := range feeds {
			if err := ctx.Err(); err != nil {
				return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
			}
			if !stillClosed() {
				break
			}
			items, ferr := s.d.Sources.Feed(ctx, f.URL)
			msg := ""
			if ferr != nil {
				msg = ferr.Error()
				ferrs = append(ferrs, fmt.Sprintf("feed %s: %v", f.ID, ferr))
			} else if err := store(domain.SourceFeeds, f.Instrument, items); err != nil {
				return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
			}
			out.Feeds++
			if err := k.FeedFetched(ctx, f.ID, now, msg); err != nil && !errors.Is(err, domain.ErrNotFound) {
				return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
			}
		}
		out.Errors = append(out.Errors, ferrs...)
		if out.Feeds > 0 { // stopped before the first feed: nothing was read
			out.Read = append(out.Read, domain.SourceFeeds)
			if err := k.SourceFetched(ctx, domain.SourceFeeds, now, strings.Join(ferrs, "; ")); err != nil {
				return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
			}
		}
	}
	if out.Purged, err = k.PurgeNotes(ctx, now.Add(-domain.NoteRetention)); err != nil {
		return out, fmt.Errorf("app.FetchKnowledgeAll: %w", err)
	}
	// The AI summaries (85.12, D81): opt-in, capped per day; a failure leaves a summary
	// empty and never fails the fetch.
	out.Summaries = s.summarizeNotes(ctx, set, stored)
	s.recordFetch(ctx, out)
	return out, nil
}

// fetchOne reads one market-wide source and stores its items; a read failure is the
// source's error (returned in errs), a store failure the error.
func fetchOne(_ context.Context, src domain.NoteSource, store func(domain.NoteSource, domain.InstrumentID, []domain.SourceItem) error,
	read func() ([]domain.SourceItem, error),
) ([]string, error) {
	items, err := read()
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", src, err)}, nil
	}
	return nil, store(src, 0, items)
}

// fetchFilings reads the EDGAR filings of the watchlisted US shares (ticker → CIK through
// EDGAR's map, cached for a day): since the previous read minus two days, or 30 days back
// the first time. Without the contact nothing is read.
func (s *Service) fetchFilings(ctx context.Context, set domain.SourceSettings, wl []domain.Instrument, now time.Time,
	store func(domain.NoteSource, domain.InstrumentID, []domain.SourceItem) error,
) ([]string, error) {
	if set.Contact == "" {
		return []string{"edgar: the contact for the User-Agent is not set: EDGAR is not read"}, nil
	}
	ciks, err := s.tickerCIKs(ctx, set.Contact, now)
	if err != nil {
		return []string{fmt.Sprintf("edgar: the ticker map: %v", err)}, nil
	}
	since := now.Add(-knowledgeFilingsBack)
	if last := set.LastFetch[domain.SourceEDGAR]; !last.IsZero() && last.Add(-knowledgeFilingsOverlap).After(since) {
		since = last.Add(-knowledgeFilingsOverlap)
	}
	var errs []string
	for _, in := range wl {
		if in.Market != domain.MarketNYSE {
			continue // EDGAR covers US companies
		}
		cik, ok := ciks[edgarTicker(in.Symbol)]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return errs, err
		}
		items, err := s.d.Sources.Filings(ctx, set.Contact, cik, since)
		if err != nil {
			errs = append(errs, fmt.Sprintf("edgar %s: %v", in.Symbol, err))
			continue
		}
		if err := store(domain.SourceEDGAR, in.ID, items); err != nil {
			return errs, err
		}
	}
	return errs, nil
}

// edgarTicker is the EDGAR ticker of an eToro symbol (upper case, "." → "-": BRK.B →
// BRK-B).
func edgarTicker(sym string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(sym), ".", "-"))
}

// tickerCIKs returns EDGAR's ticker → CIK map, read at most once a day.
func (s *Service) tickerCIKs(ctx context.Context, contact string, now time.Time) (map[string]int64, error) {
	s.kfetch.mu.Lock()
	defer s.kfetch.mu.Unlock()
	if s.kfetch.ciks != nil && now.Sub(s.kfetch.ciksAt) < knowledgeCIKMaxAge {
		return s.kfetch.ciks, nil
	}
	m, err := s.d.Sources.TickerCIKs(ctx, contact)
	if err != nil {
		return nil, err
	}
	s.kfetch.ciks, s.kfetch.ciksAt = m, now
	return m, nil
}

// watchedInstruments are the instruments on any account's watchlist, each once, by id.
func (s *Service) watchedInstruments(ctx context.Context) ([]domain.Instrument, error) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the accounts: %w", err)
	}
	seen := map[domain.InstrumentID]bool{}
	var out []domain.Instrument
	for _, a := range as {
		items, err := s.d.Store.Watchlist().List(ctx, a.ID)
		if err != nil {
			return nil, fmt.Errorf("reading a watchlist: %w", err)
		}
		for _, w := range items {
			if !seen[w.Instrument.ID] {
				seen[w.Instrument.ID] = true
				out = append(out, w.Instrument)
			}
		}
	}
	slices.SortFunc(out, func(a, b domain.Instrument) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// marketsInSession says why the sources are not read now ("" = they may be): a market of
// the watchlisted shares (every supported market when none is watched) is in session, or
// the calendar cannot tell.
func (s *Service) marketsInSession(wl []domain.Instrument, now time.Time) string {
	if s.d.Calendar == nil {
		return "no market calendar"
	}
	var ms []domain.Market
	for _, in := range wl {
		if ok, _ := domain.EntriesAllowed(in.Market); ok && !slices.Contains(ms, in.Market) {
			ms = append(ms, in.Market)
		}
	}
	if len(ms) == 0 {
		ms = slices.Clone(domain.Markets)
	}
	slices.Sort(ms)
	for _, m := range ms {
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		switch {
		case err != nil:
			return fmt.Sprintf("the %s calendar cannot be read: %v", m, err)
		case trading && !now.Before(open) && now.Before(closeAt):
			return fmt.Sprintf("%s is in session: the public sources are read while no watched market is", m)
		}
	}
	return ""
}

// recordFetch writes the fetch's audit row and event.
func (s *Service) recordFetch(ctx context.Context, f KnowledgeFetch) {
	parts := make([]string, 0, len(f.Read))
	for _, src := range f.Read {
		parts = append(parts, fmt.Sprintf("%s %d", src, f.Added[src]))
	}
	details := fmt.Sprintf("new notes: %s; feeds read %d; purged %d", strings.Join(parts, ", "), f.Feeds, f.Purged)
	if f.Stopped != "" {
		details += "; stopped early: " + f.Stopped
	}
	if sr := f.Summaries; sr.Done+sr.Failed+sr.Capped > 0 || sr.Why != "" {
		details += fmt.Sprintf("; AI summaries %d, failed %d, over the daily cap %d", sr.Done, sr.Failed, sr.Capped)
		if sr.Why != "" {
			details += " (" + sr.Why + ")"
		}
	}
	if len(f.Errors) > 0 {
		details += "; errors: " + strings.Join(f.Errors, "; ")
	}
	s.audit(ctx, Principal{}, "knowledge.fetch", "", domain.Truncate(details, knowledgeAuditMax))
	sev, title := domain.SeverityInfo, "Public sources read"
	if len(f.Errors) > 0 {
		sev, title = domain.SeverityWarning, "Public sources read, with errors"
	}
	s.emit(ctx, "", "knowledge.fetched", sev, title,
		domain.Truncate(fmt.Sprintf("%d new note(s) from %s; %d error(s). Notes are public data shown as text; they only ever shrink an entry on an event day.",
			f.AddedTotal(), strings.Join(parts, ", "), len(f.Errors)), 500))
}

// ---------------------------------------------------------------------------------------
// Event days at decision time (D82).
// ---------------------------------------------------------------------------------------

// eventWindow is the time a session's events fall in: from 24 hours before its close to the
// close.
type eventWindow struct{ from, to time.Time }

// readEventNotes reads the notes that can make today an event day for any market, and each
// market's window (a market not trading now has none: it takes no entries). A calendar
// error gives the window [now − 24 h, now] (conservative: the notes of the last day count).
func (s *Service) readEventNotes(ctx context.Context) ([]domain.KnowledgeNote, map[domain.Market]eventWindow, error) {
	now := s.d.Clock.Now().UTC()
	wins := map[domain.Market]eventWindow{}
	from, to := now.Add(-24*time.Hour), now
	for _, m := range domain.Markets {
		w := eventWindow{now.Add(-24 * time.Hour), now}
		if s.d.Calendar != nil {
			if _, closeAt, trading, err := s.d.Calendar.Session(m, now); err == nil && trading {
				w = eventWindow{closeAt.Add(-24 * time.Hour), closeAt}
			}
		}
		wins[m] = w
		if w.from.Before(from) {
			from = w.from
		}
		if w.to.After(to) {
			to = w.to
		}
	}
	// Only releases and filings can make an event day: feed items (any number of them) are
	// not read, so they can never fill the window and block entries.
	notes, err := s.d.Store.Knowledge().Notes(ctx, ports.NoteFilter{
		From: from, To: to, Kinds: []domain.NoteKind{domain.NoteRelease, domain.NoteFiling}, Limit: knowledgeEventNotesMax,
	})
	if err != nil {
		return nil, nil, err
	}
	if len(notes) >= knowledgeEventNotesMax {
		return nil, nil, fmt.Errorf("more than %d notes in the event window: they cannot all be read", knowledgeEventNotesMax-1)
	}
	return notes, wins, nil
}

// eventDay is the event-day factor (D82) for share in and what made it.
func (lt learnTick) eventDay(in domain.Instrument) (domain.BasisPoints, string) {
	w, ok := lt.windows[in.Market]
	if !ok {
		return domain.FullSize, ""
	}
	release, filing := domain.EventDayFlags(lt.notes, in.ID, w.from, w.to)
	// The scheduled FOMC decisions come from the dated table (D82): the Fed's statement
	// arrives in the feed only after the session it would have marked.
	fomc := domain.FOMCInWindow(w.from, w.to)
	var why []string
	switch {
	case fomc && release:
		why = append(why, "a scheduled FOMC decision and a market-wide release")
	case fomc:
		why = append(why, "a scheduled FOMC decision")
	case release:
		why = append(why, "a market-wide release (FOMC, CPI or jobs)")
	}
	release = release || fomc
	if filing {
		why = append(why, "an 8-K of "+in.Symbol)
	}
	return domain.EventDayFactor(release, filing), strings.Join(why, " and ")
}
