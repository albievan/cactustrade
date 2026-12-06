package httpapi

import (
	"context"
	"encoding/json"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// Crypto through the API (R96 96.15): the crypto watchlist, its search and Ask, the crypto
// lever and the crypto agent's controls. The rules are the use cases'; these tests pin the
// routes, the wire shapes and that the session-only routes refuse an API key exactly where
// the share equivalents do (the lever, start, reset).

// Instruments of the crypto handler tests: BTC is a coin eligible as itself with eToro's
// 10 % stop minimum, BTCEUR a pair, AAPL a share.
const (
	cryptoBTC    = 100000
	cryptoBTCEUR = 100109
	cryptoAAPL   = 1
)

// coinResearcher names BTC on the crypto exchange (and NVDA for a share question).
type coinResearcher struct{ crypto int }

func (r *coinResearcher) Research(_ context.Context, c domain.LLMConfig, _ string, req ports.ResearchRequest) (ports.ResearchResult, domain.LLMCall, error) {
	pick := domain.ResearchPick{Symbol: "NVDA", Exchange: "NASDAQ", Name: "NVIDIA", Reason: "a share", Sources: []string{"https://news.example/nvda"}}
	if req.Crypto {
		r.crypto++
		pick = domain.ResearchPick{Symbol: "BTC", Exchange: domain.CryptoResearchExchange, Name: "Bitcoin", Reason: "the largest coin", Sources: []string{"https://news.example/btc"}}
	}
	return ports.ResearchResult{Picks: []domain.ResearchPick{pick}}, domain.LLMCall{Provider: c.Provider, InputTokens: 10, OutputTokens: 5}, nil
}

// cryptoMarket is eToro's market data with BTC, the BTCEUR pair and AAPL.
func cryptoMarket() *fakes.Broker {
	return &fakes.Broker{
		Known: map[domain.InstrumentID]domain.Instrument{
			cryptoBTC:    {ID: cryptoBTC, Symbol: "BTC", Name: "Bitcoin", Type: "Crypto", ExchangeID: 8, Market: domain.MarketCrypto},
			cryptoBTCEUR: {ID: cryptoBTCEUR, Symbol: "BTCEUR", Name: "Bitcoin/Euro", Type: "Crypto", ExchangeID: 8},
			cryptoAAPL:   {ID: cryptoAAPL, Symbol: "AAPL", Name: "Apple", Type: "Stocks", ExchangeID: 5, Market: domain.MarketNYSE},
		},
		Eligible: map[domain.InstrumentID]domain.Eligibility{
			cryptoBTC:  {Instrument: cryptoBTC, Symbol: "BTC", RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}},
			cryptoAAPL: {Instrument: cryptoAAPL, Symbol: "AAPL", RealLong: true},
		},
	}
}

// newCryptoTC is newAgentTC with cryptoMarket and coinResearcher.
func newCryptoTC(t *testing.T) (*agentTC, *coinResearcher) {
	t.Helper()
	r := &coinResearcher{}
	x := newAgentTCWith(t, func(d *app.Deps) {
		d.Market = cryptoMarket()
		d.Researcher = r
	})
	return x, r
}

// cryptoLimits are the agent tests' limits with a 10 % crypto cap.
const cryptoLimits = `{"tradingBudgetCents":500000,"dailyLossBp":200,"drawdownBp":1000,"maxPositionBp":2000,"maxOpenPositions":5,` +
	`"noEntryBeforeCloseMinutes":30,"flattenBeforeCloseMinutes":10,"maxPortfolioAgeSeconds":5,"maxQuoteAgeSeconds":5,"maxShortBp":2500,"maxCryptoBp":1000}`

// apiKey creates an admin API key and returns its secret.
func (x *agentTC) apiKey(t *testing.T) string {
	t.Helper()
	code, m, _ := x.do("POST", "/api/v1/api-keys", `{"name":"ops","role":"admin","expiresInDays":30}`, x.csrfHdr()...)
	if code != 201 {
		t.Fatalf("create key %d %v", code, m)
	}
	return m["secret"].(string)
}

func TestCryptoWatchlistEndpoints(t *testing.T) {
	x, _ := newCryptoTC(t)
	csrf := x.csrfHdr()
	steps := []struct {
		name, method, path, body string
		hdr                      []string
		code                     int
	}{
		{"add without CSRF", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":100000}`, nil, 403},
		{"add a share", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":1}`, csrf, 400},
		{"add a pair", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":100109}`, csrf, 400},
		{"add with an unknown field", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":100000,"x":1}`, csrf, 400},
		{"add BTC", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":100000}`, csrf, 201},
		{"add BTC again", "POST", "/api/v1/crypto/watchlist", `{"instrumentId":100000}`, csrf, 409},
		{"add to an unknown account", "POST", "/api/v1/crypto/watchlist?accountId=nope", `{"instrumentId":100000}`, csrf, 404},
	}
	for _, s := range steps {
		if code, m, _ := x.do(s.method, s.path, s.body, s.hdr...); code != s.code {
			t.Fatalf("%s: %d %v", s.name, code, m)
		}
	}

	var items []map[string]any
	if code := x.getJSON("/api/v1/crypto/watchlist?accountId="+x.acct, &items); code != 200 || len(items) != 1 {
		t.Fatalf("list %d %v", code, items)
	}
	in := items[0]["instrument"].(map[string]any)
	el := items[0]["eligibility"].(map[string]any)
	if in["symbol"] != "BTC" || in["market"] != "CRYPTO" || el["realLong"] != true {
		t.Fatalf("item %v", items[0])
	}
	// the share watchlist never sees a coin
	if code := x.getJSON("/api/v1/watchlist", &items); code != 200 || len(items) != 0 {
		t.Fatalf("share watchlist %d %v", code, items)
	}

	// search: coins only (the pair and the share found by the same text are left out)
	var found []map[string]any
	if code := x.getJSON("/api/v1/crypto/search?q=BTC", &found); code != 200 || len(found) != 1 || found[0]["symbol"] != "BTC" || found[0]["market"] != "CRYPTO" {
		t.Fatalf("search %d %v", code, found)
	}
	if code, _, _ := x.do("GET", "/api/v1/crypto/search", ""); code != 400 {
		t.Fatalf("search without q %d", code)
	}

	if code, _, _ := x.do("DELETE", "/api/v1/crypto/watchlist/100000", ""); code != 403 {
		t.Fatalf("remove without CSRF %d", code)
	}
	if code, m, _ := x.do("DELETE", "/api/v1/crypto/watchlist/100000?accountId="+x.acct, "", csrf...); code != 204 {
		t.Fatalf("remove %d %v", code, m)
	}
	if code := x.getJSON("/api/v1/crypto/watchlist", &items); code != 200 || len(items) != 0 {
		t.Fatalf("after remove %d %v", code, items)
	}
}

func TestCryptoAskEndpoint(t *testing.T) {
	x, r := newCryptoTC(t)
	csrf := x.csrfHdr()
	if code, m, _ := x.do("POST", "/api/v1/crypto/ask", `{"question":"the largest coins"}`, csrf...); code != 400 || m["missing"] != "llm_profile" {
		t.Fatalf("without a profile %d %v", code, m)
	}
	if code, _, _ := x.do("POST", "/api/v1/llm/profiles", `{"name":"Claude","provider":"anthropic","model":"","baseUrl":"","timeoutSeconds":0,"inputPricePerMTok":"3","outputPricePerMTok":"15","apiKey":"sk-ant-0123456789"}`, csrf...); code != 201 {
		t.Fatalf("profile %d", code)
	}
	if code, _, _ := x.do("POST", "/api/v1/crypto/ask", `{"question":"the largest coins"}`); code != 403 {
		t.Fatalf("ask without CSRF %d", code)
	}
	code, m, _ := x.do("POST", "/api/v1/crypto/ask", `{"question":"the largest coins"}`, csrf...)
	if code != 202 || m["state"] != "running" || m["question"] != "the largest coins" {
		t.Fatalf("ask %d %v", code, m)
	}
	id := m["id"].(string)
	ans := x.cryptoAskResult(t, id)
	coins, _ := ans["shares"].([]any)
	if len(coins) != 1 || r.crypto != 1 {
		t.Fatalf("answer %v (crypto calls %d)", ans, r.crypto)
	}
	if in := coins[0].(map[string]any)["instrument"].(map[string]any); in["symbol"] != "BTC" || in["market"] != "CRYPTO" || in["instrumentId"] != float64(cryptoBTC) {
		t.Fatalf("coin %v", coins[0])
	}
	// kept apart from the share watchlist's questions; nothing was added
	var js []map[string]any
	if code := x.getJSON("/api/v1/instruments/ask", &js); code != 200 || len(js) != 0 {
		t.Fatalf("share questions %d %v", code, js)
	}
	var items []map[string]any
	if code := x.getJSON("/api/v1/crypto/watchlist", &items); code != 200 || len(items) != 0 {
		t.Fatalf("a question added a coin: %v", items)
	}
}

// cryptoAskResult polls the crypto question list until the job has ended and returns its answer.
func (x *agentTC) cryptoAskResult(t *testing.T, id string) map[string]any {
	t.Helper()
	for range 250 {
		var js []map[string]any
		if code := x.getJSON("/api/v1/crypto/ask", &js); code != 200 {
			t.Fatalf("list %d", code)
		}
		for _, j := range js {
			if j["id"] == id && j["state"] != "running" {
				if j["answer"] == nil {
					t.Fatalf("ended job %v", j)
				}
				return j["answer"].(map[string]any)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("question %s did not end", id)
	return nil
}

func TestCryptoLeverEndpoints(t *testing.T) {
	x, _ := newCryptoTC(t)
	csrf := x.csrfHdr()
	key := x.apiKey(t)
	if code, m, _ := x.do("GET", "/api/v1/crypto/lever", ""); code != 200 || m["on"] != false || m["canEdit"] != true || m["accountId"] != x.acct {
		t.Fatalf("lever %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", "/api/v1/crypto/lever", `{"on":true}`); code != 403 {
		t.Fatalf("without CSRF %d %v", code, m)
	}
	// an API key may read it, never switch it (the long-exit lever's rule)
	if code, body := x.bearer("GET", "/api/v1/crypto/lever", "", key); code != 200 || !strings.Contains(body, `"canEdit":false`) {
		t.Fatalf("read with a key %d %s", code, body)
	}
	if code, body := x.bearer("PUT", "/api/v1/crypto/lever", `{"on":true}`, key); code != 403 {
		t.Fatalf("switch with a key %d %s", code, body)
	}
	if code, m, _ := x.do("PUT", "/api/v1/crypto/lever?accountId="+x.acct, `{"on":true}`, csrf...); code != 200 || m["on"] != true {
		t.Fatalf("on %d %v", code, m)
	}
	if code, m, _ := x.do("GET", "/api/v1/crypto/lever", ""); code != 200 || m["on"] != true {
		t.Fatalf("after on %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", "/api/v1/crypto/lever", `{"on":false}`, csrf...); code != 200 || m["on"] != false {
		t.Fatalf("off %d %v", code, m)
	}
}

func TestCryptoRiskLimitsRoundTrip(t *testing.T) {
	x, _ := newCryptoTC(t)
	csrf := x.csrfHdr()
	if code, m, _ := x.do("GET", "/api/v1/risk/limits", ""); code != 200 || m["maxCryptoBp"] != 0.0 {
		t.Fatalf("limits %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", cryptoLimits, csrf...); code != 200 || m["maxCryptoBp"] != 1000.0 || m["preset"] != "custom" {
		t.Fatalf("set %d %v", code, m)
	}
	if code, m, _ := x.do("GET", "/api/v1/risk/limits", ""); code != 200 || m["maxCryptoBp"] != 1000.0 {
		t.Fatalf("read back %d %v", code, m)
	}
	// above the hard maximum (100 %)
	bad := strings.Replace(cryptoLimits, `"maxCryptoBp":1000`, `"maxCryptoBp":10001`, 1)
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", bad, csrf...); code != 400 {
		t.Fatalf("too high %d %v", code, m)
	}
	// a preset alone, with a crypto cap: refused (a preset sets its own)
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", `{"preset":"medium","maxCryptoBp":500}`, csrf...); code != 400 {
		t.Fatalf("preset with a cap %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", `{"preset":"medium"}`, csrf...); code != 200 || m["maxCryptoBp"] != 1000.0 || m["preset"] != "medium" {
		t.Fatalf("preset %d %v", code, m)
	}
	code, m, _ := x.do("GET", "/api/v1/risk/presets", "")
	if code != 200 {
		t.Fatalf("presets %d %v", code, m)
	}
	want := map[string]float64{"low": 0, "low_medium": 0, "medium": 1000, "medium_high": 1500, "high": 2000}
	for _, p := range m["presets"].([]any) {
		pm := p.(map[string]any)
		if pm["maxCryptoBp"] != want[pm["id"].(string)] {
			t.Fatalf("preset %v", pm)
		}
	}
	// a custom set without the cap (an older client) is 0: no crypto
	old := strings.Replace(cryptoLimits, `,"maxCryptoBp":1000`, ``, 1)
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", old, csrf...); code != 200 || m["maxCryptoBp"] != 0.0 {
		t.Fatalf("without the cap %d %v", code, m)
	}
}

// readyCrypto sets limits with a crypto cap, reconciles, switches the lever on and adds BTC.
func (x *agentTC) readyCrypto(t *testing.T) {
	t.Helper()
	csrf := x.csrfHdr()
	if code, m, _ := x.do("PUT", "/api/v1/risk/limits", cryptoLimits, csrf...); code != 200 {
		t.Fatalf("limits %d %v", code, m)
	}
	if code, m, _ := x.do("POST", "/api/v1/agent/reconcile", "", csrf...); code != 200 || m["ok"] != true {
		t.Fatalf("reconcile %d %v", code, m)
	}
	if code, m, _ := x.do("PUT", "/api/v1/crypto/lever", `{"on":true}`, csrf...); code != 200 {
		t.Fatalf("lever %d %v", code, m)
	}
	if code, m, _ := x.do("POST", "/api/v1/crypto/watchlist", `{"instrumentId":100000}`, csrf...); code != 201 {
		t.Fatalf("add BTC %d %v", code, m)
	}
}

func TestCryptoAgentEndpointsLifecycle(t *testing.T) {
	x, _ := newCryptoTC(t)
	csrf := x.csrfHdr()

	// the crypto block on the agent panel: stopped, and what is missing to start
	code, m, _ := x.do("GET", "/api/v1/agent", "")
	if code != 200 {
		t.Fatalf("agent %d %v", code, m)
	}
	c := m["crypto"].(map[string]any)
	if c["available"] != true || c["state"] != "stopped" || c["lever"] != false || c["coins"] != 0.0 || c["capBp"] != 0.0 ||
		c["resetPhrase"] != "RESET CRYPTO Main demo" || !strings.Contains(c["learning"].(string), "Learning is off for crypto") {
		t.Fatalf("crypto %v", c)
	}
	var missing []string
	for _, it := range c["missing"].([]any) {
		missing = append(missing, it.(map[string]any)["what"].(string))
	}
	if strings.Join(missing, ",") != "trading_budget,reconcile,crypto_lever,crypto_coin,crypto_cap" {
		t.Fatalf("missing %v", missing)
	}
	if ctl := c["controls"].(map[string]any); ctl["start"] != true || ctl["kill"] != true || ctl["reset"] != true {
		t.Fatalf("controls %v", ctl)
	}

	run := func(steps []agentStep) {
		t.Helper()
		for _, s := range steps {
			code, m, _ := x.do(s.method, s.path, s.body, s.hdr...)
			if code != s.code || (s.state != "" && (m["state"] != s.state || m["kind"] != "crypto")) {
				t.Fatalf("%s: %d %v", s.name, code, m)
			}
		}
	}
	run([]agentStep{
		{"start without CSRF", "POST", "/api/v1/agent/crypto/start", "", nil, 403, ""},
		{"start without a budget", "POST", "/api/v1/agent/crypto/start", "", csrf, 422, ""},
	})
	x.readyCrypto(t)
	run([]agentStep{
		{"start", "POST", "/api/v1/agent/crypto/start", "", csrf, 200, "running"},
		{"pause", "POST", "/api/v1/agent/crypto/pause", "", csrf, 200, "paused"},
		{"start a paused agent", "POST", "/api/v1/agent/crypto/start", "", csrf, 200, "running"},
		{"stop", "POST", "/api/v1/agent/crypto/stop", "", csrf, 200, "stopped"},
		{"pause a stopped agent", "POST", "/api/v1/agent/crypto/pause", "", csrf, 409, ""},
		{"kill without CSRF", "POST", "/api/v1/agent/crypto/kill", "", nil, 403, ""},
		{"kill with an unknown field", "POST", "/api/v1/agent/crypto/kill", `{"bogus":1}`, csrf, 400, ""},
		{"kill", "POST", "/api/v1/agent/crypto/kill", `{"reason":"test"}`, csrf, 200, ""},
		{"start while killed", "POST", "/api/v1/agent/crypto/start", "", csrf, 409, ""},
		{"reset with the account's phrase", "POST", "/api/v1/agent/crypto/reset", `{"confirm":"RESET Main demo"}`, csrf, 422, ""},
		{"reset without CSRF", "POST", "/api/v1/agent/crypto/reset", `{"confirm":"RESET CRYPTO Main demo"}`, nil, 403, ""},
		{"reset", "POST", "/api/v1/agent/crypto/reset", `{"confirm":"RESET CRYPTO Main demo"}`, csrf, 200, "stopped"},
		{"reset when not killed", "POST", "/api/v1/agent/crypto/reset", `{"confirm":"RESET CRYPTO Main demo"}`, csrf, 409, ""},
		{"unknown account", "POST", "/api/v1/agent/crypto/stop?accountId=nope", "", csrf, 404, ""},
	})

	// the crypto kill left the share agent and the account's kill switch alone
	code, m, _ = x.do("GET", "/api/v1/agent", "")
	if code != 200 || m["killed"] != false || m["state"] != "stopped" || m["crypto"].(map[string]any)["killed"] != false {
		t.Fatalf("after the crypto kill and reset %d %v", code, m)
	}
	// the agent cards carry the same block
	var cards []map[string]any
	if code := x.getJSON("/api/v1/agents", &cards); code != 200 || len(cards) != 1 {
		t.Fatalf("cards %d %v", code, cards)
	}
	if cc := cards[0]["crypto"].(map[string]any); cc["lever"] != true || cc["coins"] != 1.0 || cc["capBp"] != 1000.0 || len(cc["missing"].([]any)) != 0 {
		t.Fatalf("card crypto %v", cc)
	}
	// the live view and the health name the crypto agent's state
	if code, body := x.bearer("GET", "/api/v1/system/health", "", x.apiKey(t)); (code != 200 && code != 503) || !strings.Contains(body, `"cryptoAgentState":"stopped"`) {
		t.Fatalf("health %d %s", code, body)
	}
	if x.b.Opens != 0 {
		t.Fatalf("an order was opened: %d", x.b.Opens)
	}
}

func TestCryptoAgentAPIKeysMayKillPauseStopButNeverStartOrReset(t *testing.T) {
	x, _ := newCryptoTC(t)
	x.readyCrypto(t)
	key := x.apiKey(t)
	code, body := x.bearer("GET", "/api/v1/agent", "", key)
	var panel struct {
		Crypto CryptoAgent `json:"crypto"`
	}
	if err := json.Unmarshal([]byte(body), &panel); code != 200 || err != nil {
		t.Fatalf("agent with a key %d %s", code, body)
	}
	if ctl := panel.Crypto.Controls; ctl.Start || ctl.Reset || !ctl.Kill || !ctl.Pause || !ctl.Stop {
		t.Fatalf("crypto controls with a key %+v", ctl)
	}
	if code, body := x.bearer("POST", "/api/v1/agent/crypto/start", "", key); code != 403 {
		t.Fatalf("start with a key %d %s", code, body)
	}
	if code, m, _ := x.do("POST", "/api/v1/agent/crypto/start", "", x.csrfHdr()...); code != 200 {
		t.Fatalf("start in the web UI %d %v", code, m)
	}
	for _, s := range []struct {
		path, body string
		code       int
		want       string
	}{
		{"/api/v1/agent/crypto/pause", "", 200, `"state":"paused"`},
		{"/api/v1/agent/crypto/stop", "", 200, `"state":"stopped"`},
		{"/api/v1/agent/crypto/kill", `{"reason":"from a script"}`, 200, `"already":false`},
		{"/api/v1/agent/crypto/kill", "", 200, `"already":true`},
		{"/api/v1/agent/crypto/reset", `{"confirm":"RESET CRYPTO Main demo"}`, 403, ""},
	} {
		if code, body := x.bearer("POST", s.path, s.body, key); code != s.code || !strings.Contains(body, s.want) {
			t.Fatalf("%s with a key: %d %s", s.path, code, body)
		}
	}
	if code, m, _ := x.do("POST", "/api/v1/agent/crypto/reset", `{"confirm":"RESET CRYPTO Main demo"}`, x.csrfHdr()...); code != 200 {
		t.Fatalf("reset in the web UI %d %v", code, m)
	}
}

func TestCryptoAgentRolesAndRealAccounts(t *testing.T) {
	x, _ := newCryptoTC(t)
	x.readyCrypto(t)
	csrf := x.csrfHdr()
	// a real account without the real-money conditions (here the deployment opt-in): the crypto
	// agent cannot start there (D98 lifted only the crypto refusal; 403 as for the share agent)
	code, m, _ := x.do("POST", "/api/v1/accounts", `{"name":"Real","mode":"real"}`, csrf...)
	if code != 201 {
		t.Fatalf("create real %d %v", code, m)
	}
	realID := m["id"].(string)
	x.keys(t, realID)
	code, m, _ = x.do("GET", "/api/v1/agent?accountId="+realID, "")
	c := m["crypto"].(map[string]any)
	if code != 200 || c["controls"].(map[string]any)["start"] != false || !strings.Contains(c["controls"].(map[string]any)["startBlockedReason"].(string), "CACTUSTRADE_REAL_TRADING") ||
		c["missing"].([]any)[0].(map[string]any)["what"] != "crypto_real" {
		t.Fatalf("real crypto agent %d %v", code, c)
	}
	if code, m, _ := x.do("POST", "/api/v1/agent/crypto/start?accountId="+realID, "", csrf...); code != 403 {
		t.Fatalf("start real crypto %d %v", code, m)
	}

	// a viewer with trade access may look and use the crypto watchlist, not control the agent
	x.createUser("vi", "vi long password", "viewer")
	if code, m, _ := x.do("PUT", "/api/v1/accounts/"+x.acct+"/shares", `{"username":"vi","access":"trade"}`, csrf...); code != 204 && code != 200 {
		t.Fatalf("share %d %v", code, m)
	}
	x.c.Jar, _ = cookiejar.New(nil)
	x.login("vi", "vi long password")
	code, m, _ = x.do("GET", "/api/v1/agent?accountId="+x.acct, "")
	if code != 200 {
		t.Fatalf("viewer agent %d %v", code, m)
	}
	for k, v := range m["crypto"].(map[string]any)["controls"].(map[string]any) {
		if k != "startBlockedReason" && v != false {
			t.Fatalf("viewer crypto control %s = %v", k, v)
		}
	}
	for _, p := range []string{"start", "pause", "stop", "kill"} {
		if code, m, _ := x.do("POST", "/api/v1/agent/crypto/"+p+"?accountId="+x.acct, "", x.csrfHdr()...); code != 403 {
			t.Fatalf("viewer %s %d %v", p, code, m)
		}
	}
	if code, m, _ := x.do("PUT", "/api/v1/crypto/lever?accountId="+x.acct, `{"on":false}`, x.csrfHdr()...); code != 403 {
		t.Fatalf("viewer lever %d %v", code, m)
	}
	var items []map[string]any
	if code := x.getJSON("/api/v1/crypto/watchlist?accountId="+x.acct, &items); code != 200 || len(items) != 1 {
		t.Fatalf("viewer crypto watchlist %d %v", code, items)
	}
}

// TestCryptoOnTrading212: no crypto on Trading 212 — every crypto route refuses (400) and the
// agent panel says why.
func TestCryptoOnTrading212(t *testing.T) {
	x := newAgentTCWith(t, func(d *app.Deps) {
		d.T212 = &fakes.T212Sim{Currency: "GBP", Cash: 500_000, Now: d.Clock.Now}
		d.Market = cryptoMarket()
	})
	csrf := x.csrfHdr()
	code, m, _ := x.do("POST", "/api/v1/accounts", `{"name":"Practice","mode":"demo","platform":"trading212"}`, csrf...)
	if code != 201 {
		t.Fatalf("create %d %v", code, m)
	}
	pr := m["id"].(string)
	x.keys(t, pr)
	q := "?accountId=" + pr
	for _, s := range []struct{ method, path, body string }{
		{"GET", "/api/v1/crypto/watchlist" + q, ""},
		{"POST", "/api/v1/crypto/watchlist" + q, `{"instrumentId":100000}`},
		{"DELETE", "/api/v1/crypto/watchlist/100000" + q, ""},
		{"GET", "/api/v1/crypto/search" + q + "&q=BTC", ""},
		{"GET", "/api/v1/crypto/ask" + q, ""},
		{"POST", "/api/v1/crypto/ask" + q, `{"question":"the largest coins"}`},
		{"PUT", "/api/v1/crypto/lever" + q, `{"on":true}`},
		{"POST", "/api/v1/agent/crypto/start" + q, ""},
		{"POST", "/api/v1/agent/crypto/kill" + q, ""},
	} {
		if code, m, _ := x.do(s.method, s.path, s.body, csrf...); code != 400 {
			t.Fatalf("%s %s: %d %v", s.method, s.path, code, m)
		}
	}
	if code, m, _ := x.do("GET", "/api/v1/crypto/lever"+q, ""); code != 200 || m["canEdit"] != false || m["on"] != false {
		t.Fatalf("lever %d %v", code, m)
	}
	code, m, _ = x.do("GET", "/api/v1/agent"+q, "")
	c := m["crypto"].(map[string]any)
	if code != 200 || c["available"] != false || c["missing"].([]any)[0].(map[string]any)["what"] != "crypto_platform" {
		t.Fatalf("crypto on Trading 212 %d %v", code, c)
	}
}

// TestCryptoInTheContract: the asset class, the CRYPTO market and the crypto agent's state on
// the wire (orders, live positions, the invested-by-exchange row, ticks).
func TestCryptoInTheContract(t *testing.T) {
	o := toOrder(app.OrderView{Order: domain.Order{RequestID: "r1", Kind: domain.OrderOpen, Direction: domain.Long, Instrument: cryptoBTC, Asset: domain.AssetCrypto}, Symbol: "BTC", Market: domain.MarketCrypto})
	if o.Asset == nil || *o.Asset != AssetClassCrypto || o.Market != "CRYPTO" || o.KindLabel != "Buy BTC (crypto)" {
		t.Fatalf("crypto order = %+v", o)
	}
	if o := toOrder(app.OrderView{Order: domain.Order{RequestID: "r2", Kind: domain.OrderOpen, Direction: domain.Long}}); o.Asset == nil || *o.Asset != AssetClassShare {
		t.Fatalf("share order = %+v", o)
	}
	xs := toLiveSnapshot(app.LiveSnapshot{
		CryptoState: domain.AgentRunning,
		Exchanges:   []domain.ExchangeInvested{{Market: domain.MarketCrypto, Trades: 1, Traded: 1_000, Positions: 1, Open: 990}},
		Positions:   []app.LivePosition{{Position: domain.Position{ID: 1, Long: true, Asset: domain.AssetCrypto}, Market: domain.MarketCrypto, Ours: true}},
	})
	if xs.CryptoState == nil || *xs.CryptoState != AgentStateRunning || xs.Positions[0].Asset == nil || *xs.Positions[0].Asset != AssetClassCrypto ||
		xs.Positions[0].Market != MarketCRYPTO {
		t.Fatalf("snapshot = %+v", xs)
	}
	if e := (*xs.Exchanges)[0]; e.Market != "CRYPTO" || e.Exchange != domain.MarketCrypto.Label() || e.Exchange == "" {
		t.Fatalf("crypto row = %+v", e)
	}
	tk := toLiveTick(app.TickSummary{CryptoSkipped: "the crypto lever is off", Shares: []app.TickShare{{Kind: domain.AgentCrypto, Symbol: "BTC"}, {Symbol: "AAPL"}}})
	if tk.CryptoSkipped == nil || *tk.CryptoSkipped != "the crypto lever is off" || tk.Shares[0].Kind == nil || *tk.Shares[0].Kind != AgentKindCrypto || tk.Shares[1].Kind != nil {
		t.Fatalf("tick = %+v", tk)
	}
	// a coin's stop bounds (eToro's minimum is shown per coin); none for a share without them
	w := toWatchItem(domain.WatchItem{Eligibility: domain.Eligibility{RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}}})
	if w.Eligibility.LongStopMinBp == nil || *w.Eligibility.LongStopMinBp != 1_000 || w.Eligibility.LongStopMaxBp == nil || *w.Eligibility.LongStopMaxBp != 10_000 {
		t.Fatalf("coin eligibility = %+v", w.Eligibility)
	}
	if w := toWatchItem(domain.WatchItem{Eligibility: domain.Eligibility{RealLong: true}}); w.Eligibility.LongStopMinBp != nil || w.Eligibility.LongStopMaxBp != nil {
		t.Fatalf("share eligibility = %+v", w.Eligibility)
	}
	if optAsset("bogus") != nil {
		t.Fatal("an unknown asset class was named")
	}
}

// TestCryptoStopRoutesNeverThrottled: stopping the crypto agent must always work (CLAUDE.md
// §2.6), like the share agent's kill, pause and stop; starting and resetting are mutations.
func TestCryptoStopRoutesNeverThrottled(t *testing.T) {
	for _, tt := range []struct {
		pattern string
		want    rateClass
	}{
		{"POST /api/v1/agent/crypto/kill", classNever},
		{"POST /api/v1/agent/crypto/pause", classNever},
		{"POST /api/v1/agent/crypto/stop", classNever},
		{"POST /api/v1/agent/crypto/start", classMutation},
		{"POST /api/v1/agent/crypto/reset", classMutation},
		{"PUT /api/v1/crypto/lever", classMutation},
		{"GET /api/v1/crypto/watchlist", classRead},
	} {
		method, path, _ := strings.Cut(tt.pattern, " ")
		if got := classify(method, path, tt.pattern); got != tt.want {
			t.Fatalf("%s: %v, want %v", tt.pattern, got, tt.want)
		}
	}
}

// TestByAssetInTheContract (R98): the shares-vs-crypto rows reach the contract, with each
// agent's state; the unknown row has none.
func TestByAssetInTheContract(t *testing.T) {
	xs := toLiveSnapshot(app.LiveSnapshot{ByAsset: []domain.AssetSplit{
		{Asset: domain.AssetShare, Agent: domain.AgentRunning, Positions: 2, Invested: 3_000, Value: 3_100, Unrealised: 100, Trades: 1, Traded: 1_500},
		{
			Asset: domain.AssetCrypto, Agent: domain.AgentStopped, Positions: 1, Invested: 1_000, Value: 900, Unrealised: -100, PnLUnknown: 1,
			Since: time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC), Refused: 18, RefusedReason: "disallowed",
		},
		{Asset: domain.AssetUnknown, Trades: 1, Traded: 50},
	}})
	if xs.ByAsset == nil || len(*xs.ByAsset) != 3 {
		t.Fatalf("by asset = %+v", xs.ByAsset)
	}
	rows := *xs.ByAsset
	if r := rows[0]; r.Asset != "share" || r.AgentState == nil || *r.AgentState != AgentStateRunning ||
		r.Positions != 2 || r.InvestedCents != 3_000 || r.ValueCents != 3_100 || r.UnrealisedCents != 100 || r.Trades != 1 || r.TradedCents != 1_500 {
		t.Fatalf("share row = %+v", r)
	}
	if r := rows[1]; r.Asset != "crypto" || r.AgentState == nil || *r.AgentState != AgentStateStopped || r.PnlUnknown != 1 || r.UnrealisedCents != -100 ||
		r.Refused != 18 || r.RefusedReason == nil || *r.RefusedReason != "disallowed" {
		t.Fatalf("crypto row = %+v", r)
	}
	// The risk day that starts at 22:00 UTC on 5 Dec is 6 Dec (owner's screenshot, 2026-12-06:
	// the tile said "Sat, 5 Dec" on Sunday).
	if r := rows[1]; r.Day == nil || r.Day.Format(time.DateOnly) != "2026-12-06" {
		t.Fatalf("crypto day = %v", r.Day)
	}
	if rows[2].Day != nil {
		t.Fatal("a day without Since")
	}
	if r := rows[2]; r.Asset != "unknown" || r.AgentState != nil {
		t.Fatalf("unknown row = %+v", r)
	}
	if toLiveSnapshot(app.LiveSnapshot{}).ByAsset != nil {
		t.Fatal("rows without a split")
	}
}
