package app

import (
	"context"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// The crypto agent as the agent panel and the agent cards show it (R96 96.13; owner's decision
// D94). It reads only the database and this process's state; it decides nothing. Every rule it
// shows is the control use cases' own (cryptoStartable, StartAgentKind, KillCrypto,
// ResetCryptoKill, SetCryptoLever): StartAgentKind still checks everything.

// CryptoMissing names one thing that keeps an account's crypto agent from starting.
type CryptoMissing string

// What can keep a crypto agent from starting, in the order cryptoStartable checks it. The
// codes the share agent shares (keys, kill switch, budget, reconcile) are domain.Missing's.
const (
	CryptoMissingPlatform CryptoMissing = "crypto_platform" // not an eToro account (Trading 212 has no crypto)
	CryptoMissingReal     CryptoMissing = "crypto_real"     // a real-money account on which no real entry may be made now (realEntryBlocked says why; D98)
	CryptoMissingKeys     CryptoMissing = CryptoMissing(domain.MissingAccountKeys)
	CryptoMissingKill     CryptoMissing = CryptoMissing(domain.MissingKillReset)
	CryptoMissingBudget   CryptoMissing = CryptoMissing(domain.MissingTradingBudget)
	CryptoMissingRecon    CryptoMissing = CryptoMissing(domain.MissingReconcile)
	CryptoMissingKilled   CryptoMissing = "crypto_killed" // the crypto agent was killed: an admin resets it
	CryptoMissingLever    CryptoMissing = "crypto_lever"  // the account's crypto lever is off
	CryptoMissingCoin     CryptoMissing = "crypto_coin"   // no coin on the crypto watchlist
	CryptoMissingCap      CryptoMissing = "crypto_cap"    // the crypto cap is 0
)

// CryptoMissingItem is one thing that keeps the crypto agent from starting, worded for people,
// and whether the caller may fix it.
type CryptoMissingItem struct {
	What   CryptoMissing
	Text   string
	CanFix bool
}

// CryptoControls says which crypto agent actions the caller may take, by the control use
// cases' rules: Start (StartAgentKind: agent.control, trade access, a web session, an eToro
// account, on a real-money one only while realEntryBlocked is silent (D98), the agent loop
// running), Pause and Stop (agent.control, trade access), Kill
// (KillCrypto: agent.kill, trade access) and Reset (ResetCryptoKill: also an admin in a web
// session).
type CryptoControls struct {
	Start, Pause, Stop, Kill, Reset bool
}

// msgCryptoLearning says that the crypto agent does not learn (96.13: learning stays off for
// crypto for now).
const msgCryptoLearning = "Learning is off for crypto: crypto trades are not added to the track records, and the crypto agent uses none."

// CryptoAgentView is an account's crypto agent (D94).
type CryptoAgentView struct {
	// Available: the account can have a crypto agent (an eToro account). On Trading 212 it is
	// false and Missing says why; nothing else is set.
	Available bool
	State     domain.AgentState
	// StateSince is when the crypto agent entered State (zero when unknown).
	StateSince time.Time
	// Killed: the crypto kill is on (stored or latched in this process; unreadable reads as
	// killed).
	Killed bool
	// Lever is the account's crypto lever (D92; unreadable reads as off); Cap the crypto cap
	// of the risk limits (D93); Coins how many coins its crypto watchlist holds (-1 when it
	// cannot be read).
	Lever bool
	Cap   domain.BasisPoints
	Coins int
	// OpenPositions and Pending count cactusTrade's open crypto positions and its crypto
	// orders not final yet.
	OpenPositions, Pending int
	Controls               CryptoControls
	// StartBlocked says why Controls.Start is false although the caller could otherwise start
	// it ("" = not blocked): the agent loop, or on a real-money account why no real entry may
	// be made now (realEntryBlocked).
	StartBlocked string
	ResetPhrase  string
	// Missing lists what keeps the crypto agent from starting, in cryptoStartable's order;
	// empty while it runs.
	Missing []CryptoMissingItem
	// LastRound is the crypto pass's latest round in this process (nil: none since the
	// start); the share agent's is the card's LastRound.
	LastRound *AgentRound
	// Learning says how the crypto agent learns: it does not (yet).
	Learning string
}

// cryptoView builds account v's crypto agent block for p. A read error leaves the figure at
// its fail-closed reading (killed, lever off, -1 coins); the block is guidance only.
func (s *Service) cryptoView(ctx context.Context, p Principal, v domain.AccountView) CryptoAgentView {
	if v.OnPlatform() == domain.PlatformTrading212 {
		return CryptoAgentView{
			State: domain.AgentStopped, Coins: 0,
			Missing: []CryptoMissingItem{{What: CryptoMissingPlatform, Text: msgCryptoT212}},
		}
	}
	out := CryptoAgentView{
		Available: true, State: s.agentStateOf(ctx, v.ID, domain.AgentCrypto), StateSince: s.agentSinceOf(ctx, v.ID, domain.AgentCrypto),
		Cap: s.riskLimits(ctx, v.ID).MaxCrypto, Coins: -1, ResetPhrase: CryptoResetPhrase(v.Name), Learning: msgCryptoLearning,
	}
	killed, kerr := s.cryptoKilled(ctx, v.ID)
	out.Killed = killed || kerr != nil
	on, lerr := s.readCryptoLever(ctx, v.ID)
	out.Lever = on && lerr == nil
	if coins, err := s.d.Store.CryptoWatchlist().List(ctx, v.ID); err == nil {
		out.Coins = len(coins)
	}
	if ps, err := s.d.Store.AgentPositions().ListOpen(ctx, v.ID); err == nil {
		for _, x := range ps {
			if x.Asset.Crypto() {
				out.OpenPositions++
			}
		}
	}
	if os, err := s.d.Store.Orders().ListOpen(ctx, v.ID); err == nil {
		out.Pending = countCrypto(os)
	}
	out.Controls, out.StartBlocked = s.cryptoControls(ctx, p, v)
	out.Missing = s.cryptoMissing(ctx, p, v, out)
	if r, ok := s.health.lastCryptoRound(v.ID); ok {
		r.Age = max(0, s.d.Clock.Now().Sub(r.At))
		out.LastRound = &r
	}
	return out
}

// cryptoControls applies the crypto control use cases' rules to p on eToro account v, and says
// why Start is false when p could otherwise start it. A real-money account is gated exactly as
// the share agent's controls are (controlsFor: realEntryBlocked; D98 lifted only the crypto
// refusal, never the real-money conditions).
func (s *Service) cryptoControls(ctx context.Context, p Principal, v domain.AccountView) (CryptoControls, string) {
	ctl := s.agentControl(p, v)
	c := CryptoControls{Pause: ctl, Stop: ctl, Kill: s.killer(p, v)}
	c.Reset = c.Kill && p.Via == ViaSession && p.Role == domain.RoleAdmin
	if !s.couldStart(p, v) {
		return c, ""
	}
	if why := s.entryGatedWhy(ctx, v.Account); why != "" {
		return c, why
	}
	if why := s.agentLoopBlocked(); why != "" {
		return c, why
	}
	c.Start = true
	return c, ""
}

// cryptoMissing applies cryptoStartable's rules without running it: what keeps the crypto
// agent of eToro account v from starting (empty while it runs).
func (s *Service) cryptoMissing(ctx context.Context, p Principal, v domain.AccountView, out CryptoAgentView) []CryptoMissingItem {
	items := []CryptoMissingItem{}
	if out.State == domain.AgentRunning {
		return items
	}
	add := func(what CryptoMissing, text string, canFix bool) {
		items = append(items, CryptoMissingItem{What: what, Text: text, CanFix: canFix})
	}
	if why := s.entryGatedWhy(ctx, v.Account); why != "" {
		add(CryptoMissingReal, "Real money: "+why, false) // the gate's own rules (Real trading page); never fixed here
	}
	if !s.hasKeys(ctx, v.Account) {
		add(CryptoMissingKeys, msgNoKeys, s.canFix(p, v, domain.MissingAccountKeys))
	}
	if killed, err := s.isKilled(ctx, v.ID); killed || err != nil {
		add(CryptoMissingKill, msgKilled, s.canFix(p, v, domain.MissingKillReset))
	}
	l := s.riskLimits(ctx, v.ID)
	if l.TradingBudget <= 0 {
		add(CryptoMissingBudget, msgNoBudget, s.canFix(p, v, domain.MissingTradingBudget))
	}
	if rc := s.Reconciled(v.ID); !rc.OK {
		add(CryptoMissingRecon, "The account is not reconciled", s.canFix(p, v, domain.MissingReconcile))
	}
	if out.Killed {
		add(CryptoMissingKilled, msgCryptoKilled, s.killer(p, v) && p.Via == ViaSession && p.Role == domain.RoleAdmin)
	}
	if !out.Lever {
		add(CryptoMissingLever, msgCryptoLever, cryptoLeverBlocked(p, v) == "")
	}
	if out.Coins <= 0 {
		add(CryptoMissingCoin, msgCryptoNoCoin, v.Access.AtLeast(domain.AccessTrade))
	}
	if l.MaxCrypto <= 0 {
		add(CryptoMissingCap, msgCryptoNoCap, s.canFix(p, v, domain.MissingTradingBudget))
	}
	return items
}
