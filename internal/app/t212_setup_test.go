package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// t212Env is an app with an eToro market-data fake, a Trading 212 practice account (GBP),
// its owner's eToro demo price source with keys, and a fresh Trading 212 catalogue.
type t212Env struct {
	*env
	ctx     context.Context
	market  *fakes.Broker
	sim     *fakes.T212Sim
	owner   Principal
	t212    domain.AccountView // practice, GBP
	etoro   domain.AccountView // the owner's eToro demo (price source)
	t212Rl  domain.AccountView // a real Trading 212 account (never traded)
	etoroRl domain.AccountView // the owner's eToro real account
}

func setKeys(t *testing.T, e *env, a domain.Account) {
	t.Helper()
	k, u := domain.AccountKeyNames(a)
	if err := e.sec.Put(context.Background(), k, "test-only-key"); err != nil {
		t.Fatal(err)
	}
	if err := e.sec.Put(context.Background(), u, "test-only-user"); err != nil {
		t.Fatal(err)
	}
}

var t212Catalogue = []domain.T212Instrument{
	{Ticker: "BARCl_EQ", ShortName: "BARC", Name: "Barclays", Currency: "GBX", Type: "STOCK", ISIN: "GB0031348658", MaxOpenQuantity: 1e12},
	{Ticker: "AAPL_US_EQ", ShortName: "AAPL", Name: "Apple", Currency: "USD", Type: "STOCK", ISIN: "US0378331005", MaxOpenQuantity: 1e12},
	{Ticker: "VODl_EQ", ShortName: "VOD", Name: "Vodafone", Currency: "GBX", Type: "STOCK", ISIN: "GB00BH4HKS39", MaxOpenQuantity: 1e12},
	{Ticker: "VOD2l_EQ", ShortName: "VOD", Name: "Vodafone (2)", Currency: "GBX", Type: "STOCK", ISIN: "GB00BH4HKS40", MaxOpenQuantity: 1e12},
	{Ticker: "TINYl_EQ", ShortName: "TINY", Currency: "GBX", Type: "STOCK", MaxOpenQuantity: 0},
}

func newT212Env(t *testing.T) *t212Env {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	// eToro's instrument data names no currency, as live (R81)
	market := &fakes.Broker{Known: map[domain.InstrumentID]domain.Instrument{
		1: {ID: 1, Symbol: "BARC.L", Name: "Barclays", Type: "Stocks", Market: domain.MarketLSE},
		2: {ID: 2, Symbol: "AAPL", Name: "Apple", Type: "Stocks", Market: domain.MarketNYSE},
		3: {ID: 3, Symbol: "CBA.ASX", Type: "Stocks", Market: domain.MarketASX},
		4: {ID: 4, Symbol: "VOD.L", Type: "Stocks", Market: domain.MarketLSE},
		5: {ID: 5, Symbol: "NONE.L", Type: "Stocks", Market: domain.MarketLSE},
		6: {ID: 6, Symbol: "TINY.L", Type: "Stocks", Market: domain.MarketLSE},
	}, Prices: map[domain.InstrumentID]domain.Quote{1: {Instrument: 1, Bid: 199_000_000, Ask: 200_000_000}}}
	sim := &fakes.T212Sim{Now: e.clock.Now, Currency: "GBP", Cash: 500_000, Catalogue: t212Catalogue}
	e.svc.d.Broker, e.svc.d.Market, e.svc.d.T212, e.svc.d.Calendar = market, market, sim, fixedCalendar{}
	owner := e.user(t, "olga", domain.RoleOperator)
	te := &t212Env{env: e, ctx: ctx, market: market, sim: sim, owner: owner}
	var err error
	mk := func(pl domain.Platform, name string, m domain.TradingMode) domain.AccountView {
		v, err := e.svc.CreateAccountOn(ctx, owner, pl, name, m)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	te.etoro = mk(domain.PlatformEtoro, "A eToro demo", domain.ModeDemo)
	te.t212 = mk(domain.PlatformTrading212, "B Trading 212 practice", domain.ModeDemo)
	te.t212Rl = mk(domain.PlatformTrading212, "C Trading 212 real", domain.ModeReal)
	te.etoroRl = mk(domain.PlatformEtoro, "D eToro real", domain.ModeReal)
	for _, v := range []domain.AccountView{te.etoro, te.t212, te.t212Rl, te.etoroRl} {
		setKeys(t, e, v.Account)
	}
	if _, err = e.svc.RefreshT212Instruments(ctx, owner, te.t212.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetT212PriceSource(ctx, owner, te.t212.ID, te.etoro.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetCurrentAccount(ctx, owner, te.t212.ID); err != nil {
		t.Fatal(err)
	}
	return te
}

func audited(e *env, action string) int {
	n := 0
	for _, a := range e.store.AuditEntries() {
		if a.Action == action {
			n++
		}
	}
	return n
}

func TestT212SetupCatalogue(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	st, err := svc.T212CatalogueStatus(ctx, te.owner, te.t212.ID)
	if err != nil || st.Stale || !st.FetchedAt.Equal(te.clock.Now()) {
		t.Fatalf("status = %+v %v", st, err)
	}
	if audited(te.env, "t212.instruments_refreshed") != 1 {
		t.Fatal("refresh not audited")
	}
	// At most once per 50 s.
	if _, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("second refresh within 50 s: %v", err)
	}
	te.clock.T = te.clock.T.Add(T212CatalogueMinInterval)
	// Unusable tickers are skipped; the first of a repeated ticker wins.
	te.sim.Catalogue = append(slices212(t212Catalogue), domain.T212Instrument{Ticker: ""}, domain.T212Instrument{Ticker: strings.Repeat("x", 65)},
		domain.T212Instrument{Ticker: "BARCl_EQ", ShortName: "OTHER"})
	got, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID)
	if err != nil || got.Count != len(t212Catalogue) {
		t.Fatalf("refresh = %+v %v", got, err)
	}
	if b, _ := te.store.T212Instruments().Get(ctx, "BARCl_EQ"); b.ShortName != "BARC" {
		t.Fatalf("repeated ticker: %+v", b)
	}
	te.clock.T = te.clock.T.Add(time.Minute)
	te.sim.Catalogue = nil
	if _, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("empty catalogue: %v", err)
	}
	te.sim.ReadErr = domain.ErrUnavailable
	if _, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("read error: %v", err)
	}
	te.sim.ReadErr, te.sim.Catalogue = nil, t212Catalogue
	// The loop's refresh uses the practice account with keys.
	if got, err := svc.RefreshT212InstrumentsAuto(ctx); err != nil || got.Count != len(t212Catalogue) {
		t.Fatalf("auto refresh = %+v %v", got, err)
	}
	// Stale after 24 h.
	te.clock.T = te.clock.T.Add(T212CatalogueMaxAge + time.Second)
	if st, _ := svc.T212CatalogueStatus(ctx, te.owner, te.t212.ID); !st.Stale {
		t.Fatal("a day-old catalogue is not stale")
	}
	// Without the adapter.
	svc.d.T212 = nil
	if _, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("no adapter: %v", err)
	}
}

func slices212(in []domain.T212Instrument) []domain.T212Instrument {
	return append([]domain.T212Instrument(nil), in...)
}

func TestT212SetupPriceSource(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	if audited(te.env, "t212.price_source_changed") != 1 {
		t.Fatal("price source not audited")
	}
	if src, err := svc.t212PriceSource(ctx, te.t212.Account); err != nil || src.ID != te.etoro.ID {
		t.Fatalf("price source = %+v %v", src, err)
	}
	other := te.user(t, "otto", domain.RoleOperator)
	otherDemo, err := svc.CreateAccountOn(ctx, other, domain.PlatformEtoro, "Otto demo", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	setKeys(t, te.env, otherDemo.Account)
	noKeys, _ := svc.CreateAccountOn(ctx, te.owner, domain.PlatformEtoro, "E no keys", domain.ModeDemo)
	tests := []struct {
		name string
		src  string
		want error
	}{
		{"an eToro real account", te.etoroRl.ID, domain.ErrInvalid},
		{"another owner's account", otherDemo.ID, domain.ErrInvalid},
		{"a Trading 212 account", te.t212.ID, domain.ErrInvalid},
		{"an account without keys", noKeys.ID, domain.ErrInvalid},
		{"no such account", "nope", domain.ErrInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := svc.SetT212PriceSource(ctx, te.owner, te.t212.ID, tc.src); !errors.Is(err, tc.want) {
				t.Fatalf("SetT212PriceSource = %v", err)
			}
		})
	}
	// An API key, a user without owner access and an eToro target account are refused.
	api := te.owner
	api.Via = ViaAPIKey
	if err := svc.SetT212PriceSource(ctx, api, te.t212.ID, te.etoro.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("API key: %v", err)
	}
	if err := svc.SetT212PriceSource(ctx, other, te.t212.ID, te.etoro.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("not the owner: %v", err)
	}
	if err := svc.SetT212PriceSource(ctx, te.owner, te.etoro.ID, te.etoro.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an eToro account as target: %v", err)
	}
	if err := svc.SetT212PriceSource(ctx, te.owner, te.t212Rl.ID, te.etoro.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("a real Trading 212 account as target: %v", err)
	}
	// Not while the agent runs.
	_ = te.store.Settings().Set(ctx, agentStateKey(te.t212.ID), string(domain.AgentRunning), te.clock.T)
	if err := svc.SetT212PriceSource(ctx, te.owner, te.t212.ID, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("agent running: %v", err)
	}
	_ = te.store.Settings().Set(ctx, agentStateKey(te.t212.ID), string(domain.AgentStopped), te.clock.T)
	// Checked again on every use: a source that lost its keys no longer serves.
	_ = te.sec.Delete(ctx, mustKey(te.etoro.Account))
	if _, err := svc.t212PriceCtx(ctx, te.t212.Account); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("source without keys: %v", err)
	}
	setKeys(t, te.env, te.etoro.Account)
	// Removed: no source.
	if err := svc.SetT212PriceSource(ctx, te.owner, te.t212.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.t212PriceCtx(ctx, te.t212.Account); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("no source: %v", err)
	}
}

func mustKey(a domain.Account) domain.CredentialName {
	k, _ := domain.AccountKeyNames(a)
	return k
}

func TestT212WatchlistAddAndConfirm(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	w, err := svc.AddToWatchlist(ctx, te.owner, 1)
	if err != nil || w.Instrument.Symbol != "BARC.L" || w.Eligibility.RealLong || !strings.Contains(w.Eligibility.Reason, "not confirmed") {
		t.Fatalf("add = %+v %v", w, err)
	}
	m, err := te.store.InstrumentMatches().Get(ctx, te.t212.ID, 1)
	if err != nil || m.Ticker != "BARCl_EQ" || m.ISIN != "GB0031348658" || m.Confirmed() || m.Method != domain.MatchMethodAuto {
		t.Fatalf("match = %+v %v", m, err)
	}
	if _, el, _ := te.store.Instruments().Get(ctx, 1); el.RealLong || !el.CheckedAt.IsZero() {
		t.Fatalf("eToro's eligibility cache was written: %+v", el)
	}
	if items, err := svc.Watchlist(ctx, te.owner); err != nil || len(items) != 1 {
		t.Fatalf("watchlist = %+v %v", items, err)
	}
	if audited(te.env, "watchlist.add") != 1 {
		t.Fatal("add not audited")
	}
	if _, err := svc.AddToWatchlist(ctx, te.owner, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second add: %v", err)
	}
	// Not eligible until confirmed.
	el, _, err := svc.t212Eligibility(ctx, te.t212.Account, w.Instrument, "GBP")
	if err != nil || el.RealLong || !strings.Contains(el.Reason, "not confirmed") {
		t.Fatalf("eligibility before confirm = %+v %v", el, err)
	}
	// Only the owner, in a web session, confirms.
	trader := te.user(t, "tara", domain.RoleOperator)
	if err := svc.ShareAccount(ctx, te.owner, te.t212.ID, "tara", domain.AccessTrade); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCurrentAccount(ctx, trader, te.t212.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmT212Match(ctx, trader, 1); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("trader confirmed: %v", err)
	}
	api := te.owner
	api.Via = ViaAPIKey
	if _, err := svc.ConfirmT212Match(ctx, api, 1); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("API key confirmed: %v", err)
	}
	if _, err := svc.ConfirmT212Match(ctx, te.owner, 2); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("confirm without a match: %v", err)
	}
	got, err := svc.ConfirmT212Match(ctx, te.owner, 1)
	if err != nil || !got.Confirmed() || got.ConfirmedBy != te.owner.UserID {
		t.Fatalf("confirm = %+v %v", got, err)
	}
	if audited(te.env, "t212.match_confirmed") != 1 {
		t.Fatal("confirm not audited")
	}
	el, _, err = svc.t212Eligibility(ctx, te.t212.Account, w.Instrument, "GBP")
	if err != nil || !el.RealLong || el.ShortCFD || !el.CheckedAt.Equal(te.clock.Now()) {
		t.Fatalf("eligibility after confirm = %+v %v", el, err)
	}
	// The trader may add and remove (trade access), not confirm; remove drops the match.
	if err := svc.RemoveFromWatchlist(ctx, trader, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := te.store.InstrumentMatches().Get(ctx, te.t212.ID, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the match survived the removal")
	}
	if el, _, _ := svc.t212Eligibility(ctx, te.t212.Account, w.Instrument, "GBP"); el.RealLong {
		t.Fatal("eligible without a match")
	}
}

func TestT212WatchlistRefusals(t *testing.T) {
	tests := []struct {
		name  string
		id    domain.InstrumentID
		setup func(*t212Env)
		want  error
		why   string
	}{
		{"Sydney share", 3, func(*t212Env) {}, domain.ErrInvalid, "London (LSE) or New York"},
		{"no match", 5, func(*t212Env) {}, domain.ErrInvalid, "no Trading 212 instrument matches"},
		{"ambiguous", 4, func(*t212Env) {}, domain.ErrInvalid, "more than one"},
		{"currency mismatch (GBX share, USD account)", 1, func(te *t212Env) { te.sim.Currency = "USD" }, domain.ErrInvalid, "cannot be traded"},
		{"no position allowed", 6, func(*t212Env) {}, domain.ErrInvalid, "no position"},
		{"unknown to eToro", 99, func(*t212Env) {}, domain.ErrInvalid, "does not know"},
		{"not positive", 0, func(*t212Env) {}, domain.ErrInvalid, "positive"},
		{"stale catalogue", 1, func(te *t212Env) { te.clock.T = te.clock.T.Add(25 * time.Hour) }, domain.ErrUnavailable, "refresh"},
		{"no price source", 1, func(te *t212Env) {
			_ = te.store.Settings().Set(te.ctx, priceSourceKey(te.t212.ID), "", te.clock.T)
		}, domain.ErrUnavailable, "price source"},
		{"Trading 212 down", 1, func(te *t212Env) { te.sim.ReadErr = domain.ErrUnavailable }, domain.ErrUnavailable, ""},
		{"eToro down", 1, func(te *t212Env) { te.market.Err = domain.ErrUnavailable }, domain.ErrUnavailable, ""},
		{"no Trading 212 adapter", 1, func(te *t212Env) { te.svc.d.T212 = nil }, domain.ErrUnavailable, ""},
		{"no eToro adapter", 1, func(te *t212Env) { te.svc.d.Broker = nil }, domain.ErrUnavailable, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			te := newT212Env(t)
			tc.setup(te)
			_, err := te.svc.AddToWatchlist(te.ctx, te.owner, tc.id)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.why) {
				t.Fatalf("AddToWatchlist = %v, want %v (%q)", err, tc.want, tc.why)
			}
			if items, _ := te.store.Watchlist().List(te.ctx, te.t212.ID); len(items) != 0 {
				t.Fatal("a refused share is on the watchlist")
			}
			if l, _ := te.store.InstrumentMatches().List(te.ctx, te.t212.ID); len(l) != 0 {
				t.Fatal("a refused share has a match")
			}
		})
	}
}

func TestT212ConfirmRefusedWhenTheCatalogueChanged(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	if _, err := svc.AddToWatchlist(ctx, te.owner, 1); err != nil {
		t.Fatal(err)
	}
	// Trading 212 now lists BARC with another ISIN: the shown match is no longer what is traded.
	te.clock.T = te.clock.T.Add(time.Minute)
	cat := slices212(t212Catalogue)
	cat[0].ISIN = "GB0000000000"
	te.sim.Catalogue = cat
	if _, err := svc.RefreshT212Instruments(ctx, te.owner, te.t212.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmT212Match(ctx, te.owner, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("confirm after an ISIN change: %v", err)
	}
	// A stale catalogue confirms nothing either.
	te.clock.T = te.clock.T.Add(25 * time.Hour)
	if _, err := svc.ConfirmT212Match(ctx, te.owner, 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("confirm on a stale catalogue: %v", err)
	}
	// A confirmed match whose instrument changes or goes is not eligible.
	m, _ := te.store.InstrumentMatches().Get(ctx, te.t212.ID, 1)
	m.ConfirmedBy, m.ConfirmedAt = te.owner.UserID, te.clock.T
	_ = te.store.InstrumentMatches().Put(ctx, m)
	in := domain.Instrument{ID: 1, Symbol: "BARC.L"}
	if el, _, _ := svc.t212Eligibility(ctx, te.t212.Account, in, "GBP"); el.RealLong || !strings.Contains(el.Reason, "ISIN") {
		t.Fatalf("changed ISIN eligible: %+v", el)
	}
	m.Ticker = "GONEl_EQ"
	_ = te.store.InstrumentMatches().Put(ctx, m)
	if el, _, _ := svc.t212Eligibility(ctx, te.t212.Account, in, "GBP"); el.RealLong || !strings.Contains(el.Reason, "no longer listed") {
		t.Fatalf("delisted eligible: %+v", el)
	}
	te.store.T212Err = errors.New("db down")
	if _, _, err := svc.t212Eligibility(ctx, te.t212.Account, in, "GBP"); err == nil {
		t.Fatal("a store error is not an error")
	}
}

func TestT212RiskLimits(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	// Defaults on a Trading 212 account: no shorts.
	l, err := svc.RiskLimits(ctx, te.owner)
	if err != nil || l.MaxShort != 0 || l.MinOrderValue != 0 || l.T212Fractional {
		t.Fatalf("defaults = %+v %v", l, err)
	}
	good := domain.DefaultRiskLimits
	good.MaxShort, good.TradingBudget, good.MinOrderValue = 0, 200_000, 5_000
	tests := []struct {
		name   string
		change func(*domain.RiskLimits)
		want   error
		field  string
	}{
		{"budget above the Trading 212 equity", func(l *domain.RiskLimits) { l.TradingBudget = 500_001 }, domain.ErrInvalid, "tradingBudgetCents"},
		{"no minimum order value", func(l *domain.RiskLimits) { l.MinOrderValue = 0 }, domain.ErrInvalid, "minOrderValueCents"},
		{"minimum above the budget", func(l *domain.RiskLimits) { l.MinOrderValue = 200_001 }, domain.ErrInvalid, "minOrderValueCents"},
		{"shorts", func(l *domain.RiskLimits) { l.MaxShort = 100 }, domain.ErrInvalid, "maxShortBp"},
		{"fractions while unverified", func(l *domain.RiskLimits) { l.T212Fractional = true }, domain.ErrInvalid, "t212Fractional"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := good
			tc.change(&l)
			_, err := svc.SetRiskLimits(ctx, te.owner, l)
			var ve *domain.ValidationError
			if !errors.Is(err, tc.want) || !errors.As(err, &ve) || ve.Field != tc.field {
				t.Fatalf("SetRiskLimits = %v", err)
			}
		})
	}
	if _, err := svc.SetRiskLimits(ctx, te.owner, good); err != nil {
		t.Fatal(err)
	}
	if l, _ := svc.RiskLimits(ctx, te.owner); l != good {
		t.Fatalf("stored = %+v", l)
	}
	if v, err := svc.RiskLimitsView(ctx, te.owner); err != nil || !v.CanEdit || v.Limits != good {
		t.Fatalf("view = %+v %v", v, err)
	}
	// Trading 212 down: a budget cannot be checked, so it is refused.
	te.sim.ReadErr = domain.ErrUnavailable
	if _, err := svc.SetRiskLimits(ctx, te.owner, good); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("Trading 212 down: %v", err)
	}
	te.sim.ReadErr = nil
	// An eToro account takes no minimum order value or fractional switch.
	if _, err := svc.SetCurrentAccount(ctx, te.owner, te.etoro.ID); err != nil {
		t.Fatal(err)
	}
	e := domain.DefaultRiskLimits
	e.MinOrderValue = 1
	if _, err := svc.SetRiskLimits(ctx, te.owner, e); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("eToro with a minimum order value: %v", err)
	}
}

// TestT212UseCaseMatrix (T212-c): the setup use cases and the agent controls serve a Trading
// 212 practice account; the eToro-only ones still refuse it (ErrViewOnly); a real Trading 212 account is refused by
// all of them.
func TestT212UseCaseMatrix(t *testing.T) {
	te := newT212Env(t)
	ctx, svc := te.ctx, te.svc
	owner := te.owner
	api := owner
	api.Via = ViaAPIKey
	viewer := te.user(t, "vic", domain.RoleViewer)
	trader := te.user(t, "tim", domain.RoleOperator)
	for _, sh := range []struct {
		user   string
		access domain.AccountAccess
	}{{"vic", domain.AccessTrade}, {"tim", domain.AccessTrade}} {
		if err := svc.ShareAccount(ctx, owner, te.t212.ID, sh.user, sh.access); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []Principal{viewer, trader} {
		if _, err := svc.SetCurrentAccount(ctx, p, te.t212.ID); err != nil {
			t.Fatal(err)
		}
	}
	type call func(Principal) error
	calls := map[string]call{
		"RiskLimits":       func(p Principal) error { _, err := svc.RiskLimits(ctx, p); return err },
		"RiskLimitsView":   func(p Principal) error { _, err := svc.RiskLimitsView(ctx, p); return err },
		"SetRiskLimits":    func(p Principal) error { _, err := svc.SetRiskLimits(ctx, p, domain.RiskLimits{}); return err },
		"Watchlist":        func(p Principal) error { _, err := svc.Watchlist(ctx, p); return err },
		"WatchlistQuotes":  func(p Principal) error { _, err := svc.WatchlistQuotes(ctx, p); return err },
		"SearchInstrument": func(p Principal) error { _, err := svc.SearchInstruments(ctx, p, "barc"); return err },
		"AddToWatchlist":   func(p Principal) error { _, err := svc.AddToWatchlist(ctx, p, 1); return err },
		"Remove":           func(p Principal) error { return svc.RemoveFromWatchlist(ctx, p, 77) },
		"Confirm":          func(p Principal) error { _, err := svc.ConfirmT212Match(ctx, p, 77); return err },
		"Refresh":          func(p Principal) error { _, err := svc.RefreshT212Instruments(ctx, p, ""); return err },
		"PriceSource":      func(p Principal) error { return svc.SetT212PriceSource(ctx, p, "", te.etoro.ID) },
		"Status":           func(p Principal) error { _, err := svc.T212CatalogueStatus(ctx, p, ""); return err },
		// D97: the agent's style and the risk presets serve the practice account too.
		"AgentStyle":    func(p Principal) error { _, err := svc.AgentStyle(ctx, p); return err },
		"SetAgentStyle": func(p Principal) error { _, err := svc.SetAgentStyle(ctx, p, "", "bogus"); return err },
		"RiskPresets":   func(p Principal) error { _, err := svc.RiskPresets(ctx, p); return err },
		"ApplyPreset":   func(p Principal) error { _, err := svc.ApplyRiskPreset(ctx, p, domain.PresetLow); return err },
	}
	// Who is let through on the practice account (a later error, e.g. validation or "not
	// found", proves the gate passed): the decisive refusal is ErrForbidden (or ErrViewOnly).
	allowed := map[string]map[string]bool{
		"owner":  {"RiskLimits": true, "RiskLimitsView": true, "SetRiskLimits": true, "Watchlist": true, "WatchlistQuotes": true, "SearchInstrument": true, "AddToWatchlist": true, "Remove": true, "Confirm": true, "Refresh": true, "PriceSource": true, "Status": true, "AgentStyle": true, "SetAgentStyle": true, "RiskPresets": true, "ApplyPreset": true},
		"api":    {"RiskLimits": true, "RiskLimitsView": true, "Watchlist": true, "WatchlistQuotes": true, "SearchInstrument": true, "AddToWatchlist": true, "Remove": true, "Status": true, "AgentStyle": true, "RiskPresets": true},
		"trader": {"RiskLimits": true, "RiskLimitsView": true, "Watchlist": true, "WatchlistQuotes": true, "SearchInstrument": true, "AddToWatchlist": true, "Remove": true, "Status": true, "AgentStyle": true, "RiskPresets": true},
		"viewer": {"RiskLimits": true, "RiskLimitsView": true, "Watchlist": true, "WatchlistQuotes": true, "Status": true, "AgentStyle": true, "RiskPresets": true},
	}
	who := map[string]Principal{"owner": owner, "api": api, "trader": trader, "viewer": viewer}
	for name, p := range who {
		for op, c := range calls {
			err := c(p)
			denied := errors.Is(err, domain.ErrForbidden)
			if allowed[name][op] == denied {
				t.Errorf("%s %s: %v (allowed %v)", name, op, err, allowed[name][op])
			}
		}
	}
	// eToro-only use cases refuse the practice account.
	eToroOnly := map[string]call{
		"Portfolio":      func(p Principal) error { _, err := svc.Portfolio(ctx, p); return err },
		"TestConnection": func(p Principal) error { _, err := svc.TestConnection(ctx, p, te.t212.ID); return err },
	}
	for op, c := range eToroOnly {
		if err := c(owner); !errors.Is(err, domain.ErrViewOnly) {
			t.Errorf("%s on a Trading 212 account: %v", op, err)
		}
	}
	// The agent controls serve the practice account (R45.7): a later refusal (no budget)
	// proves the account gate passed; the real Trading 212 account stays view-only.
	if _, err := svc.StartAgent(ctx, owner, te.t212.ID); err == nil || errors.Is(err, domain.ErrViewOnly) {
		t.Errorf("StartAgent on a Trading 212 practice account: %v", err)
	}
	if _, err := svc.StartAgent(ctx, owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Errorf("StartAgent on a real Trading 212 account: %v", err)
	}
	if _, err := svc.StopAgent(ctx, owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Errorf("StopAgent on a real Trading 212 account: %v", err)
	}
	// A real Trading 212 account is refused by every one of them.
	if _, err := svc.SetCurrentAccount(ctx, owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("SetCurrentAccount(real Trading 212): %v", err)
	}
	if _, err := svc.RefreshT212Instruments(ctx, owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("Refresh(real Trading 212): %v", err)
	}
	if _, err := svc.T212CatalogueStatus(ctx, owner, te.t212Rl.ID); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("Status(real Trading 212): %v", err)
	}
	// D41 g / D97: the style and the presets never serve a real Trading 212 account. It cannot
	// be chosen, and resolved directly it is ErrViewOnly; a stale stored choice of it falls
	// back to the owner's eToro account (currentAccountID keeps only Agentable choices), so
	// nothing is read or written for the real account; a user whose only account is the real
	// Trading 212 one has no account at all for them.
	if _, err := svc.agentAccount(ctx, owner, te.t212Rl.ID, domain.AccessOwner); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("agentAccount(real Trading 212): %v", err)
	}
	_ = te.store.Settings().Set(ctx, currentAccountKey(owner.UserID), te.t212Rl.ID, te.clock.Now())
	if v, err := svc.AgentStyle(ctx, owner); err != nil || v.AccountID != te.etoro.ID {
		t.Fatalf("AgentStyle with a stored real Trading 212 choice = %+v %v", v, err)
	}
	if v, err := svc.SetAgentStyle(ctx, owner, domain.AggressivenessLow, domain.AutonomyFull); err != nil || v.AccountID != te.etoro.ID {
		t.Fatalf("SetAgentStyle with a stored real Trading 212 choice = %+v %v", v, err)
	}
	_, _ = svc.ApplyRiskPreset(ctx, owner, domain.PresetLow) // lands on the eToro fallback, if anywhere
	for _, k := range []string{aggressivenessKey(te.t212Rl.ID), autonomyKey(te.t212Rl.ID), riskLimitsKey(te.t212Rl.ID)} {
		if _, err := te.store.Settings().Get(ctx, k); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s was written: %v", k, err)
		}
	}
	solo := te.user(t, "sol", domain.RoleOperator)
	rl, err := svc.CreateAccountOn(ctx, solo, domain.PlatformTrading212, "Solo real", domain.ModeReal)
	if err != nil {
		t.Fatal(err)
	}
	_ = te.store.Settings().Set(ctx, currentAccountKey(solo.UserID), rl.ID, te.clock.Now())
	for op, c := range map[string]call{
		"AgentStyle":    func(p Principal) error { _, err := svc.AgentStyle(ctx, p); return err },
		"SetAgentStyle": func(p Principal) error { _, err := svc.SetAgentStyle(ctx, p, "", domain.AutonomyFull); return err },
		"RiskPresets":   func(p Principal) error { _, err := svc.RiskPresets(ctx, p); return err },
		"ApplyPreset":   func(p Principal) error { _, err := svc.ApplyRiskPreset(ctx, p, domain.PresetLow); return err },
	} {
		if err := c(solo); !errors.Is(err, domain.ErrNoAccount) {
			t.Errorf("%s for a user with only a real Trading 212 account: %v", op, err)
		}
	}
	if _, err := svc.SetCurrentAccount(ctx, owner, te.etoro.ID); err != nil {
		t.Fatal(err)
	}
	// An eToro account is not a Trading 212 account for the setup.
	if _, err := svc.RefreshT212Instruments(ctx, owner, te.etoro.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Refresh(eToro): %v", err)
	}
}

// TestCurrentAccountPrefersEToro: without a stored choice the current account is an eToro
// one, even when a Trading 212 practice account sorts first, and a user with only a practice
// account still has "no eToro account" (nothing changes for anyone who never chose a Trading
// 212 account); a chosen practice account holds.
func TestCurrentAccountPrefersEToro(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.CreateAccountOn(ctx, e.admin, domain.PlatformTrading212, "A practice", domain.ModeDemo); err != nil {
		t.Fatal(err)
	}
	et, err := e.svc.CreateAccountOn(ctx, e.admin, domain.PlatformEtoro, "Z eToro", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := e.svc.CurrentAccount(ctx, e.admin); err != nil || v.ID != et.ID {
		t.Fatalf("current = %+v %v", v, err)
	}
	// With only a practice account and no choice: no current account, as before.
	e2 := newEnv(t)
	pr, _ := e2.svc.CreateAccountOn(ctx, e2.admin, domain.PlatformTrading212, "Practice", domain.ModeDemo)
	if _, err := e2.svc.RiskLimits(ctx, e2.admin); !errors.Is(err, domain.ErrNoAccount) {
		t.Fatalf("limits without a chosen account: %v", err)
	}
	// Chosen, it is the current one for the use cases that serve it.
	if _, err := e2.svc.SetCurrentAccount(ctx, e2.admin, pr.ID); err != nil {
		t.Fatal(err)
	}
	if id := e2.svc.currentAccountID(ctx, e2.admin, mustAccounts(t, e2)); id != pr.ID {
		t.Fatalf("current id = %q", id)
	}
	if _, err := e2.svc.RiskLimits(ctx, e2.admin); err != nil {
		t.Fatalf("limits of the chosen practice account: %v", err)
	}
	// A stored choice that is no longer allowed falls back to eToro (none here).
	_ = e2.store.Settings().Set(ctx, currentAccountKey(e2.admin.UserID), "gone", e2.clock.T)
	if id := e2.svc.currentAccountID(ctx, e2.admin, mustAccounts(t, e2)); id != "" {
		t.Fatalf("current id after a stale choice = %q", id)
	}
}

func mustAccounts(t *testing.T, e *env) []domain.AccountView {
	t.Helper()
	vs, err := e.svc.Accounts(context.Background(), e.admin)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

// R76 (owner, 2026-12-02): with a Trading 212 practice account as the current account the
// status names it (the banner and every page need it; it was refused as view-only, so the
// real banner said "state unknown" and Risk limits stayed empty), and its reviews list reads.
// A real Trading 212 account stays view-only.
func TestStatusWithT212PracticeCurrent(t *testing.T) {
	te := newT212Env(t)
	st, err := te.svc.Status(te.ctx, te.owner)
	if err != nil || st.Account == nil || st.Account.ID != te.t212.ID || st.Mode != domain.ModeDemo || st.RealArmedUnknown {
		t.Fatalf("status %+v %v", st, err)
	}
	if _, _, err := te.svc.Reviews(te.ctx, te.owner, 0); err != nil {
		t.Fatalf("reviews: %v", err)
	}
	if _, err := te.svc.RiskLimitsView(te.ctx, te.owner); err != nil {
		t.Fatalf("risk limits: %v", err)
	}
	if _, err := te.svc.agentAccount(te.ctx, te.owner, te.t212Rl.ID, domain.AccessView); !errors.Is(err, domain.ErrViewOnly) {
		t.Fatalf("real Trading 212 account not view-only: %v", err)
	}
}

// R78: the watchlist and themes of an eToro account are copied into a Trading 212 practice
// account through the import path: every share takes the Trading 212 match (an ASX share is
// refused and reported), themes and their parents are created, theme lookups go through the
// eToro price source, and a second copy changes nothing.
func TestCopyWatchlistBetweenPlatforms(t *testing.T) {
	te := newT212Env(t)
	ctx, svc, st := te.ctx, te.svc, te.store
	now := te.clock.T
	for _, id := range []domain.InstrumentID{1, 3} {
		in := te.market.Known[id]
		if err := st.Instruments().Upsert(ctx, in, domain.Eligibility{Instrument: id, Symbol: in.Symbol, RealLong: true, CheckedAt: now}, now); err != nil {
			t.Fatal(err)
		}
		if err := st.Watchlist().Add(ctx, te.etoro.ID, id, "olga", now); err != nil {
			t.Fatal(err)
		}
	}
	for _, th := range []domain.Theme{
		{ID: "th-uk", AccountID: te.etoro.ID, Name: "UK", Keywords: []string{"london"}, Enabled: true, CreatedAt: now, UpdatedAt: now},
		{ID: "th-banks", AccountID: te.etoro.ID, Name: "Banks", Enabled: true, ParentID: "th-uk", Instruments: []domain.InstrumentID{1}, CreatedAt: now, UpdatedAt: now},
		{ID: "th-tel", AccountID: te.etoro.ID, Name: "Telecoms", Enabled: true, Instruments: []domain.InstrumentID{4}, CreatedAt: now, UpdatedAt: now}, // VOD.L: not cached yet
	} {
		if err := st.Themes().Create(ctx, th); err != nil {
			t.Fatal(err)
		}
	}
	res := copyAndWait(t, te, te.etoro.ID)
	if !slices.Contains(res.Added, "BARC.L") || len(res.Skipped) != 1 || res.Skipped[0].Name != "CBA.ASX" || len(res.ThemesCreated) != 3 {
		t.Fatalf("first copy %+v", res)
	}
	ts, _ := st.Themes().List(ctx, te.t212.ID)
	byName := map[string]domain.Theme{}
	for _, x := range ts {
		byName[x.Name] = x
	}
	if byName["Banks"].ParentID != byName["UK"].ID || !slices.Equal(byName["Telecoms"].Instruments, []domain.InstrumentID{4}) {
		t.Fatalf("themes on the Trading 212 account %+v", ts)
	}
	if _, _, err := st.Instruments().Get(ctx, 4); err != nil {
		t.Fatalf("VOD.L not looked up through the eToro price source: %v", err)
	}
	if n := audited(te.env, "watchlist.copy"); n != 1 {
		t.Fatalf("audited %d", n)
	}
	res = copyAndWait(t, te, te.etoro.ID)
	if len(res.Added) != 0 || len(res.ThemesCreated) != 0 || len(res.ThemesUpdated) != 0 {
		t.Fatalf("second copy %+v", res)
	}
	// the copy back to eToro and the themes page work on the practice account too
	if vs, err := svc.Themes(ctx, te.owner); err != nil || len(vs) != 3 {
		t.Fatalf("themes view %d %v", len(vs), err)
	}
	if _, err := svc.CopyWatchlist(ctx, te.owner, te.t212.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("copy into itself: %v", err)
	}
	if _, err := svc.CopyWatchlist(ctx, te.owner, "no-such-account"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown source: %v", err)
	}
	api := te.owner
	api.Via = ViaAPIKey
	if _, err := svc.CopyWatchlist(ctx, api, te.etoro.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("API key: %v", err)
	}
	if _, err := svc.SetCurrentAccount(ctx, te.owner, te.t212Rl.ID); err == nil {
		if _, err := svc.CopyWatchlist(ctx, te.owner, te.etoro.ID); !errors.Is(err, domain.ErrViewOnly) {
			t.Fatalf("real Trading 212 target: %v", err)
		}
	}
}

// copyAndWait starts a copy into the current account, waits for the background job and
// returns what it merged.
func copyAndWait(t *testing.T, te *t212Env, from string) ImportResult {
	t.Helper()
	job, err := te.svc.CopyWatchlist(te.ctx, te.owner, from)
	if err != nil || job.State != CopyRunning {
		t.Fatalf("copy %+v %v", job, err)
	}
	te.svc.waitCopy(job.ID)
	js, _ := te.svc.CopyJobs(te.ctx, te.owner)
	if len(js) == 0 || js[0].ID != job.ID || js[0].State != CopyDone || js[0].Checked != js[0].Shares {
		t.Fatalf("job %+v", js)
	}
	return js[0].Result
}

// R80: the copy runs in the background, so a request that ends (the user leaves the page, a
// server timeout) does not stop it; one copy per account at a time; a failure is reported in
// the job and as an event.
func TestCopyWatchlistInBackground(t *testing.T) {
	te := newT212Env(t)
	ctx, cancel := context.WithCancel(te.ctx)
	now := te.clock.T
	in := te.market.Known[1]
	_ = te.store.Instruments().Upsert(te.ctx, in, domain.Eligibility{Instrument: 1, Symbol: in.Symbol, RealLong: true, CheckedAt: now}, now)
	_ = te.store.Watchlist().Add(te.ctx, te.etoro.ID, 1, "olga", now)
	// hold the first copy at its first eToro lookup, so a second can be tried while it runs
	gate := make(chan struct{})
	te.market.Hook = func() { <-gate }
	job, err := te.svc.CopyWatchlist(ctx, te.owner, te.etoro.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancel() // the request ends: the copy goes on
	if _, err := te.svc.CopyWatchlist(te.ctx, te.owner, te.etoro.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second copy at the same time: %v", err)
	}
	close(gate)
	te.svc.waitCopy(job.ID)
	js, _ := te.svc.CopyJobs(te.ctx, te.owner)
	if js[0].State != CopyDone || !slices.Contains(js[0].Result.Added, "BARC.L") || js[0].FromName != te.etoro.Name {
		t.Fatalf("job after the request ended %+v", js[0])
	}
	if n := audited(te.env, "watchlist.copy"); n != 1 {
		t.Fatalf("audited %d", n)
	}
	// a failure: Trading 212 down when the shares are checked
	te.market.Hook = nil
	vod := te.market.Known[4]
	if err := te.store.Instruments().Upsert(te.ctx, vod, domain.Eligibility{Instrument: 4, Symbol: vod.Symbol, RealLong: true, CheckedAt: now}, now); err != nil {
		t.Fatal(err)
	}
	if err := te.store.Watchlist().Add(te.ctx, te.etoro.ID, 4, "olga", now); err != nil {
		t.Fatal(err)
	}
	te.market.Err = errors.New("boom")
	job, err = te.svc.CopyWatchlist(te.ctx, te.owner, te.etoro.ID)
	if err != nil {
		t.Fatal(err)
	}
	te.svc.waitCopy(job.ID)
	js, _ = te.svc.CopyJobs(te.ctx, te.owner)
	if js[0].State != CopyFailed || !strings.Contains(js[0].Error, "copied so far stays") {
		t.Fatalf("failed job %+v", js[0])
	}
	es, _ := te.store.Events().List(te.ctx, []string{te.t212.ID}, 20)
	if !slices.ContainsFunc(es, func(e domain.Event) bool { return e.Kind == "watchlist.copy_failed" }) {
		t.Fatal("no failure event")
	}
}
