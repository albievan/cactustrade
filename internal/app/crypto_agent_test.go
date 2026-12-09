package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// instETH is a second coin; instBTCEUR a crypto pair (never traded).
const (
	instETH    domain.InstrumentID = 100001
	instBTCEUR domain.InstrumentID = 100002
)

// cryptoBroker is the simulated account with eToro's transaction fee on a coin's costs (CU7):
// feeBp of the size per side (0 = no fee line).
type cryptoBroker struct {
	*fakes.SimBroker
	mu    sync.Mutex
	feeBp int64
}

func (b *cryptoBroker) setFee(bp int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.feeBp = bp
}

func (b *cryptoBroker) Costs(ctx context.Context, id domain.InstrumentID, d domain.Direction, size domain.Cents) ([]domain.CostItem, error) {
	items, err := b.SimBroker.Costs(ctx, id, d, size)
	if err != nil || id < instBTC {
		return items, err
	}
	b.mu.Lock()
	fee := b.feeBp
	b.mu.Unlock()
	if fee > 0 {
		// size in cents × 10 000 micros per cent × fee / 10 000
		items = append(items, domain.CostItem{Type: domain.CostTransactionFee, Value: domain.Micros(int64(size) * fee), Currency: "USD"})
	}
	return items, nil
}

// cryptoMarket is the agent tests' market with the daily bars of a coin failing on demand.
type cryptoMarket struct {
	*agentMarket
	mu       sync.Mutex
	dailyErr error
	daily    int
}

func (m *cryptoMarket) Candles(ctx context.Context, id domain.InstrumentID, iv time.Duration, n int) ([]domain.Candle, error) {
	if iv == cryptoDay {
		m.mu.Lock()
		m.daily++
		err := m.dailyErr
		m.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return m.agentMarket.Candles(ctx, id, iv, n)
}

// cryptoTickEnv: the share agent runs with AAPL on the watchlist and the crypto agent with BTC
// on the crypto watchlist (lever on, 10 % cap), eToro's bounds for BTC fresh (10 %–100 %), a
// 1 % fee each way, and a strategy proposing a long everywhere, at 15:00:05 UTC.
type cryptoTickEnv struct {
	*agentEnv
	cb  *cryptoBroker
	mkt *cryptoMarket
}

func (x *execEnv) coin(t *testing.T, id domain.InstrumentID, sym, name string) {
	t.Helper()
	in := domain.Instrument{ID: id, Symbol: sym, Name: name, Type: "Crypto", ExchangeID: 8}
	in.Market, _ = domain.MarketFor(in.Type, in.ExchangeID, in.Symbol, in.Name)
	el := domain.Eligibility{Instrument: id, Symbol: sym, RealLong: true, LongStop: domain.StopRange{Min: 1_000, Max: 10_000}, CheckedAt: x.clock.Now()}
	if err := x.store.Instruments().Upsert(x.ctx, in, el, x.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func newCryptoTickEnv(t *testing.T) *cryptoTickEnv {
	t.Helper()
	ae := newAgentEnv(t)
	ae.cryptoReady(t)
	ae.coin(t, instBTC, "BTC", "Bitcoin")
	ae.coin(t, instETH, "ETH", "Ethereum")
	ae.m.setQuote(instBTC, 99_990_000, 100_000_000)
	ae.m.setQuote(instETH, 99_990_000, 100_000_000)
	ce := &cryptoTickEnv{agentEnv: ae, cb: &cryptoBroker{SimBroker: ae.b, feeBp: 100}, mkt: &cryptoMarket{agentMarket: ae.m}}
	ae.svc.d.Broker, ae.svc.d.Market = ce.cb, ce.mkt
	if _, err := ae.svc.StartAgentKind(ae.ctx, ae.admin, ae.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	return ce
}

// setLimitsBoth changes the limits with both agents stopped, then restores their states.
func (ce *cryptoTickEnv) setLimitsBoth(t *testing.T, edit func(*domain.RiskLimits)) {
	t.Helper()
	sh, cr := ce.svc.agentState(ce.ctx, ce.a.ID), ce.svc.agentStateOf(ce.ctx, ce.a.ID, domain.AgentCrypto)
	ce.setAgent(t, domain.AgentStopped)
	ce.setCryptoAgent(t, domain.AgentStopped)
	ce.limits(t, func(l *domain.RiskLimits) {
		l.MaxCrypto = 1_000
		edit(l)
	})
	ce.setAgent(t, sh)
	ce.setCryptoAgent(t, cr)
}

func traceOf(tr AgentTrace, id domain.InstrumentID) (InstrumentTrace, bool) {
	i := slices.IndexFunc(tr.Instruments, func(it InstrumentTrace) bool { return it.Instrument == id })
	if i < 0 {
		return InstrumentTrace{}, false
	}
	return tr.Instruments[i], true
}

// intentFor returns the intent sent for an instrument.
func (ae *agentEnv) intentFor(id domain.InstrumentID) (domain.OrderIntent, bool) {
	i := slices.IndexFunc(ae.b.Intents, func(in domain.OrderIntent) bool { return in.Instrument == id })
	if i < 0 {
		return domain.OrderIntent{}, false
	}
	return ae.b.Intents[i], true
}

// TestCryptoTick (R96 96.11): the crypto pass in the account's tick.
func TestCryptoTick(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, ce *cryptoTickEnv)
		// at moves the clock before the tick (zero = 15:00:05 UTC).
		at        time.Time
		wantShare bool // AAPL entered
		wantBTC   bool // BTC entered
		// btcCheck is in BTC's last trace check ("" = BTC not considered at all when !wantBTC).
		btcCheck string
		// skip is in the crypto pass's skip reason.
		skip string
		// decided: a decision was logged for BTC, with this outcome.
		outcome domain.DecisionOutcome
	}{
		{name: "both agents: AAPL and BTC entered", wantShare: true, wantBTC: true, outcome: domain.DecisionOrdered},
		{name: "never short, even when the strategy proposes one", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.setLimitsBoth(t, func(l *domain.RiskLimits) { l.MaxShort = 2_500 })
			ce.setCand(func(id domain.InstrumentID) *domain.Candidate {
				if id == instBTC {
					return shortCand(id)
				}
				return longCand(id)
			})
		}, wantShare: true, btcCheck: "long only"},
		{name: "22:30 UTC: the crypto session is over", at: time.Date(2026, 11, 23, 22, 30, 5, 0, time.UTC), btcCheck: "not in session"},
		{name: "00:30 UTC: before the crypto session", at: time.Date(2026, 11, 24, 0, 30, 5, 0, time.UTC), btcCheck: "not in session"},
		{name: "21:45 UTC: within the no-entry window", at: time.Date(2026, 11, 23, 21, 45, 5, 0, time.UTC), btcCheck: "closes within"},
		{name: "01:00 UTC: the session opened", at: time.Date(2026, 11, 24, 1, 0, 5, 0, time.UTC), wantBTC: true, outcome: domain.DecisionOrdered},
		{name: "the crypto cap is used up", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.openAsset(t, instETH, domain.AssetCrypto) // $100 of ETH
			ce.setLimitsBoth(t, func(l *domain.RiskLimits) { l.MaxCrypto = 100 })
		}, wantShare: true, btcCheck: "no crypto allowance left", outcome: domain.DecisionRejectedRisk},
		{name: "the lever is off", setup: func(t *testing.T, ce *cryptoTickEnv) {
			if _, err := ce.svc.SetCryptoLever(ce.ctx, ce.admin, ce.a.ID, false); err != nil {
				t.Fatal(err)
			}
			ce.setCryptoAgent(t, domain.AgentRunning) // a state the lever did not catch: the tick still refuses
		}, wantShare: true, skip: "crypto lever is off"},
		{name: "crypto agent stopped while shares run", setup: func(t *testing.T, ce *cryptoTickEnv) {
			if _, err := ce.svc.StopAgentKind(ce.ctx, ce.admin, ce.a.ID, domain.AgentCrypto); err != nil {
				t.Fatal(err)
			}
		}, wantShare: true},
		{name: "crypto agent killed", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.setCryptoAgent(t, domain.AgentKilled)
		}, wantShare: true},
		{name: "crypto kill latched while its state reads running", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.svc.rt.latchKill(cryptoLatchKey(ce.a.ID))
		}, wantShare: true, skip: "crypto agent is killed"},
		{name: "share agent stopped while crypto runs", setup: func(t *testing.T, ce *cryptoTickEnv) {
			if _, err := ce.svc.StopAgent(ce.ctx, ce.admin, ce.a.ID); err != nil {
				t.Fatal(err)
			}
		}, wantBTC: true, outcome: domain.DecisionOrdered},
		{name: "the account's kill switch", setup: func(t *testing.T, ce *cryptoTickEnv) {
			if _, err := ce.svc.persistKill(ce.ctx, ce.a.ID, "test", "", ce.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, skip: "kill switch is on"},
		{name: "a real-money account", setup: func(t *testing.T, ce *cryptoTickEnv) {
			a := ce.a
			a.Mode = domain.ModeReal
			if err := ce.store.Accounts().Update(ce.ctx, a); err != nil {
				t.Fatal(err)
			}
		}, skip: "real mode is gated"}, // D98: not refused as crypto, but by the real-money conditions
		{name: "the crypto cap is 0", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.setLimitsBoth(t, func(l *domain.RiskLimits) { l.MaxCrypto = 0 })
		}, wantShare: true, skip: "crypto cap is 0"},
		{name: "the crypto watchlist is empty", setup: func(t *testing.T, ce *cryptoTickEnv) {
			if err := ce.store.CryptoWatchlist().Remove(ce.ctx, ce.a.ID, instBTC); err != nil {
				t.Fatal(err)
			}
		}, wantShare: true, skip: "crypto watchlist is empty"},
		{name: "the cost gate refuses (12 % fee each way: above the 21 % target counted twice)", setup: func(_ *testing.T, ce *cryptoTickEnv) {
			ce.cb.setFee(1_200)
		}, wantShare: true, btcCheck: "not below the gross gain", outcome: domain.DecisionRejectedCost},
		{name: "no fee line: the cost is unknown", setup: func(_ *testing.T, ce *cryptoTickEnv) {
			ce.cb.setFee(0)
		}, wantShare: true, btcCheck: "no transaction fee", outcome: domain.DecisionRejectedCost},
		{name: "no daily bars: the coin is skipped", setup: func(_ *testing.T, ce *cryptoTickEnv) {
			ce.mkt.mu.Lock()
			ce.mkt.dailyErr = errors.New("candles down")
			ce.mkt.mu.Unlock()
		}, wantShare: true, btcCheck: "no daily volatility", outcome: domain.DecisionRejectedRisk},
		{name: "eToro's stop bounds not known", setup: func(t *testing.T, ce *cryptoTickEnv) {
			in, el, err := ce.store.Instruments().Get(ce.ctx, instBTC)
			if err != nil {
				t.Fatal(err)
			}
			el.LongStop = domain.StopRange{}
			if err := ce.store.Instruments().Upsert(ce.ctx, in, el, ce.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, wantShare: true, btcCheck: "stop bounds", outcome: domain.DecisionRejectedRisk},
		{name: "not eligible as the coin itself", setup: func(t *testing.T, ce *cryptoTickEnv) {
			in, el, err := ce.store.Instruments().Get(ce.ctx, instBTC)
			if err != nil {
				t.Fatal(err)
			}
			el.RealLong, el.Reason = false, "x1 real not offered"
			if err := ce.store.Instruments().Upsert(ce.ctx, in, el, ce.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, wantShare: true, btcCheck: "not confirmed tradable"},
		{name: "the reviewer rejects", setup: func(t *testing.T, ce *cryptoTickEnv) {
			ce.reviewing(t, func(_ context.Context, in ports.ReviewInput) (domain.Verdict, error) {
				if in.Asset.Crypto() {
					return domain.Verdict{Kind: domain.VerdictReject, Reason: "too volatile"}, nil
				}
				return domain.Verdict{Kind: domain.VerdictApprove, SizeBp: domain.FullSize}, nil
			})
		}, wantShare: true, btcCheck: "too volatile", outcome: domain.DecisionRejectedReviewer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ce := newCryptoTickEnv(t)
			if tt.setup != nil {
				tt.setup(t, ce)
			}
			if !tt.at.IsZero() {
				ce.clock.Advance(tt.at.Sub(ce.clock.Now()))
			}
			tr := ce.tick(t)
			_, share := ce.intentFor(instNYSE)
			in, btc := ce.intentFor(instBTC)
			if share != tt.wantShare || btc != tt.wantBTC {
				t.Fatalf("AAPL entered %t (want %t), BTC entered %t (want %t): %+v", share, tt.wantShare, btc, tt.wantBTC, tr)
			}
			if tt.skip != "" && !strings.Contains(tr.CryptoSkipped, tt.skip) {
				t.Fatalf("crypto skipped %q, want %q", tr.CryptoSkipped, tt.skip)
			}
			it, considered := traceOf(tr, instBTC)
			switch {
			case tt.btcCheck != "" && (!considered || !strings.Contains(lastCheck(it).Detail, tt.btcCheck)):
				t.Fatalf("BTC trace %+v, want %q", it, tt.btcCheck)
			case considered && it.Kind != domain.AgentCrypto:
				t.Fatalf("BTC trace kind %q", it.Kind)
			case tt.btcCheck == "" && !tt.wantBTC && considered:
				t.Fatalf("BTC considered: %+v", it)
			}
			if a, ok := traceOf(tr, instNYSE); ok && a.Kind != domain.AgentShares {
				t.Fatalf("AAPL trace kind %q", a.Kind)
			}
			for _, x := range ce.b.Intents {
				if x.Instrument == instBTC && x.Direction != domain.Long {
					t.Fatalf("a crypto %s was sent: %+v", x.Direction, x)
				}
			}
			ce.checkIntents(t)
			if tt.outcome != "" {
				d := ce.decisionFor(t, it.DecisionID)
				if d.Outcome != tt.outcome || !strings.HasPrefix(d.Signal.Reason, "crypto: ") {
					t.Fatalf("BTC decision %+v, want %s", d, tt.outcome)
				}
			} else if considered && it.DecisionID != "" {
				t.Fatalf("a decision was logged for BTC: %+v", it)
			}
			if !btc {
				return
			}
			o := ce.order(t, in.RequestID)
			l := ce.svc.riskLimits(ce.ctx, ce.a.ID)
			budget := min(l.TradingBudget, ce.b.Actual().Equity())
			switch {
			case o.Asset != domain.AssetCrypto || in.Asset != domain.AssetCrypto:
				t.Fatalf("BTC order asset %q, intent %q", o.Asset, in.Asset)
			case int64(o.StopLoss)*10_000 > int64(o.Entry)*9_000:
				t.Fatalf("BTC stop %s is less than 10 %% below the entry %s", o.StopLoss, o.Entry)
			case int64(in.Amount)*10_000 > int64(budget)*int64(l.MaxCrypto):
				t.Fatalf("BTC $%s above the crypto cap %d bp of $%s", in.Amount, l.MaxCrypto, budget)
			}
			risk := domain.AggressivenessMedium.Params().RiskPerTrade
			if loss := int64(in.Amount) * int64(o.Entry-o.StopLoss) / int64(o.Entry); loss*10_000 > int64(budget)*int64(risk) {
				t.Fatalf("BTC loss to the stop $%s above %d bp of $%s", domain.Cents(loss), risk, budget)
			}
			d := ce.decisionFor(t, it.DecisionID)
			if d.Signal.StopLoss != o.StopLoss || d.OrderRequestID != o.RequestID {
				t.Fatalf("decision %+v does not carry the crypto stop of %+v", d, o)
			}
			ap, err := ce.store.AgentPositions().Get(ce.ctx, ce.a.ID, o.PositionID)
			if err != nil || ap.Asset != domain.AssetCrypto {
				t.Fatalf("BTC agent position %+v %v", ap, err)
			}
			// R114: the activity log can show crypto only: BTC's order events and its
			// decision say crypto; AAPL's do not.
			evs, err := ce.store.Events().List(ce.ctx, []string{ce.a.ID}, 200)
			if err != nil {
				t.Fatal(err)
			}
			var btcEvents int
			for _, e := range evs {
				if !strings.HasPrefix(e.Kind, "order.") {
					continue
				}
				switch {
				case strings.Contains(e.Title, "BTC"):
					btcEvents++
					if e.Asset != domain.AssetCrypto {
						t.Fatalf("BTC event %q asset %q", e.Title, e.Asset)
					}
				case strings.Contains(e.Title, "AAPL") && e.Asset == domain.AssetCrypto:
					t.Fatalf("AAPL event %q marked crypto", e.Title)
				}
			}
			if btcEvents == 0 {
				t.Fatalf("no BTC order event in %+v", evs)
			}
			views, err := ce.svc.Decisions(ce.ctx, ce.admin, ce.a.ID, DecisionQuery{})
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range views {
				want := domain.AssetShare
				if v.Signal.Instrument == instBTC {
					want = domain.AssetCrypto
				}
				if v.Asset != want {
					t.Fatalf("decision for %d: asset %q, want %q", v.Signal.Instrument, v.Asset, want)
				}
			}
		})
	}
}

func (ae *agentEnv) decisionFor(t *testing.T, id string) domain.Decision {
	t.Helper()
	ds, err := ae.store.Decisions().List(ae.ctx, ae.a.ID, time.Time{}, "", 1_000)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ds, func(d domain.Decision) bool { return d.ID == id })
	if i < 0 {
		t.Fatalf("decision %q not stored", id)
	}
	return ds[i]
}

// TestCryptoTickReviewerSeesCrypto: the reviewer is told it is crypto and sees the crypto stop;
// it can only shrink the size.
func TestCryptoTickReviewerSeesCrypto(t *testing.T) {
	ce := newCryptoTickEnv(t)
	r := ce.reviewing(t, verdict(domain.Verdict{Kind: domain.VerdictReduce, SizeBp: 5_000}, nil))
	tr := ce.tick(t)
	in, ok := ce.intentFor(instBTC)
	if !ok {
		t.Fatalf("no BTC entry: %+v", tr)
	}
	var seen *ports.ReviewInput
	for i := range r.seen {
		if r.seen[i].Candidate.Instrument == instBTC {
			seen = &r.seen[i]
		} else if r.seen[i].Asset.Crypto() {
			t.Fatalf("a share was reviewed as crypto: %+v", r.seen[i])
		}
	}
	if seen == nil || !seen.Asset.Crypto() || seen.Candidate.StopLossRate != in.StopLossRate || seen.Candidate.StopLossRate >= 90_000_000 {
		t.Fatalf("reviewer saw %+v, sent %+v", seen, in)
	}
	if in.Amount > seen.Candidate.SuggestedSize {
		t.Fatalf("sent $%s, more than the $%s reviewed", in.Amount, seen.Candidate.SuggestedSize)
	}
}

// TestCryptoTickATRCachedPerRiskDay: the daily bars are read once per risk day per coin.
func TestCryptoTickATRCachedPerRiskDay(t *testing.T) {
	ce := newCryptoTickEnv(t)
	ce.setCand(func(domain.InstrumentID) *domain.Candidate { return nil })
	ce.tick(t)
	ce.setCand(longCand)
	ce.clock.Advance(5 * time.Minute)
	ce.tick(t)
	ce.clock.Advance(5 * time.Minute)
	ce.tick(t) // BTC already open: no daily read
	if ce.mkt.daily != 1 {
		t.Fatalf("daily bars read %d times", ce.mkt.daily)
	}
	if _, ok := ce.svc.rt.cachedATR(instBTC, domain.RiskDay(ce.clock.Now().Add(12*time.Hour))); ok {
		t.Fatal("the ATR is cached across risk days")
	}
}

// TestCryptoTickRefusesAPair: a pair on the crypto watchlist is never traded.
func TestCryptoTickRefusesAPair(t *testing.T) {
	ce := newCryptoTickEnv(t)
	ce.coin(t, instBTCEUR, "BTCEUR", "Bitcoin/Euro")
	ce.m.setQuote(instBTCEUR, 99_990_000, 100_000_000)
	if err := ce.store.CryptoWatchlist().Add(ce.ctx, ce.a.ID, instBTCEUR, "test", ce.clock.Now()); err != nil {
		t.Fatal(err)
	}
	tr := ce.tick(t)
	it, ok := traceOf(tr, instBTCEUR)
	if !ok || !strings.Contains(lastCheck(it).Detail, "not a coin") {
		t.Fatalf("pair trace %+v", it)
	}
	if _, sent := ce.intentFor(instBTCEUR); sent {
		t.Fatal("a pair was traded")
	}
}

// TestCryptoTickSharePassUnchanged: with the crypto agent stopped, a share tick is what it was
// before R96 (no crypto read at all).
func TestCryptoTickSharePassUnchanged(t *testing.T) {
	ce := newCryptoTickEnv(t)
	if _, err := ce.svc.StopAgentKind(ce.ctx, ce.admin, ce.a.ID, domain.AgentCrypto); err != nil {
		t.Fatal(err)
	}
	tr := ce.tick(t)
	if tr.CryptoSkipped != "" || len(tr.Instruments) != 1 || tr.Entries != 1 || ce.mkt.daily != 0 {
		t.Fatalf("trace %+v, daily reads %d", tr, ce.mkt.daily)
	}
}

func TestAnyAgentRunning(t *testing.T) {
	tests := []struct {
		name          string
		shares, crypt domain.AgentState
		want          bool
	}{
		{"both running", domain.AgentRunning, domain.AgentRunning, true},
		{"shares only", domain.AgentRunning, domain.AgentStopped, true},
		{"crypto only", domain.AgentStopped, domain.AgentRunning, true},
		{"neither", domain.AgentPaused, domain.AgentKilled, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := supEnv(t, agentStart)
			x.setAgent(t, tt.shares)
			x.setCryptoAgent(t, tt.crypt)
			if got := x.svc.anyAgentRunning(x.ctx, x.a); got != tt.want {
				t.Fatalf("anyAgentRunning = %t", got)
			}
		})
	}
}

// TestAgentLoopTicksCryptoOnly: the loop ticks an account whose crypto agent alone runs.
func TestAgentLoopTicksCryptoOnly(t *testing.T) {
	ce := newCryptoTickEnv(t)
	if _, err := ce.svc.StopAgent(ce.ctx, ce.admin, ce.a.ID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	ce.svc.agentTickAll(ce.ctx, &wg)
	wg.Wait()
	if _, ok := ce.intentFor(instBTC); !ok {
		t.Fatalf("no crypto entry: %+v", ce.b.Intents)
	}
	if _, ok := ce.intentFor(instNYSE); ok {
		t.Fatal("the stopped share agent entered")
	}
}
