package etoro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// Special route statuses of fakeEtoro.
const (
	dropConnection = -1 // close the connection without answering
	stall          = -2 // never answer (the client's timeout fires)
)

// fakeEtoro serves fixtures by path and records every request.
type fakeEtoro struct {
	t      *testing.T
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []string
	// route returns status, body and headers for a request; nil = fixture by path.
	route func(r *http.Request, n int) (int, string, http.Header)
}

var fixtureFor = map[string]string{
	"/api/v1/trading/info/demo/pnl":                                     "pnl.json",
	"/api/v1/trading/info/real/pnl":                                     "pnl.json",
	"/api/v2/market-data/rates":                                         "rates.json",
	"/api/v2/market-data/instruments/search":                            "search.json",
	"/api/v2/trading/info/demo/eligibility":                             "eligibility.json",
	"/api/v2/trading/info/demo/costs":                                   "costs.json",
	"/api/v2/trading/info/demo/orders:lookup":                           "lookup.json",
	"/api/v1/trading/info/trade/demo/history":                           "history.json",
	"/api/v2/trading/execution/demo/orders":                             "open.json",
	"/api/v1/trading/info/demo/close-orders/800001":                     "close_order.json",
	"/api/v1/trading/execution/demo/market-close-orders/positions/1001": "close.json",
}

func (f *fakeEtoro) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	f.bodies = append(f.bodies, string(b))
	n := len(f.reqs)
	route := f.route
	f.mu.Unlock()
	if route != nil {
		status, body, h := route(r, n)
		switch status {
		case dropConnection: // the answer is lost: the connection closes without a response
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
			return
		case stall: // no answer until the client gives up
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		if status != 0 {
			for k, v := range h {
				w.Header()[k] = v
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
	}
	name := fixtureFor[r.URL.Path]
	if strings.Contains(r.URL.Path, "/history/candles/") {
		name = "candles.json"
	}
	if name == "" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errorCode":"NotFound","errorMessage":"no route"}`)
		return
	}
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		f.t.Errorf("fixture %s: %v", name, err)
	}
	_, _ = w.Write(data)
}

// requests returns the requests seen so far (safe while handlers still run).
func (f *fakeEtoro) requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

// setRoute replaces the route while handlers may still be running.
func (f *fakeEtoro) setRoute(r func(*http.Request, int) (int, string, http.Header)) {
	f.mu.Lock()
	f.route = r
	f.mu.Unlock()
}

type env struct {
	c     *Client
	fake  *fakeEtoro
	sec   *fakes.SecretStore
	mode  atomic.Value // domain.TradingMode
	slept []time.Duration
}

func newEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	e := &env{fake: &fakeEtoro{t: t}, sec: &fakes.SecretStore{}}
	e.mode.Store(domain.ModeDemo)
	srv := httptest.NewServer(e.fake)
	t.Cleanup(srv.Close)
	ctx := context.Background()
	_ = e.sec.Put(ctx, domain.CredEtoroDemoAPIKey, "demo-api")
	_ = e.sec.Put(ctx, domain.CredEtoroDemoUserKey, "demo-user")
	var mu sync.Mutex
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	cfg := Config{
		BaseURL: srv.URL, HTTP: srv.Client(), Secrets: e.sec, Random: &fakes.Random{},
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		Sleep: func(_ context.Context, d time.Duration) error { // a fake clock: sleeping moves it
			mu.Lock()
			e.slept = append(e.slept, d)
			now = now.Add(d)
			mu.Unlock()
			return nil
		},
	}
	for _, o := range opts {
		o(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.c = c
	return e
}

func (e *env) last() *http.Request { return e.fake.reqs[len(e.fake.reqs)-1] }

// ctx carries the account the calls are for: the env-keyed demo account, or a real account
// with its own key pair when the test switched e.mode to real.
func (e *env) ctx() context.Context { return ports.WithAccount(context.Background(), e.account()) }

func (e *env) account() domain.Account {
	if e.mode.Load().(domain.TradingMode) == domain.ModeReal {
		return domain.Account{ID: "real-1", Name: "Real", Mode: domain.ModeReal}
	}
	return domain.Account{ID: domain.EnvAccountID, Name: "Demo", Mode: domain.ModeDemo, EnvKeys: true}
}

func TestHeadersKeysAndRequestIDs(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx()
	for range 2 {
		if _, err := e.c.Portfolio(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a, b := e.fake.reqs[0], e.fake.reqs[1]
	if a.Header.Get("x-api-key") != "demo-api" || a.Header.Get("x-user-key") != "demo-user" {
		t.Fatal("keys not sent as x-api-key / x-user-key")
	}
	if a.Header.Get("x-request-id") == "" || a.Header.Get("x-request-id") == b.Header.Get("x-request-id") {
		t.Fatal("every call needs its own x-request-id")
	}
	if a.Method != http.MethodGet || a.URL.Path != "/api/v1/trading/info/demo/pnl" {
		t.Fatalf("demo portfolio went to %s %s", a.Method, a.URL.Path)
	}
}

func TestRealModeUsesRealKeysAndPaths(t *testing.T) {
	e := newEnv(t)
	e.mode.Store(domain.ModeReal)
	ctx := e.ctx()
	if _, err := e.c.Portfolio(ctx); !errors.Is(err, domain.ErrUnavailable) || len(e.fake.reqs) != 0 {
		t.Fatalf("real mode without real keys must not call eToro: %v (%d calls)", err, len(e.fake.reqs))
	}
	ak, uk := domain.AccountKeyNames(e.account())
	_ = e.sec.Put(ctx, ak, "real-api")
	_ = e.sec.Put(ctx, uk, "real-user")
	if _, err := e.c.Portfolio(ctx); err != nil {
		t.Fatal(err)
	}
	if r := e.last(); r.URL.Path != "/api/v1/trading/info/real/pnl" || r.Header.Get("x-api-key") != "real-api" {
		t.Fatalf("real request %s with %q", r.URL.Path, r.Header.Get("x-api-key"))
	}
}

func TestNoAccountFailsClosed(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.Portfolio(context.Background()); !errors.Is(err, domain.ErrUnavailable) || len(e.fake.reqs) != 0 {
		t.Fatalf("a call without an account: %v (%d requests)", err, len(e.fake.reqs))
	}
}

func TestOtherPlatformFailsClosed(t *testing.T) {
	e := newEnv(t)
	a := domain.Account{ID: "t212", Name: "ISA", Mode: domain.ModeDemo, Platform: domain.PlatformTrading212}
	k, s := domain.AccountKeyNames(a)
	_ = e.sec.Put(context.Background(), k, "t212-key")
	_ = e.sec.Put(context.Background(), s, "t212-secret")
	if _, err := e.c.Portfolio(ports.WithAccount(context.Background(), a)); !errors.Is(err, domain.ErrUnavailable) || len(e.fake.reqs) != 0 {
		t.Fatalf("a Trading 212 account reached eToro: %v (%d requests)", err, len(e.fake.reqs))
	}
}

func TestLimitersArePerAccount(t *testing.T) {
	e := newEnv(t)
	a1, a2, b := e.c.limiter("a"), e.c.limiter("a"), e.c.limiter("b")
	if a1 == b || a1 != a2 {
		t.Fatal("one limiter per account")
	}
}

func TestMissingKeysFailClosed(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx()
	_ = e.sec.Delete(ctx, domain.CredEtoroDemoUserKey)
	_, err := e.c.Portfolio(ctx)
	if !errors.Is(err, domain.ErrUnavailable) || !strings.Contains(err.Error(), "not both set") {
		t.Fatalf("err = %v", err)
	}
	if len(e.fake.reqs) != 0 {
		t.Fatal("called eToro without keys")
	}
}

func TestPortfolio(t *testing.T) {
	e := newEnv(t)
	p, err := e.c.Portfolio(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	if p.AvailableCash != 123456 || p.PendingOpen != 7550 || len(p.Positions) != 3 {
		t.Fatalf("portfolio = %+v", p)
	}
	a, sh, b := p.Positions[0], p.Positions[1], p.Positions[2]
	if !sh.CFD || sh.Long || !sh.Conforms() || sh.Direction() != domain.Short || sh.StopLossRate != 52_000_000 {
		t.Fatalf("short CFD x1 = %+v", sh)
	}
	if a.ID != 1001 || a.OpenRate != 189123456 || a.Units != 2643793 || a.Amount != 50000 || a.UnrealisedPnL != 1025 || a.PnLUnknown || !a.Conforms() {
		t.Fatalf("position a = %+v", a)
	}
	if b.Conforms() || b.RealAsset || b.Leverage != 2 || b.UnrealisedPnL != 0 || !b.PnLUnknown { // "unrealizedPnL": null (D84)
		t.Fatalf("position b (CFD x2) = %+v", b)
	}
	// equity = cash + Σ(amount + pnl): eToro keeps a pending order's cash in the credit (D100)
	if got := p.Equity(); p.PendingHeld || got != 123456+50000+1025+20000-500+10000 {
		t.Fatalf("equity = %d", got)
	}
}

func TestPortfolioWithoutCreditFailsClosed(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(*http.Request, int) (int, string, http.Header) {
		return 200, `{"clientPortfolio":{"positions":[]}}`, nil
	}
	if _, err := e.c.Portfolio(e.ctx()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestQuotes(t *testing.T) {
	e := newEnv(t)
	qs, err := e.c.Quotes(e.ctx(), []domain.InstrumentID{1001, 2002, 3003})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.last().URL.Query().Get("instrumentIds"); got != "1001,2002,3003" {
		t.Fatalf("instrumentIds = %q (eToro wants form, explode=false)", got)
	}
	if len(qs) != 2 || qs[0].Bid != 189100000 || qs[0].Ask != 189200000 || qs[0].Delayed || !qs[1].Delayed {
		t.Fatalf("quotes = %+v (an instrument without a price must be left out)", qs)
	}
}

func TestCandles(t *testing.T) {
	e := newEnv(t)
	cs, err := e.c.Candles(e.ctx(), 1001, time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if p := e.last().URL.Path; p != "/api/v1/market-data/instruments/1001/history/candles/desc/OneMinute/2" {
		t.Fatalf("path = %s", p)
	}
	if len(cs) != 2 || !cs[0].Start.Before(cs[1].Start) || cs[0].Close != 189200000 || cs[0].Volume != 1200 {
		t.Fatalf("candles must be oldest first: %+v", cs)
	}
	for _, bad := range []struct {
		iv time.Duration
		n  int
	}{{2 * time.Minute, 10}, {time.Minute, 0}, {time.Minute, 1001}} {
		if _, err := e.c.Candles(e.ctx(), 1001, bad.iv, bad.n); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("Candles(%v, %d) = %v", bad.iv, bad.n, err)
		}
	}
}

func TestSearchMarksSupportedShares(t *testing.T) {
	e := newEnv(t)
	is, err := e.c.Search(e.ctx(), "  example ")
	if err != nil {
		t.Fatal(err)
	}
	if q := e.last().URL.Query(); q.Get("query") != "example" || q.Get("limit") != "20" {
		t.Fatalf("query = %v", q)
	}
	want := map[domain.InstrumentID]domain.Market{1001: domain.MarketNYSE, 2002: domain.MarketLSE, 4004: "", 5005: ""}
	for _, in := range is {
		if in.Market != want[in.ID] {
			t.Errorf("%s (%s) market = %q, want %q", in.Symbol, in.Type, in.Market, want[in.ID])
		}
	}
	if _, err := e.c.Search(e.ctx(), " "); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("empty query accepted")
	}
}

func TestInstrumentsPaginates(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(r *http.Request, n int) (int, string, http.Header) {
		if r.URL.Query().Get("instrumentsIds") != "1001,2002" {
			t.Errorf("instrumentsIds = %q", r.URL.Query().Get("instrumentsIds"))
		}
		if n == 1 {
			return 200, `{"results":[{"instrumentId":1001,"displayName":"A","type":"Stocks","symbol":"A","exchangeId":5}],"pagination":{"hasNext":true,"nextPageToken":"p2"}}`, nil
		}
		if r.URL.Query().Get("pageToken") != "p2" {
			t.Errorf("page token not passed on")
		}
		return 200, `{"results":[{"instrumentId":2002,"displayName":"B","type":"Stocks","symbol":"B.L","exchangeId":7}],"pagination":{"hasNext":false}}`, nil
	}
	is, err := e.c.Instruments(e.ctx(), []domain.InstrumentID{1001, 2002})
	if err != nil || len(is) != 2 || is[1].Market != domain.MarketLSE {
		t.Fatalf("instruments = %+v %v", is, err)
	}
}

func TestEligibility(t *testing.T) {
	e := newEnv(t)
	els, err := e.c.Eligibility(e.ctx(), []domain.InstrumentID{1001, 2002, 3003, 6006, 9999})
	if err != nil {
		t.Fatal(err)
	}
	if b := e.fake.bodies[0]; b != `{"instrumentIds":[1001,2002,3003,6006,9999]}` {
		t.Fatalf("body = %s", b)
	}
	got := map[domain.InstrumentID]domain.Eligibility{}
	for _, el := range els {
		got[el.Instrument] = el
	}
	if !got[1001].RealLong || got[1001].MinPositionAmount != 1000 || !got[1001].ShortCFD || got[1001].MinShortAmount != 5000 {
		t.Errorf("1001 real long x1 and CFD short x1 offered: %+v", got[1001])
	}
	if got[2002].ShortCFD || got[2002].ShortReason == "" || got[6006].ShortCFD || got[9999].ShortReason == "" {
		t.Errorf("shortability: %+v %+v %+v", got[2002], got[6006], got[9999])
	}
	for id, why := range map[domain.InstrumentID]string{
		2002: "CFD only", 3003: "only potential", 6006: "opening not allowed", 9999: "not found",
	} {
		if got[id].RealLong || got[id].Reason == "" {
			t.Errorf("%d (%s) must not be eligible: %+v", id, why, got[id])
		}
	}
}

func TestCostsSendOnlyGuardrailConstants(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.Costs(e.ctx(), 2002, "buyToCover", 100); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("a third order shape reached the costs request")
	}
	if _, err := e.c.Costs(e.ctx(), 2002, domain.Short, 100); err != nil {
		t.Fatal(err)
	}
	var short map[string]any
	_ = json.Unmarshal([]byte(e.fake.bodies[0]), &short)
	if short["transaction"] != "sellShort" || short["settlementType"] != "cfd" || short["leverage"] != 1.0 {
		t.Fatalf("short costs body = %v", short)
	}
	items, err := e.c.Costs(e.ctx(), 2002, domain.Long, 12345)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(e.fake.bodies[1]), &body)
	want := map[string]any{
		"action": "open", "transaction": "buy", "instrumentId": 2002.0, "settlementType": "real",
		"orderType": "mkt", "leverage": 1.0, "amount": 123.45, "orderCurrency": "usd",
	}
	if fmt.Sprint(body) != fmt.Sprint(want) {
		t.Fatalf("costs body = %v", body)
	}
	if len(items) != 3 || items[2].Type != "sdrt" || items[2].Value != 500000 {
		t.Fatalf("costs = %+v", items)
	}
	if _, err := e.c.Costs(e.ctx(), 2002, domain.Long, 0); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("zero amount accepted")
	}
}

func TestLookupAndHistory(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx()
	st, err := e.c.Lookup(ctx, "req-1", 0)
	want := domain.OrderStatus{
		RequestID: "req-1", OrderID: 555, State: domain.OrderFilled, Final: true, Instrument: 1001,
		Settlement: domain.SettlementReal, Leverage: 1, Side: domain.Long, Reason: "Filled",
		Executions: []domain.PositionExecution{{PositionID: 1001, Units: 2_645_503, Amount: 500_00, OpenRate: 189_000_000, StopLossRate: 185_000_000}},
	}
	if err != nil || !reflect.DeepEqual(st, want) {
		t.Fatalf("lookup = %+v %v\nwant %+v", st, err, want)
	}
	if ok, why := st.Conforms(domain.Long); !ok {
		t.Fatalf("a real/long/x1 fill with a stop must conform: %s", why)
	}
	if e.last().URL.Query().Get("referenceId") != "req-1" {
		t.Fatal("lookup must use referenceId = our x-request-id")
	}
	if _, err := e.c.Lookup(ctx, "", 0); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("empty request id")
	}
	trades, err := e.c.TradeHistory(ctx, time.Date(2026, 11, 1, 23, 0, 0, 0, time.UTC))
	if err != nil || len(trades) != 1 || trades[0].NetProfit != -321 || !trades[0].Long {
		t.Fatalf("history = %+v %v", trades, err)
	}
	if q := e.last().URL.Query(); q.Get("minDate") != "2026-11-01" || q.Get("page") != "1" {
		t.Fatalf("history query = %v", q)
	}
}

func TestLookupStates(t *testing.T) {
	for id, want := range map[int]domain.OrderState{
		1: domain.OrderPending, 2: domain.OrderPending, 3: domain.OrderFilled, 4: domain.OrderRejected, 5: domain.OrderPartial,
		6: domain.OrderPending, 7: domain.OrderCancelled, 8: domain.OrderCancelled, 9: domain.OrderPartial, 10: domain.OrderPartial,
		11: domain.OrderPending, 12: domain.OrderPending, 99: domain.OrderUnknown,
	} {
		e := newEnv(t)
		e.fake.route = func(*http.Request, int) (int, string, http.Header) {
			return 200, fmt.Sprintf(`{"orderId":1,"status":{"id":%d,"name":"x","errorMessage":"why"}}`, id), nil
		}
		st, err := e.c.Lookup(e.ctx(), "r", 0)
		final := id == 3 || id == 4 || id == 7 || id == 8 || id == 9 || id == 10
		if err != nil || st.State != want || st.Reason != "why" || st.Final != final {
			t.Errorf("status %d → %+v %v", id, st, err)
		}
	}
	e := newEnv(t)
	e.fake.route = func(*http.Request, int) (int, string, http.Header) {
		return 404, `{"type":"x","title":"Not Found","status":404,"detail":"no such order"}`, nil
	}
	st, err := e.c.Lookup(e.ctx(), "r", 0)
	if !errors.Is(err, domain.ErrNotFound) || st.State != domain.OrderUnknown || !strings.Contains(err.Error(), "no such order") {
		t.Fatalf("404 lookup = %+v %v", st, err)
	}
}

func TestRetriesHonourRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(_ *http.Request, n int) (int, string, http.Header) {
		switch n {
		case 1:
			return 429, `{"errorCode":"TooManyRequests","errorMessage":"slow down"}`, http.Header{"Retry-After": {"7"}}
		case 2:
			return 503, `{"success":false,"error":{"code":"Unavailable","message":"try later"}}`, nil
		}
		return 0, "", nil
	}
	if _, err := e.c.Portfolio(e.ctx()); err != nil {
		t.Fatalf("after retries: %v", err)
	}
	if len(e.fake.reqs) != 3 {
		t.Fatalf("attempts = %d", len(e.fake.reqs))
	}
	if len(e.slept) < 1 || e.slept[0] != 7*time.Second {
		t.Fatalf("slept %v: must wait Retry-After first", e.slept)
	}
	if e.fake.reqs[0].Header.Get("x-request-id") == e.fake.reqs[1].Header.Get("x-request-id") {
		t.Fatal("each attempt carries a new x-request-id (reads only)")
	}
}

func TestNoRetryOnClientErrorsAndGivesUp(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(*http.Request, int) (int, string, http.Header) {
		return 401, `{"errorCode":"Unauthorized","errorMessage":"bad key"}`, nil
	}
	_, err := e.c.Portfolio(e.ctx())
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 401 || ae.Code != "Unauthorized" || !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("401 = %v", err)
	}
	if len(e.fake.reqs) != 1 {
		t.Fatalf("401 retried %d times", len(e.fake.reqs))
	}
	if strings.Contains(err.Error(), "demo-api") || strings.Contains(err.Error(), "demo-user") {
		t.Fatal("key in error")
	}

	e = newEnv(t)
	e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 500, "oops", nil }
	if _, err := e.c.Portfolio(e.ctx()); !errors.Is(err, domain.ErrUnavailable) || len(e.fake.reqs) != 3 {
		t.Fatalf("500: %v after %d attempts", err, len(e.fake.reqs))
	}
}

func TestBadResponses(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, "{not json", nil }
	if _, err := e.c.Quotes(e.ctx(), []domain.InstrumentID{1}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("bad json: %v", err)
	}
	e.fake.route = func(*http.Request, int) (int, string, http.Header) {
		return 200, strings.Repeat(" ", maxResponse+10), nil
	}
	if _, err := e.c.Quotes(e.ctx(), []domain.InstrumentID{1}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("oversized: %v", err)
	}
}

// TestReadPathRefusesAccountChanges: the generic read path (with its retries and fresh
// request ids) refuses every account-changing operation before any I/O, and setting stops is
// not enabled at all.
func TestReadPathRefusesAccountChanges(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx()
	for op, ep := range Allowlist {
		if !ep.Mutates {
			continue
		}
		if err := e.c.call(ctx, op, map[string]string{"orderId": "1", "positionId": "1"}, nil, nil, nil); !errors.Is(err, ErrNotEnabled) {
			t.Errorf("%s: %v", op, err)
		}
	}
	if err := e.c.mutate(ctx, OpSetStopLossTake, map[string]string{"positionId": "1"}, testRequestID, nil, nil); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("set SL/TP: %v", err)
	}
	if err := e.c.mutate(ctx, OpPortfolio, nil, testRequestID, nil, nil); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("a read through mutate: %v", err)
	}
	if err := e.c.call(ctx, Op("transfer"), nil, nil, nil, nil); err == nil {
		t.Fatal("non-allowlisted op")
	}
	if err := e.c.mutate(ctx, Op("transfer"), nil, testRequestID, nil, nil); !errors.Is(err, ErrNotEnabled) {
		t.Fatal("non-allowlisted mutation")
	}
	if len(e.fake.reqs) != 0 {
		t.Fatal("a refused request reached eToro")
	}
}

func TestExpandAndHelpers(t *testing.T) {
	if _, err := expand("/a/{x}/{y}", map[string]string{"x": "1"}); err == nil {
		t.Fatal("unfilled placeholder accepted")
	}
	if _, err := expand("/a/{x}", map[string]string{"x": ""}); err == nil {
		t.Fatal("empty value accepted")
	}
	if p, _ := expand("/a/{x}", map[string]string{"x": "../b"}); p != "/a/..%2Fb" {
		t.Fatalf("not escaped: %s", p)
	}
	if retryAfter("") != 5*time.Second || retryAfter("3") != 3*time.Second || retryAfter("999") != window {
		t.Fatal("retryAfter")
	}
	for a := 1; a <= 6; a++ {
		if b := backoff(a); b <= 0 || b > 8*time.Second {
			t.Fatalf("backoff(%d) = %v", a, b)
		}
	}
	if _, err := New(Config{}); err == nil {
		t.Fatal("New without deps")
	}
	if _, err := New(Config{Secrets: &fakes.SecretStore{}, Random: &fakes.Random{}, BaseURL: "::"}); err == nil {
		t.Fatal("bad base URL")
	}
	long := parseError(OpRates, 400, []byte(`{"errorCode":"X","errorMessage":"`+strings.Repeat("a", 400)+`"}`))
	if len(long.Message) > 310 {
		t.Fatal("message not truncated")
	}
}

func TestLimiterKeepsUnderQuota(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var slept []time.Duration
	l := newLimiter(func() time.Time { return now }, func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		now = now.Add(d)
		return nil
	})
	ctx := context.Background()
	for range QuotaLimits[QuotaExecution] {
		if err := l.Wait(ctx, QuotaExecution); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 0 {
		t.Fatal("slept within quota")
	}
	if err := l.Wait(ctx, QuotaExecution); err != nil || len(slept) != 1 || slept[0] != window {
		t.Fatalf("21st execution call must wait for the window: %v", slept)
	}
	// other groups are independent; a 429 blocks only its group
	l.Block(QuotaMarketData, now.Add(10*time.Second))
	l.Block(QuotaMarketData, now.Add(time.Second)) // an earlier block never shortens it
	if err := l.Wait(ctx, QuotaMarketData); err != nil || slept[len(slept)-1] != 10*time.Second {
		t.Fatalf("blocked group: %v", slept)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	l2 := newLimiter(time.Now, sleepCtx)
	l2.Block(QuotaCosts, time.Now().Add(time.Hour))
	if err := l2.Wait(cctx, QuotaCosts); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	if err := l2.Wait(ctx, QuotaGroup("unknown")); err != nil {
		t.Fatal(err)
	}
}

func TestIndustriesAndScreen(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(r *http.Request, _ int) (int, string, http.Header) {
		switch r.URL.Path {
		case "/api/v1/market-data/stocks-industries":
			return 200, `{"stocksIndustries":[{"industryId":2,"industryName":"Technology"},{"industryId":1,"industryName":"Healthcare"},{"x":1},{"industryId":3,"industryName":"  "}]}`, nil
		case "/api/v1/market-data/search":
			q := r.URL.Query()
			if (q.Get("industryNameId") != "2" && q.Get("pageSize") == "50") || q.Get("isCurrentlyTradable") != "true" || q.Get("sort") != "-popularityUniques7Day" || !strings.Contains(q.Get("fields"), "internalSymbolFull") {
				t.Errorf("screen query = %v", q)
			}
			return 200, `{"page":1,"pageSize":50,"totalItems":4,"items":[
				{"instrumentId":1001,"internalSymbolFull":"NVDA","displayname":"NVIDIA","internalAssetClassName":"Stocks","internalExchangeId":4,"isCurrentlyTradable":true,"industryNameId":2},
				{"instrumentId":2002,"internalSymbolFull":"ARM.L","displayname":"Arm","internalAssetClassName":"Stocks","isCurrentlyTradable":true,"industryNameId":2},
				{"instrumentId":3003,"internalSymbolFull":"HALT","displayname":"Halted","internalAssetClassName":"Stocks","isCurrentlyTradable":false,"industryNameId":2},
				{"instrumentId":4004,"internalSymbolFull":"PFE","displayname":"Pfizer","internalAssetClassName":"Stocks","isCurrentlyTradable":true,"industryNameId":1}]}`, nil
		}
		return 404, "", nil
	}
	inds, err := e.c.Industries(e.ctx())
	if err != nil || len(inds) != 2 || inds[0].Name != "Healthcare" || inds[1].ID != 2 {
		t.Fatalf("industries = %+v %v", inds, err)
	}
	got, err := e.c.Screen(e.ctx(), 2, 0)
	if err != nil || len(got) != 2 || got[0].Market != domain.MarketNYSE || got[1].Market != domain.MarketLSE {
		t.Fatalf("screen = %+v %v", got, err)
	}
	if e.last().URL.Query().Get("pageSize") != "50" {
		t.Fatal("default page size")
	}
	if _, err := e.c.Screen(e.ctx(), 0, 10); err != nil {
		t.Fatal(err)
	}
}

func TestTradeHistoryFields(t *testing.T) {
	e := newEnv(t)
	e.fake.route = func(r *http.Request, _ int) (int, string, http.Header) {
		b, err := os.ReadFile("testdata/history_fees.json")
		if err != nil {
			t.Error(err)
		}
		return 200, string(b), nil
	}
	got, err := e.c.TradeHistory(e.ctx(), time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))
	want := []domain.ClosedTrade{
		{
			PositionID: 901, Instrument: 1001, OpenedAt: time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC), ClosedAt: time.Date(2026, 11, 21, 20, 30, 0, 0, time.UTC),
			OpenRate: 189_500_000, CloseRate: 191_250_000, NetProfit: 1_234, Long: true, Leverage: 1,
			Fees: 107, FeesKnown: true, Investment: 50_000, Units: 2_645_503, OrderID: 555, StopLoss: 185_000_000, TakeProfit: 195_500_000,
		},
		{
			PositionID: 902, Instrument: 2002, OpenedAt: time.Date(2026, 11, 21, 16, 0, 0, 0, time.UTC), ClosedAt: time.Date(2026, 11, 21, 19, 0, 0, 0, time.UTC),
			OpenRate: 48_800_000, CloseRate: 49_100_000, NetProfit: -450, Leverage: 1,
			Investment: 25_000, Units: 5_122_951, OrderID: 556, StopLoss: 50_000_000,
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v %v\nwant %+v", got, err, want)
	}
	if got[1].FeesKnown || got[1].Fees != 0 {
		t.Fatal("a trade without fees must be flagged unknown, not 0")
	}
	if p := e.last().URL.Path; p != "/api/v1/trading/info/trade/demo/history" {
		t.Fatalf("path %s", p)
	}
}

// historyRoute answers trade-history pages: per minDate, full pages up to pages (then a
// short one), each trade closing at closeAt(minDate, page, i).
func historyRoute(t *testing.T, pages map[string]int, closeAt func(minDate string, page, i int) time.Time) func(*http.Request, int) (int, string, http.Header) {
	return func(r *http.Request, _ int) (int, string, http.Header) {
		q := r.URL.Query()
		minDate := q.Get("minDate")
		page := 0
		_, _ = fmt.Sscan(q.Get("page"), &page)
		if q.Get("pageSize") != "100" {
			t.Errorf("pageSize = %q", q.Get("pageSize"))
		}
		n := 0
		switch {
		case page < pages[minDate]:
			n = 100
		case page == pages[minDate]:
			n = 3
		}
		var rows []string
		for i := range n {
			id := int64(len(minDate))*1_000_000 + int64(page)*1_000 + int64(i) // unique per (window, page, i)
			id += int64(minDate[len(minDate)-1]) * 100_000_000
			rows = append(rows, fmt.Sprintf(`{"positionId":%d,"instrumentId":1,"isBuy":true,"leverage":1,"netProfit":1,"fees":0.01,"closeTimestamp":%q}`,
				id, closeAt(minDate, page, i).Format(time.RFC3339)))
		}
		return 200, "[" + strings.Join(rows, ",") + "]", nil
	}
}

func TestTradeHistoryWindows(t *testing.T) {
	e := newEnv(t) // now = 2026-11-23 15:00 UTC
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	since := now.Add(-400 * 24 * time.Hour) // 2025-10-19
	first, second := "2025-10-19", "2026-10-18"
	e.fake.route = historyRoute(t, map[string]int{first: 1, second: 1}, func(minDate string, _, i int) time.Time {
		if minDate == first && i == 0 { // eToro answering beyond the window: counted in the second
			return now.Add(-time.Hour)
		}
		d, _ := time.Parse(time.DateOnly, minDate)
		return d.Add(time.Duration(i+1) * time.Hour)
	})
	got, err := e.c.TradeHistory(e.ctx(), since)
	if err != nil {
		t.Fatal(err)
	}
	var minDates []string
	for _, r := range e.fake.requests() {
		minDates = append(minDates, r.URL.Query().Get("minDate"))
	}
	if !reflect.DeepEqual(minDates, []string{first, second}) {
		t.Fatalf("a 400-day request must make 2 windows: %v", minDates)
	}
	if len(got) != 5 { // 2 from the first window (its third closes after the window), 3 from the second
		t.Fatalf("%d trades: %+v", len(got), got)
	}
	for _, tr := range got {
		if !tr.FeesKnown || tr.Fees != 1 {
			t.Fatalf("fees = %d known %v", tr.Fees, tr.FeesKnown)
		}
	}
	// A short lookback is one window.
	e2 := newEnv(t)
	e2.fake.route = historyRoute(t, map[string]int{"2026-11-21": 1}, func(string, int, int) time.Time { return now })
	if got, err := e2.c.TradeHistory(e2.ctx(), now.Add(-50*time.Hour)); err != nil || len(got) != 3 || len(e2.fake.requests()) != 1 {
		t.Fatalf("2-day lookback: %d trades, %d requests, %v", len(got), len(e2.fake.requests()), err)
	}
	// A start in the future still asks once.
	e3 := newEnv(t)
	e3.fake.route = historyRoute(t, nil, func(string, int, int) time.Time { return now })
	if got, err := e3.c.TradeHistory(e3.ctx(), now.Add(48*time.Hour)); err != nil || len(got) != 0 || len(e3.fake.requests()) != 1 {
		t.Fatalf("future start: %d trades, %d requests, %v", len(got), len(e3.fake.requests()), err)
	}
}

func TestTradeHistoryPagesAndRepeats(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	e.fake.route = historyRoute(t, map[string]int{"2026-11-01": 99}, func(string, int, int) time.Time { return now.Add(-time.Hour) })
	got, err := e.c.TradeHistory(e.ctx(), time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(e.fake.requests()); n != maxHistoryPages || len(got) != maxHistoryPages*historyPageSize {
		t.Fatalf("at most %d pages per window: %d requests, %d trades", maxHistoryPages, n, len(got))
	}
	// The same position on two pages is kept once.
	e2 := newEnv(t)
	e2.fake.route = func(r *http.Request, _ int) (int, string, http.Header) {
		var rows []string
		for range 100 {
			rows = append(rows, `{"positionId":7,"closeTimestamp":"2026-11-22T10:00:00Z"}`)
		}
		if r.URL.Query().Get("page") == "2" {
			rows = rows[:1]
		}
		return 200, "[" + strings.Join(rows, ",") + "]", nil
	}
	if got, err := e2.c.TradeHistory(e2.ctx(), now.Add(-24*time.Hour)); err != nil || len(got) != 1 || len(e2.fake.requests()) != 2 {
		t.Fatalf("repeats: %d trades, %d requests, %v", len(got), len(e2.fake.requests()), err)
	}
}

func TestTradeHistoryErrors(t *testing.T) {
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	e := newEnv(t)
	e.fake.route = func(r *http.Request, n int) (int, string, http.Header) {
		if n == 1 {
			var rows []string
			for i := range 100 {
				rows = append(rows, fmt.Sprintf(`{"positionId":%d,"closeTimestamp":"2026-11-22T10:00:00Z"}`, i+1))
			}
			return 200, "[" + strings.Join(rows, ",") + "]", nil
		}
		return 400, `{"errorCode":"BadRequest","errorMessage":"minDate is invalid"}`, nil
	}
	got, err := e.c.TradeHistory(e.ctx(), now.Add(-24*time.Hour))
	if err == nil || got != nil {
		t.Fatalf("a failing page must fail the whole read (nothing partial): %d trades, %v", len(got), err)
	}
	e2 := newEnv(t)
	e2.fake.route = func(*http.Request, int) (int, string, http.Header) { return 200, `{"not":"an array"}`, nil }
	if _, err := e2.c.TradeHistory(e2.ctx(), now); err == nil {
		t.Fatal("an unreadable answer was accepted")
	}
}
