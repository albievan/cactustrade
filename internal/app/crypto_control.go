package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
)

// The crypto agent's control (R96 96.8–96.9; owner's decisions D92, D94): its lever, the
// conditions of its start, its own kill and that kill's reset. The crypto agent is a second
// agent record per eToro account with its own state (agent.crypto.state.<id>); it shares the
// account's control lock and entry lock with the share agent, so the limits change only while
// both are stopped and two agents never pass the cash check against the same cash.

// cryptoLeverKey is the setting of an account's crypto lever (D92): "on" or "off".
func cryptoLeverKey(accountID string) string { return "crypto.enabled." + accountID }

const (
	cryptoLeverOn  = "on"
	cryptoLeverOff = "off"
)

// The reasons a crypto agent may not start, for people.
const (
	msgCryptoKilled = "The crypto agent was killed: an admin must reset it first"
	msgCryptoLever  = "Switch crypto trading on for this account first (the crypto lever)"
	msgCryptoNoCoin = "Add at least one coin to the crypto watchlist first"
	msgCryptoNoCap  = "Set a crypto cap above 0 % in the risk limits first"
	msgCryptoT212   = "crypto is traded on eToro only, never on Trading 212"
)

// cryptoT212Refusal is the refusal of any crypto action on a Trading 212 account: a
// domain.PlatformError (400 on every route), never a bare ErrInvalid (review 2026-12-05).
func cryptoT212Refusal(accountName string) error {
	return &domain.PlatformError{Msg: accountName + ": " + msgCryptoT212}
}

// cryptoStartable says why the account's crypto agent may not run (nil = it may): an eToro
// account (never Trading 212), everything the share agent needs (startable: keys, no account
// kill, valid limits with a budget, reconciled; on a real-money account also everything a real
// entry needs, realEntryBlocked: the owner's consent (RealConsentFor), CACTUSTRADE_REAL_TRADING
// on, the gate armed and in force, limits within the real ceilings, so a crypto cap of at most
// RealMaxCrypto), no crypto kill, the lever on, at least one coin on the crypto watchlist and a
// crypto cap above 0. Real crypto is allowed since D98 (R97 96.19b); a real entry still needs
// the crypto agent started by a person in this process and a fresh permit (realEntryPermit).
// Any read error refuses (CLAUDE.md §2.6).
func (s *Service) cryptoStartable(ctx context.Context, a domain.Account) error {
	if a.OnPlatform() == domain.PlatformTrading212 {
		return cryptoT212Refusal(a.Name)
	}
	if err := s.startable(ctx, a); err != nil {
		return err
	}
	switch killed, err := s.cryptoKilled(ctx, a.ID); {
	case err != nil:
		return fmt.Errorf("reading the crypto kill: %w: %w", err, domain.ErrUnavailable)
	case killed:
		return fmt.Errorf("%s: %w", msgCryptoKilled, domain.ErrConflict)
	}
	switch on, err := s.readCryptoLever(ctx, a.ID); {
	case err != nil:
		return fmt.Errorf("reading the crypto lever: %w: %w", err, domain.ErrUnavailable)
	case !on:
		return fmt.Errorf("%s: %w", msgCryptoLever, domain.ErrConflict)
	}
	switch coins, err := s.d.Store.CryptoWatchlist().List(ctx, a.ID); {
	case err != nil:
		return fmt.Errorf("reading the crypto watchlist: %w: %w", err, domain.ErrUnavailable)
	case len(coins) == 0:
		return fmt.Errorf("%s: %w", msgCryptoNoCoin, domain.ErrConflict)
	}
	if l := s.riskLimits(ctx, a.ID); l.MaxCrypto <= 0 {
		return domain.Invalid("maxCryptoBp", msgCryptoNoCap)
	}
	return nil
}

// cryptoKilled reports whether the account's crypto agent is killed: latched in this process,
// or stored. A read error counts as killed (fail closed) and is returned.
func (s *Service) cryptoKilled(ctx context.Context, accountID string) (bool, error) {
	if s.rt.killLatched(cryptoLatchKey(accountID)) {
		return true, nil
	}
	st, err := s.readAgentStateOf(ctx, accountID, domain.AgentCrypto)
	if err != nil {
		return true, err
	}
	return st == domain.AgentKilled, nil
}

// readCryptoLever reads the account's crypto lever: never set is off; a read error is
// returned (callers refuse on it).
func (s *Service) readCryptoLever(ctx context.Context, accountID string) (bool, error) {
	v, err := s.d.Store.Settings().Get(ctx, cryptoLeverKey(accountID))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	}
	return v == cryptoLeverOn, nil
}

// CryptoLeverView is an account's crypto lever as the web UI shows it (D92).
type CryptoLeverView struct {
	AccountID string
	// On: crypto may be traded on the account (with at least one coin on its crypto watchlist
	// and a crypto cap above 0). Unreadable reads as off.
	On bool
	// CanEdit: the caller may switch it (the account's owner in a web session, on an eToro
	// account); EditBlocked says why not ("" when CanEdit).
	CanEdit     bool
	EditBlocked string
}

// CryptoLever returns an account's crypto lever (view access; accountID "" is the caller's
// current account).
func (s *Service) CryptoLever(ctx context.Context, p Principal, accountID string) (CryptoLeverView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return CryptoLeverView{}, err
	}
	on, err := s.readCryptoLever(ctx, v.ID)
	if err != nil {
		s.d.Log.WarnContext(ctx, "reading the crypto lever failed; showing it off", "account", v.ID, "err", err)
	}
	out := CryptoLeverView{AccountID: v.ID, On: on && err == nil, EditBlocked: cryptoLeverBlocked(p, v)}
	out.CanEdit = out.EditBlocked == ""
	return out, nil
}

// cryptoLeverBlocked says why p may not switch account v's crypto lever ("" = it may).
func cryptoLeverBlocked(p Principal, v domain.AccountView) string {
	switch {
	case v.OnPlatform() == domain.PlatformTrading212:
		return "Crypto is traded on eToro only"
	case !v.Access.AtLeast(domain.AccessOwner):
		return "Only the account's owner can change this"
	case p.Via != ViaSession:
		return "This can only be changed in the web UI, not with an API key"
	}
	return ""
}

// SetCryptoLever switches an account's crypto lever (D92): the account's owner, in a web
// session, on an eToro account, whatever the agents' states. Switching it off stops a
// running or paused crypto agent (a killed one stays killed); its positions are still closed
// by the supervisor. Audited with the old and new value, and announced when it changed.
func (s *Service) SetCryptoLever(ctx context.Context, p Principal, accountID string, on bool) (CryptoLeverView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return CryptoLeverView{}, err
	}
	if why := cryptoLeverBlocked(p, v); why != "" {
		if v.OnPlatform() == domain.PlatformTrading212 {
			return CryptoLeverView{}, cryptoT212Refusal(v.Name)
		}
		return CryptoLeverView{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	old, rerr := s.readCryptoLever(ctx, v.ID)
	val, text := cryptoLeverOff, "off: the crypto agent cannot start, and a running one was stopped (its positions are still closed by the supervisor)"
	if on {
		val, text = cryptoLeverOn, "on: the crypto agent may be started (it needs a coin on the crypto watchlist and a crypto cap)"
	}
	if err := s.d.Store.Settings().Set(ctx, cryptoLeverKey(v.ID), val, s.d.Clock.Now().UTC()); err != nil {
		return CryptoLeverView{}, fmt.Errorf("app.SetCryptoLever: %w", err)
	}
	var serr error
	if !on {
		serr = s.stopCryptoAgent(ctx, v.Account, p, "the crypto lever was switched off")
	}
	s.audit(ctx, p, "crypto.lever_changed", v.ID, fmt.Sprintf("on old=%t new=%t", old && rerr == nil, on))
	if old != on || rerr != nil {
		s.emitFor(ctx, v.ID, p.Username, "crypto.lever_changed", domain.SeverityWarning, "Crypto trading on "+v.Name+" switched "+val, "Crypto trading is now "+text+".")
	}
	if serr != nil {
		return CryptoLeverView{}, fmt.Errorf("app.SetCryptoLever: stopping the crypto agent: %w", serr)
	}
	return s.CryptoLever(ctx, p, v.ID)
}

// stopCryptoAgent moves a running or paused crypto agent to stopped (a stopped or killed one
// is left as it is), audited with why; the caller holds the account's control lock. The
// account's kill switch, its drawdown trip, a force close, a real-trading disarm, the account
// kill's reset and the crypto lever switched off use it. When the crypto state cannot be read
// it is written stopped all the same (unless the crypto kill is latched in this process: a
// killed agent stays killed) and the read error is returned, so an unreadable state never
// leaves a running crypto agent behind (review 2026-12-05, major 1).
func (s *Service) stopCryptoAgent(ctx context.Context, a domain.Account, p Principal, why string) error {
	st, rerr := s.readAgentStateOf(ctx, a.ID, domain.AgentCrypto)
	if rerr != nil {
		if s.rt.killLatched(cryptoLatchKey(a.ID)) {
			return fmt.Errorf("reading the crypto agent's state: %w", rerr)
		}
		st = "unknown"
	} else if st != domain.AgentRunning && st != domain.AgentPaused {
		return nil
	}
	if err := s.setAgentStateOf(ctx, a.ID, domain.AgentCrypto, domain.AgentStopped); err != nil {
		return errors.Join(rerr, err)
	}
	s.audit(ctx, p, agentAction(domain.AgentCrypto, "stop"), a.ID, "from "+string(st)+": "+why)
	s.emitFor(ctx, a.ID, p.Username, agentAction(domain.AgentCrypto, string(domain.AgentStopped)), domain.SeverityInfo,
		"Crypto agent stopped on "+a.Name, why+"; crypto positions due are still closed by the supervisor")
	if rerr != nil {
		return fmt.Errorf("reading the crypto agent's state (it was written stopped all the same): %w", rerr)
	}
	return nil
}

// cryptoKillEffect says what a crypto kill does and does not do.
const cryptoKillEffect = "New crypto entries are stopped. Only the crypto positions cactusTrade opened are closed and its pending crypto orders cancelled; " +
	"the share agent and its positions are left alone. An admin must reset the crypto agent with the typed phrase."

// KillCrypto kills the account's crypto agent (D94; agent.kill, trade access, a web session or
// an API key, like Kill). The crypto kill is stored first (crypto agent state killed, latched
// in memory), then the account's running crypto pass (never the share pass) is cancelled and
// the tick waited for, then only the
// pending crypto open orders of ours are cancelled and only cactusTrade's crypto positions
// closed (the asset class as stored with each, never guessed). The account's risk state and
// the share agent are untouched. While it is killed the supervisor keeps closing crypto
// positions. Killing again flattens again. Audited, with an event.
func (s *Service) KillCrypto(ctx context.Context, p Principal, accountID, reason string) (KillReport, error) {
	v, err := s.controlled(ctx, p, accountID, domain.PermKillSwitch, false, "the crypto kill")
	if err != nil {
		return KillReport{}, err
	}
	if v.OnPlatform() == domain.PlatformTrading212 {
		return KillReport{}, fmt.Errorf("app.KillCrypto: %w", cryptoT212Refusal(v.Name))
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	why := "crypto kill by " + p.Username
	if r := strings.TrimSpace(reason); r != "" {
		why += ": " + truncate(r, 200)
	}
	// Once authorized, it runs to the end even if the caller goes away, as Kill does.
	ctx = context.WithoutCancel(ctx)
	rep := KillReport{AccountID: v.ID}
	s.rt.latchKill(cryptoLatchKey(v.ID)) // first: it holds even if the write below fails
	s.rt.setRealStarted(realKey(v.ID, domain.AgentCrypto), false)
	cur := s.agentStateOf(ctx, v.ID, domain.AgentCrypto)
	rep.Already = cur == domain.AgentKilled
	serr := s.setAgentStateOf(ctx, v.ID, domain.AgentCrypto, domain.AgentKilled)
	if serr != nil {
		rep.Errors = append(rep.Errors, "persisting the crypto kill: "+serr.Error())
		s.publishAgentStateOf(v.ID, domain.AgentCrypto, domain.AgentKilled) // latched in memory all the same
	}
	// Only the crypto pass is cancelled (its own child context): an in-flight share entry of
	// the same tick goes on. A crypto pass not started yet finds the agent killed.
	s.rt.cancelCrypto(v.ID)
	if !rep.Already {
		s.audit(ctx, p, agentAction(domain.AgentCrypto, "kill"), v.ID, why)
		s.emitFor(ctx, v.ID, p.Username, agentAction(domain.AgentCrypto, "killed"), domain.SeverityDanger, "Crypto agent killed on "+v.Name, why+". "+cryptoKillEffect)
	}
	locks.entry.Lock()
	defer locks.entry.Unlock()
	s.flatten(ctx, v.Account, domain.ExitKilled, "the crypto agent was killed", &rep, domain.AssetCrypto)
	if serr != nil {
		return rep, fmt.Errorf("app.KillCrypto: %w", serr)
	}
	return rep, nil
}

// CryptoResetPhrase is what an admin types to reset an account's crypto kill.
func CryptoResetPhrase(accountName string) string { return "RESET CRYPTO " + accountName }

// ResetCryptoKill resets the account's crypto kill: admin only, in a web session, with the
// typed phrase "RESET CRYPTO <account name>". The crypto agent comes back stopped; the
// account's kill switch and risk state are untouched. Audited, with an event.
func (s *Service) ResetCryptoKill(ctx context.Context, p Principal, accountID, confirm string) (AgentStatus, error) {
	v, err := s.controlled(ctx, p, accountID, domain.PermKillSwitch, true, "resetting the crypto kill")
	if err != nil {
		return AgentStatus{}, err
	}
	if p.Role != domain.RoleAdmin {
		return AgentStatus{}, fmt.Errorf("only an admin can reset the crypto kill: %w", domain.ErrForbidden)
	}
	if strings.TrimSpace(confirm) != CryptoResetPhrase(v.Name) {
		return AgentStatus{}, domain.Invalid("confirm", fmt.Sprintf("type %q to confirm", CryptoResetPhrase(v.Name)))
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	switch killed, err := s.cryptoKilled(ctx, v.ID); {
	case err != nil:
		return AgentStatus{}, fmt.Errorf("app.ResetCryptoKill: reading the crypto kill: %w", err)
	case !killed:
		return AgentStatus{}, fmt.Errorf("the crypto agent is not killed: %w", domain.ErrConflict)
	}
	if err := s.setAgentStateOf(ctx, v.ID, domain.AgentCrypto, domain.AgentStopped); err != nil {
		return AgentStatus{}, fmt.Errorf("app.ResetCryptoKill: %w", err)
	}
	s.rt.clearKillLatch(cryptoLatchKey(v.ID))
	s.audit(ctx, p, agentAction(domain.AgentCrypto, "kill_reset"), v.ID, "crypto agent stopped")
	s.emitFor(ctx, v.ID, p.Username, agentAction(domain.AgentCrypto, "kill_reset"), domain.SeverityWarning, "Crypto kill reset on "+v.Name,
		"the crypto agent is stopped until someone starts it")
	return AgentStatus{AccountID: v.ID, Kind: domain.AgentCrypto, State: domain.AgentStopped}, nil
}
