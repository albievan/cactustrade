package app

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// btcSearchJSON is eToro's answer to a search for BTC on the demo account (2026-12-05, read
// only), copied from internal/adapters/etoro/testdata/recorded/probe-2026-12-05/btc_search.json
// (the app package reads no files).
//
//go:embed testdata/probe-2026-12-05-btc_search.json
var btcSearchJSON []byte

// recordedBTCSearch is btcSearchJSON mapped to instruments as the eToro adapter maps a search
// hit: a share gets its symbol's market, a coin CRYPTO, a pair and every other type none
// (domain.MarketFor).
func recordedBTCSearch(t *testing.T) []domain.Instrument {
	t.Helper()
	var doc struct {
		Results []struct {
			InstrumentID int64  `json:"instrumentId"`
			DisplayName  string `json:"displayName"`
			Type         string `json:"type"`
			Symbol       string `json:"symbol"`
			ExchangeID   int64  `json:"exchangeId"`
		} `json:"results"`
	}
	if err := json.Unmarshal(btcSearchJSON, &doc); err != nil {
		t.Fatal(err)
	}
	out := make([]domain.Instrument, 0, len(doc.Results))
	for _, w := range doc.Results {
		in := domain.Instrument{ID: domain.InstrumentID(w.InstrumentID), Symbol: w.Symbol, Name: w.DisplayName, Type: w.Type, ExchangeID: w.ExchangeID}
		if domain.IsShare(w.Type) || domain.AssetClassOf(w.Type, w.ExchangeID).Crypto() {
			in.Market, _ = domain.MarketFor(w.Type, w.ExchangeID, w.Symbol, w.DisplayName)
		}
		out = append(out, in)
	}
	if len(out) != 20 {
		t.Fatalf("recorded search: %d hits", len(out))
	}
	return out
}

// Instruments of the recorded search used below.
const (
	recBTC    domain.InstrumentID = 100000
	recBCH    domain.InstrumentID = 100002
	recIBIT   domain.InstrumentID = 1367
	recCrypto domain.InstrumentID = 624
	recBTCEUR domain.InstrumentID = 100109
	recABTC   domain.InstrumentID = 14384
)

// cryptoBrokerEnv is withBroker with every instrument of the recorded search known to eToro:
// BTC eligible as the coin itself (stop 10 %–100 %), BCH not, ABTC eligible as a share.
func cryptoBrokerEnv(t *testing.T) (*env, string) {
	e, _, acct := cryptoBrokerEnvB(t)
	return e, acct
}

// cryptoBrokerEnvB is cryptoBrokerEnv with its fake broker.
func cryptoBrokerEnvB(t *testing.T) (*env, *fakes.Broker, string) {
	t.Helper()
	e, b := withBroker(t)
	for _, in := range recordedBTCSearch(t) {
		b.Known[in.ID] = in
	}
	b.Eligible[recBTC] = domain.Eligibility{Instrument: recBTC, Symbol: "BTC", RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}}
	b.Eligible[recBCH] = domain.Eligibility{Instrument: recBCH, Symbol: "BCH", Reason: "not offered as the coin itself at leverage 1"}
	b.Eligible[recABTC] = domain.Eligibility{Instrument: recABTC, Symbol: "ABTC", RealLong: true}
	b.Eligible[recIBIT] = domain.Eligibility{Instrument: recIBIT, Symbol: "IBIT", RealLong: true}
	acct, err := e.svc.CurrentAccount(context.Background(), e.admin)
	if err != nil {
		t.Fatal(err)
	}
	return e, b, acct.ID
}

func TestAddToCryptoWatchlist(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		id   domain.InstrumentID
		// setup returns the caller and the account ("" = the admin and the current account).
		setup func(t *testing.T, e *env, acct string) (Principal, string)
		want  error
		text  string // in the error
	}{
		{name: "BTC, a coin eligible as itself: added", id: recBTC},
		{name: "IBIT, an ETF", id: recIBIT, want: domain.ErrInvalid, text: "only crypto coins"},
		{name: "ABTC, a share", id: recABTC, want: domain.ErrInvalid, text: "only crypto coins"},
		{name: "BTCEUR, a pair", id: recBTCEUR, want: domain.ErrInvalid, text: "is a pair"},
		{name: "Crypto10, an index", id: recCrypto, want: domain.ErrInvalid, text: "only crypto coins"},
		{name: "BCH, a coin not eligible as itself", id: recBCH, want: domain.ErrInvalid, text: "not tradable as the coin itself"},
		{name: "an instrument eToro does not know", id: 999_999, want: domain.ErrInvalid, text: "does not know"},
		{name: "no instrument id", id: 0, want: domain.ErrInvalid, text: "positive"},
		{name: "already on the list", id: recBTC, setup: func(t *testing.T, e *env, acct string) (Principal, string) {
			if _, err := e.svc.AddToCryptoWatchlist(ctx, e.admin, acct, recBTC); err != nil {
				t.Fatal(err)
			}
			return Principal{}, ""
		}, want: domain.ErrConflict, text: "already on the crypto watchlist"},
		{name: "an operator with trade access", id: recBTC, setup: func(t *testing.T, e *env, acct string) (Principal, string) {
			op := e.user(t, "otto", domain.RoleOperator)
			if err := e.svc.ShareAccount(ctx, e.admin, acct, "otto", domain.AccessTrade); err != nil {
				t.Fatal(err)
			}
			return op, acct
		}},
		{name: "view access only", id: recBTC, setup: func(t *testing.T, e *env, acct string) (Principal, string) {
			op := e.user(t, "otto", domain.RoleOperator)
			if err := e.svc.ShareAccount(ctx, e.admin, acct, "otto", domain.AccessView); err != nil {
				t.Fatal(err)
			}
			return op, acct
		}, want: domain.ErrForbidden},
		{name: "an account the caller cannot see", id: recBTC, setup: func(t *testing.T, e *env, acct string) (Principal, string) {
			return e.user(t, "vera", domain.RoleOperator), acct
		}, want: domain.ErrNotFound},
		{name: "a Trading 212 account", id: recBTC, setup: func(t *testing.T, e *env, _ string) (Principal, string) {
			v, err := e.svc.CreateAccountOn(ctx, e.admin, domain.PlatformTrading212, "T212", domain.ModeDemo)
			if err != nil {
				t.Fatal(err)
			}
			return Principal{}, v.ID
		}, want: domain.ErrInvalid, text: "eToro only"},
		{name: "no eToro client", id: recBTC, setup: func(_ *testing.T, e *env, _ string) (Principal, string) {
			e.svc.d.Broker, e.svc.d.Market = nil, nil
			return Principal{}, ""
		}, want: domain.ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, acct := cryptoBrokerEnv(t)
			p, target := e.admin, ""
			if tt.setup != nil {
				if q, a := tt.setup(t, e, acct); q.Username != "" || a != "" {
					if q.Username != "" {
						p = q
					}
					target = a
				}
			}
			w, err := e.svc.AddToCryptoWatchlist(ctx, p, target, tt.id)
			if tt.want != nil {
				if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.text) {
					t.Fatalf("err = %v, want %v with %q", err, tt.want, tt.text)
				}
				if !errors.Is(tt.want, domain.ErrConflict) {
					if items, _ := e.store.CryptoWatchlist().List(ctx, acct); len(items) != 0 {
						t.Fatalf("refused but listed: %+v", items)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if w.Instrument.ID != recBTC || w.Instrument.Market != domain.MarketCrypto || !w.Eligibility.RealLong || w.AddedBy != p.Username {
				t.Fatalf("item = %+v", w)
			}
			items, err := e.svc.CryptoWatchlist(ctx, e.admin, acct)
			if err != nil || len(items) != 1 || items[0].Instrument.Symbol != "BTC" || items[0].Eligibility.LongStop != (domain.StopRange{Min: 1_000, Max: 10_000}) {
				t.Fatalf("crypto watchlist = %+v %v", items, err)
			}
			if shares, _ := e.store.Watchlist().List(ctx, acct); len(shares) != 0 {
				t.Fatalf("a coin reached the share watchlist: %+v", shares)
			}
			in, _, err := e.store.Instruments().Get(ctx, recBTC)
			if err != nil || in.Market != domain.MarketCrypto {
				t.Fatalf("cached = %+v %v", in, err)
			}
			if !slices.ContainsFunc(e.store.AuditEntries(), func(a domain.AuditEntry) bool {
				return a.Action == "crypto_watchlist.add" && a.Details == "BTC"
			}) {
				t.Fatal("not audited")
			}
			if evs, _ := e.store.Events().List(ctx, []string{acct}, 1); len(evs) != 1 || evs[0].Kind != "crypto_watchlist.added" {
				t.Fatalf("event = %+v", evs)
			}
		})
	}
}

// A refused coin's eligibility is cached all the same (the UI can show why).
func TestAddToCryptoWatchlistCachesRefusal(t *testing.T) {
	ctx := context.Background()
	e, _ := cryptoBrokerEnv(t)
	if _, err := e.svc.AddToCryptoWatchlist(ctx, e.admin, "", recBCH); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
	if _, el, err := e.store.Instruments().Get(ctx, recBCH); err != nil || el.RealLong || el.Reason == "" {
		t.Fatalf("cached = %+v %v", el, err)
	}
}

// TestSearchCryptoFiltersRecorded: the recorded BTC search returns coins only (BTC, BCH): no
// pair, ETF, ETP, index or share, and only the text as typed is searched.
func TestSearchCryptoFiltersRecorded(t *testing.T) {
	ctx := context.Background()
	e, b, acct := cryptoBrokerEnvB(t)
	b.SearchFor = map[string][]domain.Instrument{"BTC": recordedBTCSearch(t)}
	got, err := e.svc.SearchCrypto(ctx, e.admin, acct, "  BTC ")
	if err != nil {
		t.Fatal(err)
	}
	var syms []string
	for _, in := range got {
		if in.Market != domain.MarketCrypto {
			t.Fatalf("%s: market %q", in.Symbol, in.Market)
		}
		syms = append(syms, in.Symbol)
	}
	if strings.Join(syms, ",") != "BTC,BCH" || !slices.Equal(b.Searches, []string{"BTC"}) {
		t.Fatalf("coins = %v after searches %q", syms, b.Searches)
	}
	for _, tt := range []struct {
		name  string
		p     func() Principal
		acct  string
		query string
		want  error
	}{
		{"empty query", func() Principal { return e.admin }, acct, "  ", domain.ErrInvalid},
		{"query too long", func() Principal { return e.admin }, acct, strings.Repeat("b", 101), domain.ErrInvalid},
		{"an account the caller cannot see", func() Principal { return e.user(t, "vera", domain.RoleOperator) }, acct, "BTC", domain.ErrNotFound},
	} {
		if _, err := e.svc.SearchCrypto(ctx, tt.p(), tt.acct, tt.query); !errors.Is(err, tt.want) {
			t.Fatalf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
	b.SearchErr = map[string]error{"ETH": domain.ErrUnavailable}
	if _, err := e.svc.SearchCrypto(ctx, e.admin, acct, "ETH"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("search failure = %v", err)
	}
	v, err := e.svc.CreateAccountOn(ctx, e.admin, domain.PlatformTrading212, "T212", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SearchCrypto(ctx, e.admin, v.ID, "BTC"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Trading 212 = %v", err)
	}
	e.svc.d.Broker, e.svc.d.Market = nil, nil
	if _, err := e.svc.SearchCrypto(ctx, e.admin, acct, "BTC"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("no eToro client = %v", err)
	}
}

// TestShareWatchlistStillRefusesBTC: a coin, even one eligible as itself and with its CRYPTO
// market, never reaches the share watchlist (domain.IsShare is unchanged): not by hand, not
// through research; and the share search lists shares on their markets first.
func TestShareWatchlistStillRefusesBTC(t *testing.T) {
	ctx := context.Background()
	e, b, acct := cryptoBrokerEnvB(t)
	if _, err := e.svc.AddToWatchlist(ctx, e.admin, recBTC); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("BTC on the share watchlist = %v", err)
	}
	if items, _ := e.store.Watchlist().List(ctx, acct); len(items) != 0 {
		t.Fatalf("share watchlist = %+v", items)
	}
	v, err := e.svc.CurrentAccount(ctx, e.admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, why := e.svc.pickListing(ctx, ctx, v, domain.ResearchPick{Symbol: "BTC", Exchange: "NASDAQ"}); !strings.Contains(why, "no share BTC") {
		t.Fatalf("research picked a coin: %q", why)
	}
	rec := recordedBTCSearch(t)
	b.SearchFor = map[string][]domain.Instrument{"BTC": rec, "BTC.L": {}, "BTC.ASX": {}}
	got, err := e.svc.SearchInstruments(ctx, e.admin, "BTC")
	if err != nil {
		t.Fatal(err)
	}
	firstOff := slices.IndexFunc(got, func(in domain.Instrument) bool { return !slices.Contains(domain.Markets, in.Market) })
	if firstOff < 0 || slices.ContainsFunc(got[firstOff:], func(in domain.Instrument) bool { return slices.Contains(domain.Markets, in.Market) }) ||
		got[0].Symbol != "ABTC" {
		t.Fatalf("share search order = %+v", got)
	}
	// and the crypto watchlist refuses that share
	if _, err := e.svc.AddToCryptoWatchlist(ctx, e.admin, acct, recABTC); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("ABTC on the crypto watchlist = %v", err)
	}
}

func TestRemoveFromCryptoWatchlist(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoCoin(t)
	ae.coin(t, instETH, "ETH", "Ethereum")
	for _, id := range []domain.InstrumentID{instBTC, instETH} {
		if err := ae.store.CryptoWatchlist().Add(ae.ctx, ae.a.ID, id, "test", ae.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	ae.openAsset(t, instBTC, domain.AssetCrypto)
	list := func() []string {
		t.Helper()
		items, err := ae.svc.CryptoWatchlist(ae.ctx, ae.admin, ae.a.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range items {
			out = append(out, w.Instrument.Symbol)
		}
		return out
	}
	// in use: cactusTrade holds a position in it (the share watchlist's rule, R69)
	err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.admin, ae.a.ID, instBTC)
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "BTC is in use") || !strings.Contains(err.Error(), "1 open position") {
		t.Fatalf("in use = %v", err)
	}
	// a viewer may not; a stranger does not see the account
	vi := ae.shared(t, "vi", domain.RoleOperator, domain.AccessView)
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, vi, ae.a.ID, instETH); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("view access = %v", err)
	}
	if items, err := ae.svc.CryptoWatchlist(ae.ctx, vi, ae.a.ID); err != nil || len(items) != 2 {
		t.Fatalf("a viewer's list = %+v %v", items, err)
	}
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.user(t, "stranger", domain.RoleOperator), ae.a.ID, instETH); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}
	// not in use: removed, audited, announced
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.admin, ae.a.ID, instETH); err != nil {
		t.Fatal(err)
	}
	if got := list(); !slices.Equal(got, []string{"BTC"}) {
		t.Fatalf("list = %v", got)
	}
	if !ae.audited("crypto_watchlist.remove") || !slices.Contains(ae.eventKinds(t), "crypto_watchlist.removed") {
		t.Fatal("removal not audited or announced")
	}
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.admin, ae.a.ID, instETH); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("not on the list = %v", err)
	}
	// what cannot be read counts as in use
	ae.svc.d.Store = failingOrders{ae.svc.d.Store}
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.admin, ae.a.ID, instBTC); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("unreadable = %v", err)
	}
	v, err := ae.svc.CreateAccountOn(ae.ctx, ae.admin, domain.PlatformTrading212, "T212", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.svc.RemoveFromCryptoWatchlist(ae.ctx, ae.admin, v.ID, instBTC); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Trading 212 = %v", err)
	}
	if _, err := ae.svc.CryptoWatchlist(ae.ctx, ae.admin, v.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Trading 212 list = %v", err)
	}
}

// TestAskCryptoFilters: a crypto question asks the research LLM for coins only, and of what it
// names only a coin eToro lists as one is kept: a share, a pair, an ETF and an unknown symbol
// are refused with why. Nothing is added and no order is sent; the question shares the
// account's limits with the share watchlist's questions, and is listed apart from them.
func TestAskCryptoFilters(t *testing.T) {
	ctx := context.Background()
	re := newResearchEnv(t)
	for _, in := range recordedBTCSearch(t) {
		re.b.Known[in.ID] = in
	}
	re.r.picks = []domain.ResearchPick{
		pick("BTC", "CRYPTO", "Bitcoin", ""),
		pick("NVDA", "NASDAQ", "NVIDIA Corporation", ""), // a share's exchange
		pick("BTCEUR", "CRYPTO", "Bitcoin/Euro", ""),     // a pair on eToro
		pick("IBIT", "CRYPTO", "iShares Bitcoin Trust", ""),
		pick("DOGE", "CRYPTO", "Dogecoin", ""), // eToro lists none here
	}
	j, err := re.svc.AskCrypto(ctx, re.admin, re.acct.ID, " the top 5 coins ")
	if err != nil || j.State != AskRunning || j.Question != "the top 5 coins" {
		t.Fatalf("job = %+v %v", j, err)
	}
	re.svc.waitAsk(j.ID)
	js, err := re.svc.CryptoAskJobs(ctx, re.admin, re.acct.ID)
	if err != nil || len(js) != 1 || js[0].ID != j.ID || js[0].State != AskDone {
		t.Fatalf("crypto jobs = %+v %v", js, err)
	}
	if shareJobs, _ := re.svc.AskJobs(ctx, re.admin); len(shareJobs) != 0 {
		t.Fatalf("a crypto question in the share watchlist's questions: %+v", shareJobs)
	}
	got := re.r.gotReq
	if !got.Crypto || !slices.Equal(got.Exchanges, []string{domain.CryptoResearchExchange}) || got.Max != 5 || got.Question != "the top 5 coins" {
		t.Fatalf("request = %+v", got)
	}
	a := js[0].Answer
	if len(a.Shares) != 1 || a.Shares[0].Instrument.ID != recBTC || a.Shares[0].Instrument.Market != domain.MarketCrypto {
		t.Fatalf("coins = %+v", a.Shares)
	}
	why := map[string]string{}
	for _, r := range a.Refused {
		why[r.Symbol] = r.Reason
	}
	if len(why) != 4 || !strings.Contains(why["NVDA"], "CRYPTO") || !strings.Contains(why["BTCEUR"], "is a pair") ||
		!strings.Contains(why["IBIT"], "not a coin") || why["DOGE"] != "eToro lists no coin DOGE" {
		t.Fatalf("refused = %+v", why)
	}
	if items, _ := re.store.CryptoWatchlist().List(ctx, re.acct.ID); len(items) != 0 || len(re.watch(t)) != 1 || re.sim.Opens != 0 {
		t.Fatal("a crypto question added something or sent an order")
	}
	evs, _ := re.store.Events().List(ctx, []string{re.acct.ID}, 1)
	if len(evs) != 1 || evs[0].Kind != "ask.crypto_done" || !strings.Contains(evs[0].Title, "Answer ready: 1 coin for") ||
		!strings.Contains(evs[0].Detail, "BTC. Open the Crypto watchlist") {
		t.Fatalf("event = %+v", evs)
	}
	// the account's question limits are shared: no share question straight after
	if _, err := re.svc.AskInstruments(ctx, re.admin, "electric car makers"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a share question straight after a crypto one = %v", err)
	}
	// more coins than asked for, and a failure
	re.clock.T = re.clock.T.Add(questionGap)
	re.r.picks = []domain.ResearchPick{pick("BTC", "CRYPTO", "Bitcoin", ""), pick("ETH", "CRYPTO", "Ethereum", "")}
	j, err = re.svc.AskCrypto(ctx, re.admin, "", "the 1 biggest coin")
	if err != nil {
		t.Fatal(err)
	}
	re.svc.waitAsk(j.ID)
	js, _ = re.svc.CryptoAskJobs(ctx, re.admin, "")
	if a := js[0].Answer; len(a.Shares) != 1 || len(a.Refused) != 1 || a.Refused[0].Reason != "more coins than asked for" {
		t.Fatalf("over the count = %+v", a)
	}
	re.clock.T = re.clock.T.Add(questionGap)
	re.r.err = errors.New("provider down")
	j, err = re.svc.AskCrypto(ctx, re.admin, "", "privacy coins")
	if err != nil {
		t.Fatal(err)
	}
	re.svc.waitAsk(j.ID)
	if evs, _ := re.store.Events().List(ctx, []string{re.acct.ID}, 1); evs[0].Kind != "ask.crypto_failed" || !strings.Contains(evs[0].Detail, "provider down") {
		t.Fatalf("failure event = %+v", evs)
	}

	// refused before the LLM is asked
	calls := re.r.calls
	v, err := re.svc.CreateAccountOn(ctx, re.admin, domain.PlatformTrading212, "T212", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	re.clock.T = re.clock.T.Add(questionGap)
	if _, err := re.svc.AskCrypto(ctx, re.admin, v.ID, "privacy coins"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Trading 212 = %v", err)
	}
	if _, err := re.svc.CryptoAskJobs(ctx, re.admin, v.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("Trading 212 jobs = %v", err)
	}
	op := re.user(t, "otto", domain.RoleOperator)
	if err := re.svc.ShareAccount(ctx, re.admin, re.acct.ID, "otto", domain.AccessView); err != nil {
		t.Fatal(err)
	}
	if _, err := re.svc.AskCrypto(ctx, op, re.acct.ID, "privacy coins"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("view access = %v", err)
	}
	if _, err := re.svc.AskCrypto(ctx, re.admin, "", "ab"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("too short = %v", err)
	}
	if re.r.calls != calls {
		t.Fatal("the LLM was asked")
	}
}
