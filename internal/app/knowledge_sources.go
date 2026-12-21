package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The notes, sources and feeds on the Knowledge page (85.11). Notes are public data: anyone
// with access to an account sees them on its page. The sources (switches and the contact)
// and the IR feeds are admin settings; changing them needs a web session, and every change
// is audited.

// Paging of the notes list.
const (
	knowledgeNotesDefault = 50
	knowledgeNotesMax     = 200
)

// msgSourcesNotSession is why an API key cannot change the sources or feeds.
const msgSourcesNotSession = "the public sources and IR feeds are changed in the web UI, not with an API key"

// NoteView is a note with its share's symbol and its link's host, for people.
type NoteView struct {
	domain.KnowledgeNote
	Symbol string // "" for a market-wide note
	Host   string // the link's host
}

// noteHost is a link's host ("" when it has none).
func noteHost(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// KnowledgeNotes lists the public notes on account accountID's Knowledge page (view access):
// those of instrument (nil = every note; 0 = the market-wide ones), newest first, after the
// keyset (before, beforeID), at most limit (0 = 50, up to 200).
func (s *Service) KnowledgeNotes(ctx context.Context, p Principal, accountID string, instrument *domain.InstrumentID, before time.Time, beforeID string, limit int) ([]NoteView, error) {
	switch {
	case limit == 0:
		limit = knowledgeNotesDefault
	case limit < 1 || limit > knowledgeNotesMax:
		return nil, domain.Invalid("limit", "must be 1–200")
	}
	if beforeID != "" && before.IsZero() {
		return nil, domain.Invalid("beforeId", "goes with before")
	}
	if instrument != nil && *instrument < 0 {
		return nil, domain.Invalid("instrument", "must not be negative")
	}
	if _, err := s.knowledgeAccount(ctx, p, accountID); err != nil {
		return nil, err
	}
	ns, err := s.d.Store.Knowledge().Notes(ctx, ports.NoteFilter{Instrument: instrument, Before: before, BeforeID: beforeID, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("app.KnowledgeNotes: %w", err)
	}
	syms := s.symbols(ctx)
	out := make([]NoteView, 0, len(ns))
	for _, n := range ns {
		v := NoteView{KnowledgeNote: n, Host: noteHost(n.URL)}
		if n.Instrument > 0 {
			v.Symbol = syms(n.Instrument)
		}
		out = append(out, v)
	}
	return out, nil
}

// SourceView is one public source as the admin panel shows it.
type SourceView struct {
	Source domain.NoteSource
	Label  string
	Hosts  []string
	On     bool
	// Terms says when its terms were verified (domain.SourceTermsVerified); CanEnable is
	// false for a source that may not be switched on yet.
	Terms     string
	CanEnable bool
	LastFetch time.Time
	LastError string
}

// SourcesView is the public sources' settings.
type SourcesView struct {
	Sources   []SourceView
	Contact   string
	UserAgent string // what is sent, for the admin to check
	UpdatedAt time.Time
	UpdatedBy string // a username
	// Summaries says whether new notes get an AI summary (85.12, D81); SummariesPerDay is the
	// daily cap (domain.KnowledgeSummariesPerDay) and SummariesToday the calls made today
	// (UTC). SummaryProfile names the LLM profile they use; SummaryWhy says why none can be
	// made ("" = they can).
	Summaries       bool
	SummariesPerDay int
	SummariesToday  int
	SummaryProfile  string
	SummaryWhy      string
}

// sourcesAdmin checks an admin (any principal) and, for a change, a web session.
func (s *Service) sourcesAdmin(p Principal, change bool) error {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return err
	}
	if change && p.Via != ViaSession {
		return fmt.Errorf("%s: %w", msgSourcesNotSession, domain.ErrForbidden)
	}
	return nil
}

// KnowledgeSources returns the public sources' settings (admin).
func (s *Service) KnowledgeSources(ctx context.Context, p Principal) (SourcesView, error) {
	if err := s.sourcesAdmin(p, false); err != nil {
		return SourcesView{}, err
	}
	set, err := s.d.Store.Knowledge().SourceSettings(ctx)
	if err != nil {
		return SourcesView{}, fmt.Errorf("app.KnowledgeSources: %w", err)
	}
	return s.sourcesView(ctx, set)
}

func (s *Service) sourcesView(ctx context.Context, set domain.SourceSettings) (SourcesView, error) {
	today, err := s.summariesToday(ctx, s.d.Clock.Now())
	if err != nil {
		return SourcesView{}, fmt.Errorf("app.KnowledgeSources: %w", err)
	}
	out := SourcesView{
		Contact: set.Contact, UserAgent: domain.SourcesUserAgent(s.cfg.Version, set.Contact),
		UpdatedAt: set.UpdatedAt, UpdatedBy: s.userNames(ctx)(set.UpdatedBy),
		Summaries: set.Summaries, SummariesPerDay: domain.KnowledgeSummariesPerDay, SummariesToday: today,
	}
	pr, _, why := s.summaryProfile(ctx)
	switch {
	case s.d.Summarizer == nil:
		out.SummaryWhy = "AI summaries are not available in this process"
	case why != "":
		out.SummaryWhy = why
	default:
		out.SummaryProfile = pr.Name
	}
	keySet, _, err := s.finnhubKeySet(ctx)
	if err != nil {
		return SourcesView{}, fmt.Errorf("app.KnowledgeSources: %w", err)
	}
	for _, src := range domain.NoteSources {
		terms, ok := s.termsVerified(src)
		if src == domain.SourceFinnhub && ok && !keySet {
			terms, ok = terms+"; no API key yet: set it under News and IR feeds → Finnhub", false
		}
		out.Sources = append(out.Sources, SourceView{
			Source: src, Label: domain.SourceLabel(src), Hosts: domain.SourceHosts(src), On: set.Enabled(src),
			Terms: terms, CanEnable: ok, LastFetch: set.LastFetch[src], LastError: set.LastError[src],
		})
	}
	return out, nil
}

// SetKnowledgeSources switches the public sources and sets the User-Agent contact (admin, web
// session). A source whose terms were not verified cannot be switched on (D80), nor EDGAR
// without a contact. summaries switches the AI summaries of new notes (D81; nil = unchanged).
// Audited (the switches; the contact only as set, changed or cleared), with an event.
func (s *Service) SetKnowledgeSources(ctx context.Context, p Principal, on map[domain.NoteSource]bool, contact string, summaries *bool) (SourcesView, error) {
	if err := s.sourcesAdmin(p, true); err != nil {
		return SourcesView{}, err
	}
	contact = strings.TrimSpace(contact)
	if err := domain.ValidateContact(contact); err != nil {
		return SourcesView{}, err
	}
	next := domain.SourceSettings{On: map[domain.NoteSource]bool{}, Contact: contact, UpdatedAt: s.d.Clock.Now().UTC(), UpdatedBy: p.UserID}
	for src, v := range on {
		if !src.Valid() {
			return SourcesView{}, domain.Invalid("sources", "unknown source "+domain.CleanCode(string(src)))
		}
		if !v {
			continue
		}
		if terms, ok := s.termsVerified(src); !ok {
			return SourcesView{}, domain.Invalid("sources", fmt.Sprintf("%s cannot be switched on: %s", src, terms))
		}
		next.On[src] = true
	}
	if next.On[domain.SourceFinnhub] {
		keySet, _, err := s.finnhubKeySet(ctx)
		if err != nil {
			return SourcesView{}, fmt.Errorf("app.SetKnowledgeSources: %w", err)
		}
		if !keySet {
			return SourcesView{}, domain.Invalid("sources", "Finnhub needs its API key first (News and IR feeds → Finnhub)")
		}
	}
	if next.On[domain.SourceEDGAR] && contact == "" {
		return SourcesView{}, domain.Invalid("contact", "SEC EDGAR requires a contact (an e-mail address) in the User-Agent")
	}
	k := s.d.Store.Knowledge()
	old, err := k.SourceSettings(ctx)
	if err != nil {
		return SourcesView{}, fmt.Errorf("app.SetKnowledgeSources: %w", err)
	}
	next.Summaries = old.Summaries
	if summaries != nil {
		next.Summaries = *summaries
	}
	if err := k.PutSourceSettings(ctx, next); err != nil {
		return SourcesView{}, fmt.Errorf("app.SetKnowledgeSources: %w", err)
	}
	var changes []string
	for _, src := range domain.NoteSources {
		if old.Enabled(src) != next.On[src] {
			changes = append(changes, fmt.Sprintf("%s %s", src, onOff(next.On[src])))
		}
	}
	if old.Summaries != next.Summaries {
		changes = append(changes, "AI summaries "+onOff(next.Summaries))
	}
	switch {
	case old.Contact == contact:
	case old.Contact == "":
		changes = append(changes, "contact set")
	case contact == "":
		changes = append(changes, "contact cleared")
	default:
		changes = append(changes, "contact changed")
	}
	if len(changes) > 0 {
		s.audit(ctx, p, "knowledge.sources_changed", "", strings.Join(changes, ", "))
		s.emit(ctx, p.Username, "knowledge.sources_changed", domain.SeverityInfo, "Public sources changed",
			strings.Join(changes, ", ")+". Sources are read only while no watched market is in session.")
	}
	set, err := k.SourceSettings(ctx)
	if err != nil {
		return SourcesView{}, fmt.Errorf("app.SetKnowledgeSources: %w", err)
	}
	return s.sourcesView(ctx, set)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// FeedView is an IR feed with its share's symbol and who added it.
type FeedView struct {
	domain.KnowledgeFeed
	Symbol      string
	AddedByName string
}

// KnowledgeFeeds lists the IR feeds (admin).
func (s *Service) KnowledgeFeeds(ctx context.Context, p Principal) ([]FeedView, error) {
	if err := s.sourcesAdmin(p, false); err != nil {
		return nil, err
	}
	fs, err := s.d.Store.Knowledge().Feeds(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.KnowledgeFeeds: %w", err)
	}
	syms, names := s.symbols(ctx), s.userNames(ctx)
	out := make([]FeedView, 0, len(fs))
	for _, f := range fs {
		sym := "" // a feed for all shares (R117) has no symbol
		if f.Instrument > 0 {
			sym = syms(f.Instrument)
		}
		out = append(out, FeedView{KnowledgeFeed: f, Symbol: sym, AddedByName: names(f.AddedBy)})
	}
	return out, nil
}

// allSharesLabel names the feeds for all shares (instrument 0, R117) in events and the audit.
const allSharesLabel = "all shares"

// AddKnowledgeFeed adds an IR feed (an https RSS or Atom address on the public internet,
// domain.ValidateFeedURL) for a cached share (admin, web session), at most
// domain.MaxFeedsPerInstrument per share; instrument 0 adds a news feed for all shares
// (R117), at most domain.MaxMarketFeeds, whose items are market-wide notes. It is read
// GET-only as a feed, only on its host, when the feeds source is on. Audited, with an event.
func (s *Service) AddKnowledgeFeed(ctx context.Context, p Principal, instrument domain.InstrumentID, rawURL string) (FeedView, error) {
	if err := s.sourcesAdmin(p, true); err != nil {
		return FeedView{}, err
	}
	u, err := domain.ValidateFeedURL(rawURL)
	if err != nil {
		return FeedView{}, err
	}
	if instrument < 0 {
		return FeedView{}, domain.Invalid("instrumentId", "a share, or 0 for all shares")
	}
	// A fixed source's site is read only through its own endpoints and switch (D80): a feed
	// anywhere on its domain would bypass both.
	if domain.FixedSourceDomain(noteHost(u)) {
		return FeedView{}, domain.Invalid("url", "this host is on a fixed public source's domain: switch that source on instead")
	}
	label, limit, symbol := allSharesLabel, domain.MaxMarketFeeds, ""
	if instrument > 0 {
		in, _, err := s.d.Store.Instruments().Get(ctx, instrument)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return FeedView{}, domain.Invalid("instrumentId", "the share is not known: add it to a watchlist first")
		case err != nil:
			return FeedView{}, fmt.Errorf("app.AddKnowledgeFeed: %w", err)
		}
		label, limit, symbol = in.Symbol, domain.MaxFeedsPerInstrument, in.Symbol
	}
	k := s.d.Store.Knowledge()
	fs, err := k.Feeds(ctx)
	if err != nil {
		return FeedView{}, fmt.Errorf("app.AddKnowledgeFeed: %w", err)
	}
	if n := len(slices.DeleteFunc(fs, func(f domain.KnowledgeFeed) bool { return f.Instrument != instrument })); n >= limit {
		if instrument == 0 {
			return FeedView{}, domain.Invalid("url", fmt.Sprintf("at most %d feeds for all shares", limit))
		}
		return FeedView{}, domain.Invalid("url", fmt.Sprintf("a share has at most %d feeds", limit))
	}
	f := domain.KnowledgeFeed{ID: s.d.Random.ID(), Instrument: instrument, URL: u, AddedBy: p.UserID, AddedAt: s.d.Clock.Now().UTC().Truncate(time.Microsecond), Enabled: true}
	if err := k.AddFeed(ctx, f); err != nil {
		return FeedView{}, fmt.Errorf("app.AddKnowledgeFeed: %w", err)
	}
	s.audit(ctx, p, "knowledge.feed_added", f.ID, fmt.Sprintf("%s: %s", label, u))
	s.emit(ctx, p.Username, "knowledge.feed_added", domain.SeverityInfo, "Feed added for "+label,
		"Host "+noteHost(u)+". It is read as a feed only, on its own host, while no watched market is in session.")
	return FeedView{KnowledgeFeed: f, Symbol: symbol, AddedByName: p.Username}, nil
}

// DeleteKnowledgeFeed removes an IR feed (admin, web session); its notes are kept until
// they expire. Audited, with an event.
func (s *Service) DeleteKnowledgeFeed(ctx context.Context, p Principal, id string) error {
	if err := s.sourcesAdmin(p, true); err != nil {
		return err
	}
	if id == "" || len(id) > 64 {
		return domain.Invalid("feedId", "1 to 64 bytes")
	}
	k := s.d.Store.Knowledge()
	fs, err := k.Feeds(ctx)
	if err != nil {
		return fmt.Errorf("app.DeleteKnowledgeFeed: %w", err)
	}
	i := slices.IndexFunc(fs, func(f domain.KnowledgeFeed) bool { return f.ID == id })
	if i < 0 {
		return fmt.Errorf("feed %s: %w", id, domain.ErrNotFound)
	}
	if err := k.DeleteFeed(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteKnowledgeFeed: %w", err)
	}
	sym := allSharesLabel
	if fs[i].Instrument > 0 {
		sym = s.symbols(ctx)(fs[i].Instrument)
	}
	s.audit(ctx, p, "knowledge.feed_removed", id, fmt.Sprintf("%s: %s", sym, fs[i].URL))
	s.emit(ctx, p.Username, "knowledge.feed_removed", domain.SeverityInfo, "Feed removed for "+sym, "Host "+noteHost(fs[i].URL)+".")
	return nil
}
