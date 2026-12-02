package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/albievan/cactustrade/internal/domain"
)

// ThemeView is a theme with its picked shares looked up (symbol and name).
type ThemeView struct {
	domain.Theme
	Shares []domain.Instrument
}

func (s *Service) themeView(ctx context.Context, t domain.Theme) ThemeView {
	out := ThemeView{Theme: t, Shares: make([]domain.Instrument, 0, len(t.Instruments))}
	for _, id := range t.Instruments {
		in, _, err := s.d.Store.Instruments().Get(ctx, id)
		if err != nil {
			in = domain.Instrument{ID: id, Symbol: "#" + strconv.FormatInt(int64(id), 10)}
		}
		out.Shares = append(out.Shares, in)
	}
	return out
}

// Themes lists the current account's themes with their picked shares (view).
func (s *Service) Themes(ctx context.Context, p Principal) ([]ThemeView, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessView)
	if err != nil {
		return nil, err
	}
	ts, err := s.d.Store.Themes().List(ctx, v.ID)
	if err != nil {
		return nil, fmt.Errorf("app.Themes: %w", err)
	}
	out := make([]ThemeView, 0, len(ts))
	for _, t := range ts {
		out = append(out, s.themeView(ctx, t))
	}
	return out, nil
}

// cachePicked makes sure every picked share is in the instrument cache (eligibility is
// checked when the scanner reviews it).
func (s *Service) cachePicked(ctx context.Context, v domain.AccountView, ids []domain.InstrumentID) error {
	var missing []domain.InstrumentID
	for _, id := range ids {
		if _, _, err := s.d.Store.Instruments().Get(ctx, id); err != nil {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if err := s.needBroker(); err != nil {
		return err
	}
	ectx, err := s.etoroCtx(ctx, v)
	if err != nil {
		return err
	}
	ins, err := s.d.Market.Instruments(ectx, missing)
	if err != nil {
		return fmt.Errorf("looking up the picked shares: %w", err)
	}
	now := s.d.Clock.Now().UTC()
	for _, id := range missing {
		i := slices.IndexFunc(ins, func(in domain.Instrument) bool { return in.ID == id })
		if i < 0 {
			return domain.Invalid("instruments", fmt.Sprintf("eToro does not know instrument %d", id))
		}
		if !domain.IsShare(ins[i].Type) || ins[i].Market == "" {
			return domain.Invalid("instruments", ins[i].Symbol+" is not a share on LSE, NYSE/NASDAQ or the ASX")
		}
		if err := s.d.Store.Instruments().Upsert(ctx, ins[i], domain.Eligibility{Instrument: id, Symbol: ins[i].Symbol}, now); err != nil {
			return err
		}
	}
	return nil
}

// SaveTheme creates (ID "") or updates a theme of the current account (trade access).
// parent is the theme to put it under (R68): nil keeps an existing theme's parent (a new one
// goes to the top), "" moves it to the top.
func (s *Service) SaveTheme(ctx context.Context, p Principal, t domain.Theme, parent *string) (ThemeView, error) {
	if parent != nil {
		t.ParentID = *parent
	}
	saved, err := s.saveTheme(ctx, p, t, parent != nil)
	if err != nil {
		return ThemeView{}, err
	}
	return s.themeView(ctx, saved), nil
}

// saveTheme creates or updates t; setParent says whether t.ParentID is meant (else an existing
// theme keeps its parent and a new one goes to the top).
func (s *Service) saveTheme(ctx context.Context, p Principal, t domain.Theme, setParent bool) (domain.Theme, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return domain.Theme{}, err
	}
	if t, err = domain.NormalizeTheme(t); err != nil {
		return domain.Theme{}, err
	}
	if t.LLMProfileID != "" {
		_, ps, err := s.loadLLM(ctx)
		if err != nil {
			return domain.Theme{}, fmt.Errorf("app.SaveTheme: %w", err)
		}
		if !slices.ContainsFunc(ps, func(x domain.LLMProfile) bool { return x.ID == t.LLMProfileID }) {
			return domain.Theme{}, domain.Invalid("llmProfileId", "no such LLM reviewer profile")
		}
	}
	all, err := s.d.Store.Themes().List(ctx, v.ID)
	if err != nil {
		return domain.Theme{}, fmt.Errorf("app.SaveTheme: %w", err)
	}
	var old domain.Theme
	if t.ID != "" {
		i := slices.IndexFunc(all, func(x domain.Theme) bool { return x.ID == t.ID })
		if i < 0 {
			return domain.Theme{}, fmt.Errorf("theme: %w", domain.ErrNotFound)
		}
		old = all[i]
	}
	switch {
	case !setParent && t.ID != "":
		t.ParentID = old.ParentID
	case !setParent:
		t.ParentID = ""
	}
	if err := domain.CheckThemeParent(all, t.ID, t.ParentID); err != nil {
		return domain.Theme{}, err
	}
	if err := s.cachePicked(ctx, v, t.Instruments); err != nil {
		return domain.Theme{}, err
	}
	now := s.d.Clock.Now().UTC()
	t.AccountID, t.UpdatedAt = v.ID, now
	if t.ID == "" {
		t.ID, t.CreatedAt = s.d.Random.ID(), now
		if err := s.d.Store.Themes().Create(ctx, t); err != nil {
			return domain.Theme{}, fmt.Errorf("app.SaveTheme: %w", err)
		}
		s.audit(ctx, p, "theme.create", t.ID, t.Name)
		s.emitFor(ctx, v.ID, p.Username, "theme.created", domain.SeverityInfo, "Theme "+t.Name+" added", "")
		return t, nil
	}
	t.CreatedAt = old.CreatedAt
	if err := s.d.Store.Themes().Update(ctx, t); err != nil {
		return domain.Theme{}, fmt.Errorf("app.SaveTheme: %w", err)
	}
	s.audit(ctx, p, "theme.update", t.ID, t.Name)
	return t, nil
}

// DeleteTheme removes a theme of the current account (trade access).
func (s *Service) DeleteTheme(ctx context.Context, p Principal, id string) error {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return err
	}
	t, err := s.d.Store.Themes().Get(ctx, id)
	if err != nil || t.AccountID != v.ID {
		return fmt.Errorf("theme: %w", domain.ErrNotFound)
	}
	// its sub-themes move up a level (R68): nothing under it is lost
	all, err := s.d.Store.Themes().List(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("app.DeleteTheme: %w", err)
	}
	for _, c := range all {
		if c.ParentID == id {
			c.ParentID, c.UpdatedAt = t.ParentID, s.d.Clock.Now().UTC()
			if err := s.d.Store.Themes().Update(ctx, c); err != nil {
				return fmt.Errorf("app.DeleteTheme: %w", err)
			}
		}
	}
	if err := s.d.Store.Themes().Delete(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteTheme: %w", err)
	}
	s.audit(ctx, p, "theme.delete", id, t.Name)
	return nil
}

// Industries lists eToro's stock industries (view; read with the current account's keys, or
// a Trading 212 practice account's eToro price source).
func (s *Service) Industries(ctx context.Context, p Principal) ([]domain.Industry, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessView)
	if err != nil {
		return nil, err
	}
	if s.d.Research == nil {
		return nil, fmt.Errorf("industries are not available: %w", domain.ErrUnavailable)
	}
	ectx, err := s.etoroCtx(ctx, v)
	if err != nil {
		return nil, err
	}
	inds, err := s.d.Research.Industries(ectx)
	if err != nil {
		return nil, fmt.Errorf("app.Industries: %w", err)
	}
	return inds, nil
}

// etoroCtx is the context for an eToro read on behalf of an account: the account itself, or
// for a Trading 212 practice account its eToro price-source account (R78), as adding a share
// does (checkAndAddT212).
func (s *Service) etoroCtx(ctx context.Context, v domain.AccountView) (context.Context, error) {
	if v.T212Trading() {
		return s.t212PriceCtx(ctx, v.Account)
	}
	return brokerCtx(ctx, v), nil
}
