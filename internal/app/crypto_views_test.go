package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// R96 96.13: the views of the crypto agent (agent cards and panel, deploy check, trading
// light, live snapshot, statements, learning).

func (x *execEnv) checkDeploy(t *testing.T) DeployCheck {
	t.Helper()
	c, err := CheckDeploy(x.ctx, x.store, x.svc.d.Calendar, x.clock)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDeployCheckCryptoRunning: a running crypto agent holds a deploy back while the crypto
// session is open or it holds a crypto position, even with the share agent stopped; a paused
// one with nothing in flight does not; what cannot be read counts as trading.
func TestDeployCheckCryptoRunning(t *testing.T) {
	ce := newCryptoTickEnv(t) // both agents running, 15:00:05 UTC on a Monday
	if _, err := ce.svc.StopAgent(ce.ctx, ce.admin, ce.a.ID); err != nil {
		t.Fatal(err)
	}
	c := ce.checkDeploy(t)
	if !c.Busy || len(c.Reasons) != 1 || !strings.Contains(c.Reasons[0], "the crypto agent is running and the CRYPTO session is open until 22:00 UTC") {
		t.Fatalf("crypto running in session = %+v", c)
	}
	// 22:30 UTC: the crypto session is over, nothing open
	ce.clock.Advance(7*time.Hour + 30*time.Minute)
	if c := ce.checkDeploy(t); c.Busy {
		t.Fatalf("crypto running, session over = %+v", c)
	}
	// an open crypto position holds it back after the session
	ce.openAsset(t, instBTC, domain.AssetCrypto)
	if c := ce.checkDeploy(t); !c.Busy || !strings.Contains(c.Reasons[0], "the crypto agent is running with 1 open crypto position") {
		t.Fatalf("open crypto position = %+v", c)
	}
	// paused, nothing in flight: a deploy may go ahead (as for the share agent)
	if _, err := ce.svc.PauseAgentKind(ce.ctx, ce.admin, ce.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	if c := ce.checkDeploy(t); c.Busy {
		t.Fatalf("crypto paused = %+v", c)
	}
	ce.setCryptoAgent(t, domain.AgentRunning)
	// fail closed: the crypto agent's state, the calendar
	broken := failingKeyStore{Store: ce.store, key: agentStateKeyOf(ce.a.ID, domain.AgentCrypto)}
	if c, err := CheckDeploy(ce.ctx, broken, ce.svc.d.Calendar, ce.clock); err != nil || !c.Busy || !strings.Contains(c.Reasons[0], "crypto agent's state cannot be read") {
		t.Fatalf("unreadable crypto state = %+v %v", c, err)
	}
	pos := ce.agentPositions(t)[0]
	pos.ClosedAt = ce.clock.Now()
	if err := ce.store.AgentPositions().Update(ce.ctx, pos); err != nil {
		t.Fatal(err)
	}
	if c, err := CheckDeploy(ce.ctx, ce.store, brokenCalendar{}, ce.clock); err != nil || !c.Busy || !strings.Contains(c.Reasons[0], "the CRYPTO session cannot be read") {
		t.Fatalf("broken calendar = %+v %v", c, err)
	}
	if c, err := CheckDeploy(ce.ctx, ce.store, nil, ce.clock); err != nil || !c.Busy || !strings.Contains(c.Reasons[0], "crypto agent is running and there is no market calendar") {
		t.Fatalf("no calendar = %+v %v", c, err)
	}
	// stopped: nothing holds the deploy back
	if _, err := ce.svc.StopAgentKind(ce.ctx, ce.admin, ce.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	if c := ce.checkDeploy(t); c.Busy {
		t.Fatalf("both stopped = %+v", c)
	}
}

// TestDeployCheckCryptoOrderInFlight: a crypto order not final holds the deploy back with both
// agents stopped, and is named as crypto.
func TestDeployCheckCryptoOrderInFlight(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoCoin(t)
	if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	ae.clock.Advance(7 * time.Hour) // 22:00 UTC: every session over
	if c := ae.checkDeploy(t); c.Busy {
		t.Fatalf("idle = %+v", c)
	}
	ae.pendingAsset(t, instBTC, domain.AssetCrypto)
	c := ae.checkDeploy(t)
	if !c.Busy || !strings.Contains(c.Reasons[0], "1 order still in flight (1 crypto)") {
		t.Fatalf("crypto order in flight = %+v", c)
	}
}

func missingCodes(items []CryptoMissingItem) []CryptoMissing {
	out := []CryptoMissing{}
	for _, m := range items {
		out = append(out, m.What)
	}
	return out
}

// cryptoCard is the agent card of account id.
func (ae *agentEnv) cryptoCard(t *testing.T, p Principal, id string) AgentCard {
	t.Helper()
	cards, err := ae.svc.AgentCards(ae.ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.Account.ID == id {
			return c
		}
	}
	t.Fatalf("no card for %s", id)
	return AgentCard{}
}

// TestAgentCardsCrypto: each card carries its account's crypto agent: state, controls and what
// is missing to start it, in cryptoStartable's order, with whether the caller may fix it.
func TestAgentCardsCrypto(t *testing.T) {
	ae := newAgentEnv(t) // "Demo": the share agent running
	c := ae.cryptoCard(t, ae.admin, ae.a.ID).Crypto
	if !c.Available || c.State != domain.AgentStopped || c.Killed || c.Lever || c.Cap != 0 || c.Coins != 0 || c.ResetPhrase != "RESET CRYPTO Demo" ||
		c.Learning != msgCryptoLearning || c.LastRound != nil || c.StartBlocked != "" ||
		c.Controls != (CryptoControls{Start: true, Pause: true, Stop: true, Kill: true, Reset: true}) {
		t.Fatalf("fresh crypto block = %+v", c)
	}
	if got := missingCodes(c.Missing); !slices.Equal(got, []CryptoMissing{CryptoMissingLever, CryptoMissingCoin, CryptoMissingCap}) ||
		slices.ContainsFunc(c.Missing, func(m CryptoMissingItem) bool { return !m.CanFix || m.Text == "" }) {
		t.Fatalf("fresh missing = %+v", c.Missing)
	}
	// everything set: nothing missing; running: still nothing
	ae.cryptoReady(t)
	c = ae.cryptoCard(t, ae.admin, ae.a.ID).Crypto
	if len(c.Missing) != 0 || !c.Lever || c.Cap != 1_000 || c.Coins != 1 {
		t.Fatalf("ready = %+v", c)
	}
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	ae.openAsset(t, instBTC, domain.AssetCrypto)
	ae.openPosition(t, instNYSE, domain.Long)
	card := ae.cryptoCard(t, ae.admin, ae.a.ID)
	if c := card.Crypto; c.State != domain.AgentRunning || c.StateSince.IsZero() || len(c.Missing) != 0 || c.OpenPositions != 1 || card.OpenPositions != 2 {
		t.Fatalf("running = %+v (card positions %d)", c, card.OpenPositions)
	}
	// the panel shows the same block
	v, err := ae.svc.AgentStatusView(ae.ctx, ae.admin, ae.a.ID)
	if err != nil || v.Crypto.Controls != card.Crypto.Controls || v.Crypto.State != domain.AgentRunning || v.Crypto.OpenPositions != 1 {
		t.Fatalf("panel crypto = %+v %v", v.Crypto, err)
	}
	// killed: an admin in a web session may reset it; a viewer may fix nothing
	if _, err := ae.svc.KillCrypto(ae.ctx, ae.admin, ae.a.ID, "test"); err != nil {
		t.Fatal(err)
	}
	c = ae.cryptoCard(t, ae.admin, ae.a.ID).Crypto
	if !c.Killed || c.State != domain.AgentKilled || !slices.Equal(missingCodes(c.Missing), []CryptoMissing{CryptoMissingKilled}) || !c.Missing[0].CanFix {
		t.Fatalf("killed = %+v", c)
	}
	vi := ae.shared(t, "vi", domain.RoleViewer, domain.AccessTrade)
	c = ae.cryptoCard(t, vi, ae.a.ID).Crypto
	if c.Controls != (CryptoControls{}) || c.Missing[0].CanFix || c.StartBlocked != "" {
		t.Fatalf("viewer = %+v", c)
	}
	// an API key: no start, no reset (both need a web session)
	c = ae.cryptoCard(t, apiKey(ae.admin), ae.a.ID).Crypto
	if c.Controls != (CryptoControls{Pause: true, Stop: true, Kill: true}) || c.Missing[0].CanFix {
		t.Fatalf("API key = %+v", c)
	}
	// the account's kill switch is shown as well
	if err := ae.svc.trip(ae.ctx, ae.a, "test", ""); err != nil {
		t.Fatal(err)
	}
	if got := missingCodes(ae.cryptoCard(t, ae.admin, ae.a.ID).Crypto.Missing); !slices.Equal(got, []CryptoMissing{CryptoMissingKill, CryptoMissingKilled}) {
		t.Fatalf("both kills = %v", got)
	}

	// another demo account: the share agent's needs first, then the crypto ones
	second := ae.account(t, "Second", domain.ModeDemo)
	if got := missingCodes(ae.cryptoCard(t, ae.admin, second.ID).Crypto.Missing); !slices.Equal(got, []CryptoMissing{
		CryptoMissingBudget, CryptoMissingRecon, CryptoMissingLever, CryptoMissingCoin, CryptoMissingCap,
	}) {
		t.Fatalf("second = %v", got)
	}
	// a real-money account (D98): gated by the real-money conditions as the share agent is,
	// here the deployment opt-in, and not fixable from the card
	realAcct := ae.account(t, "Real", domain.ModeReal)
	c = ae.cryptoCard(t, ae.admin, realAcct.ID).Crypto
	if c.Controls.Start || !strings.Contains(c.StartBlocked, "CACTUSTRADE_REAL_TRADING") || len(c.Missing) == 0 || c.Missing[0].What != CryptoMissingReal ||
		c.Missing[0].CanFix || !strings.Contains(c.Missing[0].Text, "Real money:") {
		t.Fatalf("real = %+v", c)
	}
	// Trading 212: no crypto agent at all
	t212, err := ae.svc.CreateAccountOn(ae.ctx, ae.admin, domain.PlatformTrading212, "T212", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	c = ae.cryptoCard(t, ae.admin, t212.ID).Crypto
	if c.Available || c.Controls != (CryptoControls{}) || !slices.Equal(missingCodes(c.Missing), []CryptoMissing{CryptoMissingPlatform}) || c.Learning != "" {
		t.Fatalf("Trading 212 = %+v", c)
	}
	// the agent loop not running blocks the start
	ae.svc.SetAgentLoop(false)
	if c := ae.cryptoCard(t, ae.admin, second.ID).Crypto; c.Controls.Start || c.StartBlocked != msgLoopDown {
		t.Fatalf("loop down = %+v", c)
	}
}

// TestHealthRoundPerKind: the trading light keeps the share agent's round and the crypto
// agent's apart: each counts its own instruments, entries and errors, and a tick in which the
// crypto pass did not run leaves the crypto round as it was.
func TestHealthRoundPerKind(t *testing.T) {
	ce := newCryptoTickEnv(t)
	tr := ce.tick(t)
	if !tr.CryptoPass || tr.Entries != 2 {
		t.Fatalf("trace = %+v", tr)
	}
	card := ce.cryptoCard(t, ce.admin, ce.a.ID)
	if r := card.LastRound; r == nil || r.Checked != 1 || r.Entries != 1 || r.InSession != 1 || r.Skipped != "" || !r.At.Equal(tr.At) {
		t.Fatalf("share round = %+v", r)
	}
	first := card.Crypto.LastRound
	if first == nil || first.Checked != 1 || first.Entries != 1 || first.InSession != 1 || first.Skipped != "" || !first.At.Equal(tr.At) {
		t.Fatalf("crypto round = %+v", first)
	}
	if _, h := ce.health(t); h.CryptoAgentState != domain.AgentRunning || h.AgentState != domain.AgentRunning {
		t.Fatalf("health = %+v", h)
	}
	// the crypto agent paused: its pass does not run, its round stays
	if _, err := ce.svc.PauseAgentKind(ce.ctx, ce.admin, ce.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	ce.clock.Advance(5 * time.Minute)
	tr = ce.tick(t)
	card = ce.cryptoCard(t, ce.admin, ce.a.ID)
	if tr.CryptoPass || !card.LastRound.At.Equal(tr.At) || !card.Crypto.LastRound.At.Equal(first.At) {
		t.Fatalf("paused crypto: share %+v, crypto %+v", card.LastRound, card.Crypto.LastRound)
	}
	// only the crypto agent runs: the share round says why it did nothing, the crypto one ran
	ce.setCryptoAgent(t, domain.AgentRunning)
	if _, err := ce.svc.StopAgent(ce.ctx, ce.admin, ce.a.ID); err != nil {
		t.Fatal(err)
	}
	ce.clock.Advance(5 * time.Minute)
	tr = ce.tick(t)
	card = ce.cryptoCard(t, ce.admin, ce.a.ID)
	if card.LastRound.Skipped != "the agent is stopped" || card.Crypto.LastRound.Skipped != "" || !card.Crypto.LastRound.At.Equal(tr.At) ||
		card.Crypto.LastRound.Checked != 1 {
		t.Fatalf("crypto only: share %+v, crypto %+v", card.LastRound, card.Crypto.LastRound)
	}
	if sum := tr.Summary(); sum.CryptoSkipped != tr.CryptoSkipped || len(sum.Shares) != 1 || sum.Shares[0].Kind != domain.AgentCrypto {
		t.Fatalf("summary = %+v", sum)
	}
}

// The errors of a trace are split by the pass that added them.
func TestRoundOfSplitsErrors(t *testing.T) {
	tr := AgentTrace{
		AccountID: "a", Skipped: "", CryptoSkipped: "the crypto watchlist is empty", CryptoPass: true, CryptoErrors: 2,
		Errors: []string{"share", "crypto 1", "crypto 2"},
		Instruments: []InstrumentTrace{
			{Kind: domain.AgentShares, Entered: true, Checks: []TraceCheck{{Step: StepSession, Pass: true}}},
			{Kind: domain.AgentCrypto, Checks: []TraceCheck{{Step: StepSession, Pass: true}}},
			{Kind: domain.AgentCrypto, Entered: true},
		},
	}
	if r := roundOf(tr); r.Checked != 1 || r.Entries != 1 || r.InSession != 1 || r.Errors != 1 {
		t.Fatalf("share round = %+v", r)
	}
	r, ok := cryptoRoundOf(tr)
	if !ok || r.Checked != 2 || r.Entries != 1 || r.InSession != 1 || r.Errors != 2 || r.Skipped != "the crypto watchlist is empty" {
		t.Fatalf("crypto round = %+v %v", r, ok)
	}
	tr.CryptoPass = false
	if _, ok := cryptoRoundOf(tr); ok {
		t.Fatal("a crypto round without a crypto pass")
	}
}

// TestLiveSnapshotCryptoLabel: the live view labels crypto positions and orders, gives a coin
// the CRYPTO market and its 21:50 UTC flatten, shows a Crypto row among the invested amounts and
// the crypto agent's state.
func TestLiveSnapshotCryptoLabel(t *testing.T) {
	ce := newCryptoTickEnv(t)
	if tr := ce.tick(t); tr.Entries != 2 {
		t.Fatalf("trace = %+v", tr)
	}
	ce.supervise(t)
	snap, err := ce.svc.LiveSnapshot(ce.ctx, ce.admin, ce.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.CryptoState != domain.AgentRunning || snap.State != domain.AgentRunning || !snap.PortfolioKnown {
		t.Fatalf("snapshot = %+v", snap)
	}
	bySym := map[string]LivePosition{}
	for _, p := range snap.Positions {
		bySym[p.Symbol] = p
	}
	btc, aapl := bySym["BTC"], bySym["AAPL"]
	if !btc.Ours || btc.Asset != domain.AssetCrypto || btc.Market != domain.MarketCrypto ||
		!btc.FlattenAt.Equal(time.Date(2026, 11, 23, 21, 50, 0, 0, time.UTC)) {
		t.Fatalf("BTC position = %+v", btc)
	}
	if !aapl.Ours || aapl.Asset != domain.AssetShare || aapl.Market != domain.MarketNYSE {
		t.Fatalf("AAPL position = %+v", aapl)
	}
	labels := map[string]OrderView{}
	for _, o := range snap.RecentOrders {
		labels[o.KindLabel()] = o
	}
	if o, ok := labels["Buy BTC (crypto)"]; !ok || o.Asset != domain.AssetCrypto || o.Market != domain.MarketCrypto {
		t.Fatalf("orders = %v", labels)
	}
	if o, ok := labels["Buy AAPL"]; !ok || o.Asset.Crypto() {
		t.Fatalf("orders = %v", labels)
	}
	var markets []domain.Market
	for _, x := range snap.Exchanges {
		markets = append(markets, x.Market)
		if x.Market == domain.MarketCrypto && (x.Trades != 1 || x.Positions != 1 || x.Open <= 0) {
			t.Fatalf("crypto row = %+v", x)
		}
	}
	if !slices.Equal(markets, []domain.Market{domain.MarketNYSE, domain.MarketCrypto}) {
		t.Fatalf("exchanges = %+v", snap.Exchanges)
	}
	// the live figures' market clocks stay the share markets'
	for _, m := range snap.Figures.Markets {
		if m.Market == domain.MarketCrypto {
			t.Fatalf("a crypto clock among the share markets: %+v", snap.Figures.Markets)
		}
	}
	// the orders page labels it the same way
	os, err := ce.svc.Orders(ce.ctx, ce.admin, ce.a.ID, 10)
	if err != nil || !slices.ContainsFunc(os, func(o OrderView) bool { return o.KindLabel() == "Buy BTC (crypto)" && o.Market == domain.MarketCrypto }) {
		t.Fatalf("orders page = %+v %v", os, err)
	}
}

// TestStatementCryptoMarket: statements name an instrument's exchange by domain.MarketFor: a
// coin cached without a market is CRYPTO (never the NYSE symbol rule), a pair none; CRYPTO is
// an exchange a statement can be scoped to, listed after the share markets.
func TestStatementCryptoMarket(t *testing.T) {
	x := newExecEnv(t)
	for _, in := range []domain.Instrument{
		{ID: 900, Symbol: "BTC", Name: "Bitcoin", Type: "Crypto", ExchangeID: 8},
		{ID: 901, Symbol: "BTCEUR", Name: "Bitcoin/Euro", Type: "Crypto", ExchangeID: 8},
		{ID: 902, Symbol: "MSFT", Type: "Stocks"},
	} {
		if err := x.store.Instruments().Upsert(x.ctx, in, domain.Eligibility{Instrument: in.ID}, x.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	info := x.svc.shareInfo(x.ctx)
	for id, want := range map[domain.InstrumentID]domain.Market{900: domain.MarketCrypto, 901: "", 902: domain.MarketNYSE, instLSE: domain.MarketLSE} {
		if _, m := info(id); m != want {
			t.Errorf("instrument %d: market %q, want %q", id, m, want)
		}
	}
	tags := x.svc.instrumentTags(x.ctx)
	if tags(900).Market != domain.MarketCrypto || tags(901).Market != "" || tags(902).Market != "" {
		t.Fatalf("tags = %+v %+v %+v", tags(900), tags(901), tags(902))
	}
	in := []domain.StatementAccountInput{{
		Trades:        []domain.StatementTrade{{Market: domain.MarketCrypto}, {Market: ""}, {Market: domain.MarketNYSE}},
		OpenPositions: []domain.StatementPosition{{Market: domain.MarketCrypto}},
	}}
	if got := statementExchanges(in); !slices.Equal(got, []string{"NYSE", "CRYPTO", domain.OtherExchange}) {
		t.Fatalf("exchanges = %v", got)
	}
	for e, want := range map[string]bool{"CRYPTO": true, "NYSE": true, domain.OtherExchange: true, "BTC": false, "": false} {
		if validExchange(e) != want {
			t.Errorf("validExchange(%q) = %v", e, !want)
		}
	}
}

// TestLearnSkipsCrypto: learning is off for crypto (R96): a closed crypto trade, known by its
// instrument or by its open order's asset class, is never folded into the track records; the
// Knowledge page says so.
func TestLearnSkipsCrypto(t *testing.T) {
	ae := newAgentEnv(t)
	ae.cryptoCoin(t)
	ae.closedTrade(t, learnTrade{pos: 1, inst: instBTC, net: 15_00, closed: day(23, 15, 0)})
	ae.closedTrade(t, learnTrade{pos: 2, net: 15_00, closed: day(23, 16, 0)})
	// an instrument not cached, whose open order was stored as crypto
	ae.closedTrade(t, learnTrade{pos: 3, inst: 555, net: 9_00, closed: day(23, 17, 0)})
	o, err := domain.NewOrder(domain.Order{
		RequestID: fmt.Sprintf("req-%d", 3), AccountID: ae.a.ID, Mode: domain.ModeDemo, Kind: domain.OrderOpen, Asset: domain.AssetCrypto,
		Direction: domain.Long, Instrument: 555, Amount: 100_00, Entry: 100_000_000, StopLoss: 89_000_000,
	}, ae.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.store.Orders().Create(ae.ctx, o); err != nil {
		t.Fatal(err)
	}
	next, _ := o.Transition(domain.OrderRejected, ae.clock.Now(), "test")
	if err := ae.store.Orders().Update(ae.ctx, o, next); err != nil {
		t.Fatal(err)
	}
	ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
	r := ae.learn(t)
	if !r.Learned() || !slices.Equal(r.Positions, []int64{2}) || r.Skipped[domain.SkipCrypto] != 2 {
		t.Fatalf("run %+v", r)
	}
	kv, err := ae.svc.Knowledge(ae.ctx, ae.admin, ae.a.ID)
	if err != nil || kv.CryptoNote != msgCryptoLearning {
		t.Fatalf("knowledge = %q %v", kv.CryptoNote, err)
	}
	noBrokerOrders(t, ae.b)
}
