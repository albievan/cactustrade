package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// Finnhub as a public source (R119): the owner's API key (write-only), the market news
// categories and the company-news switch, and the read itself. Terms (verified 2026-12-21):
// personal use only, never redistributed, deleted with the subscription: removing the key
// switches the source off and deletes its notes. Nothing here reaches a broker.

// settingFinnhub holds FinnhubSettings as JSON (never the key).
const settingFinnhub = "knowledge.finnhub"

// FinnhubSetup is Finnhub's setup for the admin: whether a key is set (never the key), the
// settings, and the source's switch and last read.
type FinnhubSetup struct {
	KeySet       bool
	KeyUpdatedAt time.Time
	domain.FinnhubSettings
	On        bool
	LastFetch time.Time
	LastError string
}

type finnhubJSON struct {
	Categories []string `json:"categories"`
	Company    bool     `json:"company"`
}

// finnhubSettings reads the stored settings (none = domain.DefaultFinnhubSettings).
func (s *Service) finnhubSettings(ctx context.Context) (domain.FinnhubSettings, error) {
	v, err := s.d.Store.Settings().Get(ctx, settingFinnhub)
	switch {
	case errors.Is(err, domain.ErrNotFound) || (err == nil && v == ""):
		return domain.DefaultFinnhubSettings(), nil
	case err != nil:
		return domain.FinnhubSettings{}, err
	}
	// An unreadable row is an error (fail closed: nothing is read); saving the settings again
	// replaces it.
	var j finnhubJSON
	if err := json.Unmarshal([]byte(v), &j); err != nil {
		return domain.FinnhubSettings{}, fmt.Errorf("the stored Finnhub settings: %w", err)
	}
	return domain.FinnhubSettings{Categories: j.Categories, Company: j.Company}.Normalize()
}

// finnhubKeySet reports whether the owner's Finnhub key is stored, and since when.
func (s *Service) finnhubKeySet(ctx context.Context) (bool, time.Time, error) {
	st, err := s.d.Secrets.Status(ctx)
	if err != nil {
		return false, time.Time{}, err
	}
	m, ok := st[domain.CredFinnhubKey]
	return ok, m.UpdatedAt, nil
}

// FinnhubSetupView returns Finnhub's setup (admin).
func (s *Service) FinnhubSetupView(ctx context.Context, p Principal) (FinnhubSetup, error) {
	if err := s.sourcesAdmin(p, false); err != nil {
		return FinnhubSetup{}, err
	}
	return s.finnhubSetup(ctx)
}

func (s *Service) finnhubSetup(ctx context.Context) (FinnhubSetup, error) {
	f, err := s.finnhubSettings(ctx)
	if err != nil {
		return FinnhubSetup{}, fmt.Errorf("app.FinnhubSetup: %w", err)
	}
	set, err := s.d.Store.Knowledge().SourceSettings(ctx)
	if err != nil {
		return FinnhubSetup{}, fmt.Errorf("app.FinnhubSetup: %w", err)
	}
	keySet, at, err := s.finnhubKeySet(ctx)
	if err != nil {
		return FinnhubSetup{}, fmt.Errorf("app.FinnhubSetup: %w", err)
	}
	return FinnhubSetup{
		KeySet: keySet, KeyUpdatedAt: at, FinnhubSettings: f, On: set.Enabled(domain.SourceFinnhub),
		LastFetch: set.LastFetch[domain.SourceFinnhub], LastError: set.LastError[domain.SourceFinnhub],
	}, nil
}

// SetFinnhub stores Finnhub's settings and, when key is not nil, its API key (admin, web
// session; the key also needs PermManageSecrets). The key is write-only. key "" removes it:
// the source is switched off and every Finnhub note deleted (Finnhub's terms: the data goes
// with the subscription). Audited (never the key), with an event.
func (s *Service) SetFinnhub(ctx context.Context, p Principal, f domain.FinnhubSettings, key *string) (FinnhubSetup, error) {
	if err := s.sourcesAdmin(p, true); err != nil {
		return FinnhubSetup{}, err
	}
	if key != nil {
		if err := s.authorize(p, domain.PermManageSecrets); err != nil {
			return FinnhubSetup{}, err
		}
	}
	f, err := f.Normalize()
	if err != nil {
		return FinnhubSetup{}, err
	}
	var k string
	if key != nil && strings.TrimSpace(*key) != "" {
		if k, err = domain.NormalizeFinnhubKey(*key); err != nil {
			return FinnhubSetup{}, err
		}
	}
	b, err := json.Marshal(finnhubJSON{Categories: f.Categories, Company: f.Company})
	if err != nil {
		return FinnhubSetup{}, fmt.Errorf("app.SetFinnhub: %w", err)
	}
	now := s.d.Clock.Now().UTC()
	if err := s.d.Store.Settings().Set(ctx, settingFinnhub, string(b), now); err != nil {
		return FinnhubSetup{}, fmt.Errorf("app.SetFinnhub: %w", err)
	}
	detail := fmt.Sprintf("market news %s, company news %s", cmpOrNone(strings.Join(f.Categories, ", ")), onOff(f.Company))
	switch {
	case key == nil:
	case k != "":
		if err := s.d.Secrets.Put(ctx, domain.CredFinnhubKey, k); err != nil {
			return FinnhubSetup{}, fmt.Errorf("app.SetFinnhub: %w", err)
		}
		detail += ", API key set"
	default:
		n, err := s.removeFinnhubKey(ctx, p, now)
		if err != nil {
			return FinnhubSetup{}, fmt.Errorf("app.SetFinnhub: %w", err)
		}
		detail += fmt.Sprintf(", API key removed: source off, %d Finnhub notes deleted", n)
	}
	s.audit(ctx, p, "knowledge.finnhub", string(domain.SourceFinnhub), detail)
	s.emit(ctx, p.Username, "knowledge.finnhub", domain.SeverityInfo, "Finnhub settings changed", detail+".")
	return s.finnhubSetup(ctx)
}

// removeFinnhubKey deletes the key, switches the source off and deletes its notes.
func (s *Service) removeFinnhubKey(ctx context.Context, p Principal, now time.Time) (int64, error) {
	if err := s.d.Secrets.Delete(ctx, domain.CredFinnhubKey); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return 0, err
	}
	k := s.d.Store.Knowledge()
	set, err := k.SourceSettings(ctx)
	if err != nil {
		return 0, err
	}
	if set.Enabled(domain.SourceFinnhub) {
		next := domain.SourceSettings{On: map[domain.NoteSource]bool{}, Contact: set.Contact, Summaries: set.Summaries, UpdatedAt: now, UpdatedBy: p.UserID}
		for _, src := range domain.NoteSources {
			next.On[src] = set.Enabled(src) && src != domain.SourceFinnhub
		}
		if err := k.PutSourceSettings(ctx, next); err != nil {
			return 0, err
		}
	}
	return k.DeleteNotesOfSource(ctx, domain.SourceFinnhub)
}

func cmpOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// fetchFinnhub reads Finnhub (R119): each chosen market-news category as market-wide notes,
// then, when switched on, the company news of the watched US shares (at most
// domain.MaxFinnhubCompanies, by symbol) as that share's notes, since the previous read minus
// a day (three days back the first time). Without a key nothing is read. It stops once a
// market opens (stillClosed).
func (s *Service) fetchFinnhub(ctx context.Context, set domain.SourceSettings, wl []domain.Instrument, now time.Time,
	stillClosed func() bool, store func(domain.NoteSource, domain.InstrumentID, []domain.SourceItem) error,
) ([]string, error) {
	key, err := s.d.Secrets.Get(ctx, domain.CredFinnhubKey)
	switch {
	case errors.Is(err, domain.ErrNotFound) || (err == nil && key == ""):
		return []string{"finnhub: the API key is not set: Finnhub is not read"}, nil
	case err != nil:
		return nil, err
	}
	f, err := s.finnhubSettings(ctx)
	if err != nil {
		return nil, err
	}
	var errs []string
	for _, c := range f.Categories {
		if err := ctx.Err(); err != nil {
			return errs, err
		}
		items, err := s.d.Sources.FinnhubMarketNews(ctx, key, c)
		if err != nil {
			errs = append(errs, fmt.Sprintf("finnhub %s news: %v", c, err))
			continue
		}
		if err := store(domain.SourceFinnhub, 0, items); err != nil {
			return errs, err
		}
	}
	if !f.Company {
		return errs, nil
	}
	from := now.Add(-domain.FinnhubCompanyBack)
	if last := set.LastFetch[domain.SourceFinnhub]; !last.IsZero() && last.Add(-domain.FinnhubCompanyOverlap).After(from) {
		from = last.Add(-domain.FinnhubCompanyOverlap)
	}
	var us []domain.Instrument
	for _, in := range wl {
		// Finnhub's company news covers North American companies only.
		if in.Market == domain.MarketNYSE && domain.FinnhubSymbol(in.Symbol) && !slices.ContainsFunc(us, func(x domain.Instrument) bool { return x.Symbol == in.Symbol }) {
			us = append(us, in)
		}
	}
	slices.SortFunc(us, func(a, b domain.Instrument) int { return strings.Compare(a.Symbol, b.Symbol) })
	for _, in := range us[:min(len(us), domain.MaxFinnhubCompanies)] {
		if err := ctx.Err(); err != nil {
			return errs, err
		}
		if !stillClosed() {
			break
		}
		items, err := s.d.Sources.FinnhubCompanyNews(ctx, key, in.Symbol, from, now)
		if err != nil {
			errs = append(errs, fmt.Sprintf("finnhub %s: %v", in.Symbol, err))
			continue
		}
		if err := store(domain.SourceFinnhub, in.ID, items); err != nil {
			return errs, err
		}
	}
	return errs, nil
}
