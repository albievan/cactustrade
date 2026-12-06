package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Agent control (PLAN 4.11): start, pause, stop, the kill switch and its reset, and the
// resume after a restart (OD5). Every change of an account's agent runs under the account's
// control lock, which SetRiskLimits takes as well: the limits can only change while the agent
// is stopped, with no race between a start and a change of limits.

// AgentStatus is an account's agent state after a control action.
type AgentStatus struct {
	AccountID string
	// Kind is the agent the state is of (D94): the share agent or the crypto agent.
	Kind  domain.AgentKind
	State domain.AgentState
}

// KillReport says what a kill did.
type KillReport struct {
	AccountID string
	// Already: the kill switch was on before (positions and orders are flattened again).
	Already bool
	// Cancelled counts cancels sent for pending open orders; Closing the closes sent or in
	// flight for cactusTrade's positions (OD1: never anyone else's).
	Cancelled int
	Closing   int
	Errors    []string
}

// controlled resolves the account for an agent action: the permission, trade access to
// the account (which needs agent.control as well), and, when session is set, a web session
// (OD11: starting and resetting are never done with an API key).
func (s *Service) controlled(ctx context.Context, p Principal, accountID string, perm domain.Permission, session bool, what string) (domain.AccountView, error) {
	if err := s.authorize(p, perm); err != nil {
		return domain.AccountView{}, err
	}
	if session && p.Via != ViaSession {
		return domain.AccountView{}, fmt.Errorf("%s needs a web session, not an API key: %w", what, domain.ErrForbidden)
	}
	// An eToro account or a Trading 212 practice account (T212-c): its agent can always be
	// stopped, killed and reconciled (CLAUDE.md §2.6).
	return s.agentAccount(ctx, p, accountID, domain.AccessTrade)
}

// StartAgent starts an account's agent (agent.control, trade access, web session only). It
// is refused for a real-money account unless real entries may be made there (startable, PLAN
// 7.22), without an eToro client or keys, with
// invalid limits or no trading budget, while unreconciled and while the kill switch is on.
// accountID "" is the caller's current account. Audited, with an event.
func (s *Service) StartAgent(ctx context.Context, p Principal, accountID string) (AgentStatus, error) {
	return s.StartAgentKind(ctx, p, accountID, domain.AgentShares)
}

// StartAgentKind starts the account's agent of kind k (D94) under StartAgent's rules. The
// crypto agent needs, besides everything the share agent needs: an eToro account (never
// Trading 212), the account's crypto lever on, at least one coin on its crypto watchlist and
// a crypto cap above 0 (D92, D93), and its own kill reset. On a real-money account a person's
// start marks only that kind's agent as started here (96.19a). Audited, with an event.
func (s *Service) StartAgentKind(ctx context.Context, p Principal, accountID string, k domain.AgentKind) (AgentStatus, error) {
	if !k.Valid() {
		return AgentStatus{}, domain.Invalid("kind", "shares or crypto")
	}
	v, err := s.controlled(ctx, p, accountID, domain.PermAgentControl, true, "starting the "+agentNoun(k))
	if err != nil {
		return AgentStatus{}, err
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	if why := s.agentLoopBlocked(); why != "" {
		return AgentStatus{}, fmt.Errorf("app.StartAgent: %s: %w", why, domain.ErrUnavailable)
	}
	if s.rt.resetting.Load() { // PLAN R49: no start while all trading data is reset
		return AgentStatus{}, fmt.Errorf("app.StartAgent: %s: try again when it is done: %w", msgResetting, domain.ErrConflict)
	}
	if err := s.startableKind(ctx, v.Account, k); err != nil {
		return AgentStatus{}, fmt.Errorf("app.StartAgent: %w", s.fixable(p, v, err))
	}
	rk := realKey(v.ID, k)
	cur := s.agentStateOf(ctx, v.ID, k)
	if cur == domain.AgentRunning {
		if v.Mode == domain.ModeReal && !s.rt.realStartedHere(rk) {
			s.rt.setRealStarted(rk, true) // a person starts it again after a restart (OD26)
			s.audit(ctx, p, agentAction(k, "start"), v.ID, "real agent started by hand in this process")
		}
		return AgentStatus{AccountID: v.ID, Kind: k, State: cur}, nil
	}
	if err := s.setAgentStateOf(ctx, v.ID, k, domain.AgentRunning); err != nil {
		return AgentStatus{}, fmt.Errorf("app.StartAgent: %w", err)
	}
	if v.Mode == domain.ModeReal {
		s.rt.setRealStarted(rk, true) // OD26: only a person's start lets a real agent trade
	}
	l := s.riskLimits(ctx, v.ID)
	budget := "$" + l.TradingBudget.String()
	if v.T212Trading() {
		budget = l.TradingBudget.String() + " (account currency)" // never "$" on Trading 212 (T212-f)
	}
	detail := "trading budget " + budget + "; entries at each 5-minute bar close"
	if k == domain.AgentCrypto {
		budget += ", crypto cap " + domain.PercentText(l.MaxCrypto)
		detail = "trading budget " + budget + " of it; entries in the crypto session (01:00–22:00 UTC)"
	}
	s.audit(ctx, p, agentAction(k, "start"), v.ID, "from "+string(cur)+", trading budget "+budget)
	s.emitFor(ctx, v.ID, p.Username, agentAction(k, "started"), domain.SeverityInfo, agentLabel(k)+" started on "+v.Name, detail)
	return AgentStatus{AccountID: v.ID, Kind: k, State: domain.AgentRunning}, nil
}

// agentNoun names the agent of kind k for people, in a sentence ("agent", "crypto agent").
func agentNoun(k domain.AgentKind) string {
	if k == domain.AgentCrypto {
		return "crypto agent"
	}
	return "agent"
}

// agentLabel is agentNoun at the start of a sentence.
func agentLabel(k domain.AgentKind) string {
	if k == domain.AgentCrypto {
		return "Crypto agent"
	}
	return "Agent"
}

// agentAction is the audit action or event kind of the agent of kind k: "agent.<what>" for
// the share agent (as always), "agent.crypto_<what>" for the crypto agent.
func agentAction(k domain.AgentKind, what string) string {
	if k == domain.AgentCrypto {
		return "agent.crypto_" + what
	}
	return "agent." + what
}

// realKey is the key of the agent of kind k in the runtime's realStarted marks: the account
// id for the share agent (as always), the account id with a suffix for the crypto agent.
func realKey(accountID string, k domain.AgentKind) string {
	if k == domain.AgentCrypto {
		return accountID + "|crypto"
	}
	return accountID
}

// cryptoLatchKey is the key of an account's crypto kill in the runtime's kill latches
// (never the account id itself: the account's kill switch is its own latch).
func cryptoLatchKey(accountID string) string { return accountID + "|crypto" }

// startableKind is startable for the agent of kind k.
func (s *Service) startableKind(ctx context.Context, a domain.Account, k domain.AgentKind) error {
	if k == domain.AgentCrypto {
		return s.cryptoStartable(ctx, a)
	}
	return s.startable(ctx, a)
}

// The states of the agent loop as SetAgentLoop records them (PLAN 6.13).
const (
	loopStarting int32 = iota // start-up has not decided yet (the zero value)
	loopRunning
	loopDown
)

// The reasons no agent can be started while the agent loop does not run (PLAN 6.13).
const (
	msgLoopStarting = "cactusTrade is still starting up (reconciling with eToro); try again in a minute"
	msgLoopDown     = "the agent loop is not running: start-up resume failed; restart cactusTrade"
)

// SetAgentLoop records whether this process's agent loop (the entries) runs. The composition
// root calls it once start-up has decided: true just before the loop starts, false when the
// OD5 resume failed and the loop stays off. Until then, and while it is false, StartAgent is
// refused with domain.ErrUnavailable and the panel says why (fail closed: an agent marked
// running without a loop would look active, never trade, and resume by itself on the next
// start).
func (s *Service) SetAgentLoop(running bool) {
	if running {
		s.loop.Store(loopRunning)
		return
	}
	s.loop.Store(loopDown)
}

// agentLoopBlocked says why no agent can be started now ("" = the agent loop runs). It is
// not part of startable, because the OD5 resume runs before the loop starts.
func (s *Service) agentLoopBlocked() string {
	switch s.loop.Load() {
	case loopRunning:
		return ""
	case loopStarting:
		return msgLoopStarting
	default:
		return msgLoopDown
	}
}

// The messages of the "missing setup" refusals (R22), for people: no field names.
const (
	msgNoKeys   = "The account's eToro keys are not set"
	msgKilled   = "The kill switch is on: an admin must reset it first"
	msgNoBudget = "Set a trading budget before starting the agent"
)

// startable says why an account's agent may not run (nil = it may): the conditions of
// StartAgent, also used by the OD5 resume. A real-money account also needs everything an
// entry there needs (realEntryBlocked: the deployment opt-in, an armed gate in force,
// reconciled, limits within the real ceilings; S8, PLAN 7.22).
func (s *Service) startable(ctx context.Context, a domain.Account) error {
	if a.OnPlatform() == domain.PlatformTrading212 {
		return s.t212Startable(ctx, a)
	}
	why := ""
	if a.Mode == domain.ModeReal && a.Tradable() {
		why = s.realEntryBlocked(ctx, a) // read once (review m2 of the lift)
	}
	switch {
	case !a.Tradable():
		return fmt.Errorf("%s: %w", a.Name, domain.ErrViewOnly)
	case a.Mode != domain.ModeDemo && a.Mode != domain.ModeReal:
		return fmt.Errorf("%s: %w", a.Name, domain.ErrRealModeGated)
	case why != "":
		return fmt.Errorf("%s: %s: %w", a.Name, why, domain.ErrRealModeGated)
	case s.d.Broker == nil || s.d.Market == nil:
		return fmt.Errorf("the eToro client is not configured: %w", domain.ErrUnavailable)
	case !s.hasKeys(ctx, a):
		return domain.MissingSetup(domain.MissingAccountKeys, msgNoKeys, domain.ErrCredentialsMissing)
	}
	switch killed, err := s.isKilled(ctx, a.ID); {
	case err != nil:
		return fmt.Errorf("reading the kill switch: %w: %w", err, domain.ErrUnavailable)
	case killed:
		return domain.MissingSetup(domain.MissingKillReset, msgKilled, domain.ErrConflict)
	}
	l := s.riskLimits(ctx, a.ID)
	if err := l.Validate(); err != nil {
		return err
	}
	if l.TradingBudget <= 0 {
		return domain.MissingSetup(domain.MissingTradingBudget, msgNoBudget, domain.Invalid("tradingBudgetCents", msgNoBudget))
	}
	if rc := s.Reconciled(a.ID); !rc.OK {
		return domain.MissingSetup(domain.MissingReconcile, fmt.Sprintf("The account is not reconciled (%s)", rc.Reason), domain.ErrConflict)
	}
	return nil
}

// setAgentState writes an account's agent state and announces it on the bus.
func (s *Service) setAgentState(ctx context.Context, accountID string, st domain.AgentState) error {
	return s.setAgentStateOf(ctx, accountID, domain.AgentShares, st)
}

// setAgentStateOf is setAgentState for the agent of kind k.
func (s *Service) setAgentStateOf(ctx context.Context, accountID string, k domain.AgentKind, st domain.AgentState) error {
	if st != domain.AgentRunning {
		s.rt.setRealStarted(realKey(accountID, k), false) // first, so a failed write still stops real entries (OD26)
	}
	prev := s.agentStateOf(ctx, accountID, k)
	now := s.d.Clock.Now().UTC()
	if err := s.d.Store.Settings().Set(ctx, agentStateKeyOf(accountID, k), string(st), now); err != nil {
		return err
	}
	// Remember when the state last changed (for "running for 2 h 5 min"). Writing the same
	// state again (a resume after a restart) keeps the time it started.
	if prev != st {
		if err := s.d.Store.Settings().Set(ctx, agentSinceKeyOf(accountID, k), now.Format(time.RFC3339Nano), now); err != nil {
			s.d.Log.WarnContext(ctx, "storing when the agent state changed failed", "err", err)
		}
	}
	s.publishAgentStateOf(accountID, k, st)
	return nil
}

// PauseAgent pauses a running agent (agent.control, trade access; a web session or an API
// key, OD11): no new entries, while the supervisor keeps closing what is due (D21). The
// limits stay locked until the agent is stopped.
func (s *Service) PauseAgent(ctx context.Context, p Principal, accountID string) (AgentStatus, error) {
	return s.PauseAgentKind(ctx, p, accountID, domain.AgentShares)
}

// PauseAgentKind pauses the account's running agent of kind k under PauseAgent's rules.
func (s *Service) PauseAgentKind(ctx context.Context, p Principal, accountID string, k domain.AgentKind) (AgentStatus, error) {
	return s.haltAgent(ctx, p, accountID, k, domain.AgentPaused)
}

// StopAgent stops the agent (agent.control, trade access; a web session or an API key):
// no new entries, exits continue, and the limits may be changed.
func (s *Service) StopAgent(ctx context.Context, p Principal, accountID string) (AgentStatus, error) {
	return s.StopAgentKind(ctx, p, accountID, domain.AgentShares)
}

// StopAgentKind stops the account's agent of kind k under StopAgent's rules (the limits may
// change once both agents are stopped).
func (s *Service) StopAgentKind(ctx context.Context, p Principal, accountID string, k domain.AgentKind) (AgentStatus, error) {
	return s.haltAgent(ctx, p, accountID, k, domain.AgentStopped)
}

func (s *Service) haltAgent(ctx context.Context, p Principal, accountID string, k domain.AgentKind, to domain.AgentState) (AgentStatus, error) {
	if !k.Valid() {
		return AgentStatus{}, domain.Invalid("kind", "shares or crypto")
	}
	verbs := map[domain.AgentState]string{domain.AgentPaused: "pause", domain.AgentStopped: "stop"}
	v, err := s.controlled(ctx, p, accountID, domain.PermAgentControl, false, verbs[to]+" the "+agentNoun(k))
	if err != nil {
		return AgentStatus{}, err
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	cur := s.agentStateOf(ctx, v.ID, k)
	switch {
	case cur == to:
		return AgentStatus{AccountID: v.ID, Kind: k, State: cur}, nil
	case cur == domain.AgentKilled && k == domain.AgentCrypto:
		return AgentStatus{}, fmt.Errorf("%s: %w", msgCryptoKilled, domain.ErrConflict)
	case cur == domain.AgentKilled:
		return AgentStatus{}, s.fixable(p, v, domain.MissingSetup(domain.MissingKillReset, msgKilled, domain.ErrConflict))
	case to == domain.AgentPaused && cur != domain.AgentRunning:
		return AgentStatus{}, fmt.Errorf("only a running %s can be paused (it is %s): %w", agentNoun(k), cur, domain.ErrConflict)
	}
	if err := s.setAgentStateOf(ctx, v.ID, k, to); err != nil {
		return AgentStatus{}, fmt.Errorf("app.%sAgent: %w", verbs[to], err)
	}
	s.audit(ctx, p, agentAction(k, verbs[to]), v.ID, "from "+string(cur))
	s.emitFor(ctx, v.ID, p.Username, agentAction(k, string(to)), domain.SeverityInfo, agentLabel(k)+" "+string(to)+" on "+v.Name,
		"no new entries; positions due are still closed by the supervisor")
	return AgentStatus{AccountID: v.ID, Kind: k, State: to}, nil
}

// Kill turns the kill switch on (agent.kill, trade access; a web session or an API key,
// OD11). The kill is persisted first (risk state and agent state), then the running entry
// pipeline is cancelled and waited for, then every pending open order of ours is cancelled
// and every position cactusTrade opened is closed through the executor (OD1: never anyone
// else's). Closes are sent without waiting for each other, so they stay within eToro's
// execution quota, which the eToro client's limiter paces (D12: at most 15 positions).
// Killing again flattens again. Audited, with an event.
func (s *Service) Kill(ctx context.Context, p Principal, accountID, reason string) (KillReport, error) {
	v, err := s.controlled(ctx, p, accountID, domain.PermKillSwitch, false, "the kill switch")
	if err != nil {
		return KillReport{}, err
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	why := "manual kill by " + p.Username
	if r := strings.TrimSpace(reason); r != "" {
		why += ": " + truncate(r, 200)
	}
	rep := KillReport{AccountID: v.ID}
	// Once authorized, the kill runs to the end even if the caller goes away (a closed
	// browser tab must not stop the closes), as force close does.
	ctx = context.WithoutCancel(ctx)
	already, announce, terr := s.tripLocked(ctx, v.Account, p, why, "")
	defer announce() // the gate disarm's event and e-mails wait for the flatten (review minor 4)
	rep.Already = already
	if terr != nil {
		// Exits must work even when the kill could not be stored: flatten anyway.
		rep.Errors = append(rep.Errors, "persisting the kill: "+terr.Error())
	}
	// Wait for a running tick to unwind (its context is cancelled): no entry is placed once
	// the flattening starts, and later ticks see the kill.
	locks.entry.Lock()
	defer locks.entry.Unlock()
	s.flatten(ctx, v.Account, domain.ExitKilled, "the kill switch is on", &rep, "")
	if terr != nil {
		return rep, fmt.Errorf("app.Kill: %w", terr)
	}
	return rep, nil
}

// flatten cancels every pending open order of ours and then closes every agent position
// (OD1: never anyone else's), sending each request once without polling (the supervisor
// follows them up). The kill switch, the crypto kill and the force close (R24) share it; why
// is the reason for people, recorded with exit on each cancel and close. only limits it to
// one asset class, as stored with the order or position (never guessed): "" is everything,
// domain.AssetCrypto only crypto (the crypto kill, R96 96.9). A real-money account is
// flattened too, whatever its gate's state (S7, PLAN 7.21: exits always work; each close and
// cancel carries an exit permit).
func (s *Service) flatten(ctx context.Context, a domain.Account, exit domain.ExitReason, why string, rep *KillReport, only domain.AssetClass) {
	if a.T212Trading() {
		if only.Crypto() {
			return // Trading 212 has no crypto (R96)
		}
		s.t212Flatten(ctx, a, exit, why, rep)
		return
	}
	if !a.Tradable() || s.d.Broker == nil {
		return // nothing of ours can be there
	}
	sup := SupervisorReport{AccountID: a.ID, Killed: exit == domain.ExitKilled, flatten: why, only: only}
	s.superviseOrders(ctx, a, &sup)
	rep.Cancelled = sup.Cancelled
	rep.Errors = append(rep.Errors, sup.Errors...)
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		rep.Errors = append(rep.Errors, "reading the agent positions: "+err.Error())
		return
	}
	for _, ap := range ours {
		if only != "" && ap.Asset.Norm() != only.Norm() {
			if !ap.Asset.Known() {
				rep.Errors = append(rep.Errors, fmt.Sprintf("position %d has an unknown asset class (%q): left to the account's kill switch", ap.PositionID, ap.Asset))
			}
			continue
		}
		if _, err := s.closePosition(ctx, a, ap, string(exit)+": "+why, nil); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("closing position %d: %v", ap.PositionID, err))
			continue
		}
		rep.Closing++
	}
	if exit == domain.ExitKilled && only == "" {
		// D99: the kill switch also closes the shorts under an open ownership hold (never one
		// resolved as the holder's); the force close and the crypto kill do not.
		pf, err := s.d.Broker.Portfolio(ports.WithAccount(ctx, a))
		if err != nil {
			rep.Errors = append(rep.Errors, "reading the portfolio for the held shorts: "+err.Error())
			return
		}
		n, problems := s.closeSuspectShorts(ctx, a, pf, true, s.d.Clock.Now(), s.riskLimitsFor(ctx, a))
		rep.Closing += n
		rep.Errors = append(rep.Errors, problems...)
	}
}

// truncate cuts s to at most n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// ResetPhrase is what an admin types to reset an account's kill switch (OD10).
func ResetPhrase(accountName string) string { return "RESET " + accountName }

// ResetKill turns the kill switch off (OD10): admin only, in a web session, with the typed
// phrase "RESET <account name>". The high-water mark becomes the current equity (read from
// eToro now; without it nothing is reset), and the agent comes back stopped (on eToro a
// running or paused crypto agent too). Audited, with an event.
func (s *Service) ResetKill(ctx context.Context, p Principal, accountID, confirm string) (AgentStatus, error) {
	v, err := s.controlled(ctx, p, accountID, domain.PermKillSwitch, true, "resetting the kill switch")
	if err != nil {
		return AgentStatus{}, err
	}
	if p.Role != domain.RoleAdmin {
		return AgentStatus{}, fmt.Errorf("only an admin can reset the kill switch: %w", domain.ErrForbidden)
	}
	if strings.TrimSpace(confirm) != ResetPhrase(v.Name) {
		return AgentStatus{}, domain.Invalid("confirm", fmt.Sprintf("type %q to confirm", ResetPhrase(v.Name)))
	}
	if err := s.resetKillable(ctx, v.ID); err != nil {
		return AgentStatus{}, err
	}
	// The equity is read before the control lock is taken (PLAN 6.13, as review m5 did for
	// SetRiskLimits): a Kill never waits for this call. eToro's portfolio, or the Trading 212
	// account as the risk engine weighs it.
	eq, err := s.resetEquity(ctx, v)
	if err != nil {
		return AgentStatus{}, err
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	// Checked again under the lock: a concurrent reset may have finished meanwhile.
	if err := s.resetKillable(ctx, v.ID); err != nil {
		return AgentStatus{}, err
	}
	s.rt.clearRealStarts(v.ID) // both agents come back stopped: a person starts each again (96.19a)
	// The crypto agent comes back stopped too (D94; review 2026-12-05, major 1): a crypto state
	// left running by a kill that could not read it never trades again after the reset. When
	// it cannot be confirmed, nothing is reset (fail closed); a killed crypto agent stays killed.
	if v.OnPlatform() != domain.PlatformTrading212 {
		if err := s.stopCryptoAgent(ctx, v.Account, p, "the kill switch was reset"); err != nil {
			return AgentStatus{}, fmt.Errorf("app.ResetKill: stopping the crypto agent: %w: %w", err, domain.ErrUnavailable)
		}
	}
	old, err := s.clearKill(ctx, v.ID, eq)
	if err != nil {
		return AgentStatus{}, fmt.Errorf("app.ResetKill: %w", err)
	}
	if err := s.setAgentState(ctx, v.ID, domain.AgentStopped); err != nil {
		return AgentStatus{}, fmt.Errorf("app.ResetKill: %w", err)
	}
	s.rt.clearKillLatch(v.ID)
	s.audit(ctx, p, "agent.kill_reset", v.ID, fmt.Sprintf("kill reason %q; high-water mark $%s -> $%s", old.KillReason, old.State.HighWaterMark, eq.Equity()))
	s.emitFor(ctx, v.ID, p.Username, "agent.kill_reset", domain.SeverityWarning, "Kill switch reset on "+v.Name,
		fmt.Sprintf("high-water mark set to the current equity $%s; the agent is stopped until someone starts it", eq.Equity()))
	return AgentStatus{AccountID: v.ID, State: domain.AgentStopped}, nil
}

// resetKillable refuses a reset unless the account's kill switch is on.
func (s *Service) resetKillable(ctx context.Context, accountID string) error {
	killed, err := s.isKilled(ctx, accountID)
	switch {
	case err != nil:
		return fmt.Errorf("app.ResetKill: reading the kill switch: %w", err)
	case !killed:
		return fmt.Errorf("the kill switch is not on: %w", domain.ErrConflict)
	}
	return nil
}

// clearKill stores the risk state without the kill and with the high-water mark at equity
// (versioned, retried on a conflict) and returns the state before.
func (s *Service) clearKill(ctx context.Context, accountID string, equity domain.EquitySplit) (domain.AccountRiskState, error) {
	for range 3 {
		cur, err := s.d.Store.RiskStates().Get(ctx, accountID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			cur = domain.AccountRiskState{AccountID: accountID}
		case err != nil:
			return cur, err
		}
		next := cur
		next.State.Killed, next.KillReason, next.KillDetail, next.KilledAt = false, "", "", time.Time{}
		now := s.d.Clock.Now().UTC()
		next.State.HighWaterMark, next.UpdatedAt = equity.Equity(), now
		next.MarkHighWater(now, equity)
		if _, err := s.d.Store.RiskStates().Put(ctx, next); !errors.Is(err, domain.ErrConflict) {
			return cur, err
		}
	}
	return domain.AccountRiskState{}, fmt.Errorf("the risk state kept changing: %w", domain.ErrConflict)
}

// ResumeOutcome is what the OD5 resume decided for one account's agent.
type ResumeOutcome struct {
	AccountID string
	// Kind is the agent it is about (the share agent or the crypto agent, D94).
	Kind  domain.AgentKind
	State domain.AgentState
	// Reason says why the agent did not resume ("" = it resumed).
	Reason string
}

// ResumeAgents decides, after start-up reconciliation, what happens to the agents that were
// running before the restart (OD5, owner): an agent resumes by itself only when its account
// reconciled cleanly in this process, is demo, not killed, has valid limits with a budget
// and keys; otherwise it comes back paused (killed when the kill switch is on), exits stay
// active, and a warning event (an alert) says why. A real-money agent never resumes by itself
// (OD26): it always comes back paused with an alert. Either way an event records it. It must
// run after ReconcileAll and before the agent loop (4.14). The crypto agent (D94) follows the
// same rules with its own conditions (cryptoStartable); it comes back killed only when its own
// kill is on.
func (s *Service) ResumeAgents(ctx context.Context) ([]ResumeOutcome, error) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.ResumeAgents: %w", err)
	}
	var out []ResumeOutcome
	for _, a := range as {
		for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
			if s.agentStateOf(ctx, a.ID, k) != domain.AgentRunning {
				continue
			}
			out = append(out, s.resume(ctx, a, k))
		}
	}
	return out, nil
}

func (s *Service) resume(ctx context.Context, a domain.Account, k domain.AgentKind) ResumeOutcome {
	locks := s.rt.agent(a.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	r := ResumeOutcome{AccountID: a.ID, Kind: k, State: domain.AgentRunning}
	err := s.startableKind(ctx, a, k)
	if err == nil && a.Mode == domain.ModeReal {
		err = fmt.Errorf("a real-money agent never resumes by itself after a restart (OD26): start it again by hand: %w", domain.ErrRealModeGated)
	}
	if err != nil {
		r.State, r.Reason = domain.AgentPaused, err.Error()
		killed, kerr := s.isKilled(ctx, a.ID)
		if k == domain.AgentCrypto {
			killed, kerr = s.cryptoKilled(ctx, a.ID)
		}
		if killed || kerr != nil {
			r.State = domain.AgentKilled
		}
		if serr := s.setAgentStateOf(ctx, a.ID, k, r.State); serr != nil {
			r.Reason += "; storing the state failed: " + serr.Error()
		}
		s.audit(ctx, Principal{}, agentAction(k, "resume_refused"), a.ID, r.Reason)
		s.emitFor(ctx, a.ID, "", agentAction(k, "resume_refused"), domain.SeverityWarning, agentLabel(k)+" on "+a.Name+" did not resume after the restart",
			"it is "+string(r.State)+" because "+r.Reason+". Positions due are still closed by the supervisor.")
		return r
	}
	s.audit(ctx, Principal{}, agentAction(k, "resume"), a.ID, "after a clean reconciliation")
	s.emitFor(ctx, a.ID, "", agentAction(k, "resumed"), domain.SeverityInfo, agentLabel(k)+" on "+a.Name+" resumed after the restart",
		"the account reconciled cleanly with eToro")
	return r
}
