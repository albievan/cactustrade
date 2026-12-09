package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// Ownership holds (PLAN R97, owner's decision D96, 2026-12-05: "make sure that any trades not
// done by cactusTrader will not be touched or traded or closed"). A position cactusTrade
// cannot prove it opened is held for a person (reconcile.go): never adopted, reopened or
// closed, and while any hold of an eToro account is open no new entry is made on it. Exits of
// the positions cactusTrade did prove keep working.

// entryHoldBlock says why the account's open ownership holds refuse a new entry ("" = none):
// an open hold, or an unreadable hold store (fail closed, CLAUDE.md §2.6).
func (s *Service) entryHoldBlock(ctx context.Context, accountID string) string {
	hs, err := s.d.Store.OwnershipHolds().ListOpen(ctx, accountID)
	switch {
	case err != nil:
		return "the ownership holds cannot be read: " + err.Error()
	case len(hs) > 0:
		return openHoldsProblem(hs)
	}
	return ""
}

// heldPosition reports whether an eToro position is under an ownership hold that keeps
// cactusTrade's hands off it: open or resolved as the holder's (D96). A hold resolved as
// cactusTrade's does not. A read error is returned (the caller fails closed: it does not
// touch the position).
func (s *Service) heldPosition(ctx context.Context, accountID string, positionID int64) (bool, error) {
	h, err := s.d.Store.OwnershipHolds().Get(ctx, accountID, positionID, "")
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return false, nil
	case err != nil:
		return true, fmt.Errorf("reading the ownership hold of position %d: %w", positionID, err)
	}
	return h.Resolution != domain.HoldOurs, nil
}

// OwnershipHoldView is a hold for people: the hold and its instrument's symbol when known.
type OwnershipHoldView struct {
	domain.OwnershipHold
	Symbol string
}

// OwnershipHoldsView is an account's holds and whether the caller may resolve them.
type OwnershipHoldsView struct {
	AccountID string
	Holds     []OwnershipHoldView
	// Open counts the open holds (any one stops the account's new entries).
	Open       int
	CanResolve bool
	// ResolveBlocked says why the caller may not resolve them ("" when CanResolve).
	ResolveBlocked string
	// Ledgers are, on a Trading 212 account, the tickers where cactusTrade holds shares or has
	// counted the holder's (R97 97.8): how the pooled position splits.
	Ledgers []T212LedgerView
}

// T212LedgerView is one ticker's split for people: the holder's shares and what is left of
// cactusTrade's, at the last decided reading.
type T212LedgerView struct {
	Ticker    string
	Symbol    string
	Holder    domain.Micros
	Ours      domain.Micros
	Quantity  domain.Micros
	UpdatedAt time.Time
}

// holdResolveBlocked says why p may not resolve the holds of account v ("" = may): only in a
// web session (never an API key), and only the account's owner or an admin with trade
// access.
func holdResolveBlocked(p Principal, v domain.AccountView) string {
	switch {
	case p.Via != ViaSession:
		return "only in the web UI, not with an API key"
	case v.Access == domain.AccessOwner, p.Role == domain.RoleAdmin && v.Access.AtLeast(domain.AccessTrade):
		return ""
	}
	return "only the account's owner or an admin with trade access can say whose a position is"
}

// OwnershipHolds lists an account's ownership holds, open and resolved, oldest first (view
// access; any agent account). accountID "" is the caller's current account.
func (s *Service) OwnershipHolds(ctx context.Context, p Principal, accountID string) (OwnershipHoldsView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return OwnershipHoldsView{}, err
	}
	hs, err := s.d.Store.OwnershipHolds().List(ctx, v.ID)
	if err != nil {
		return OwnershipHoldsView{}, fmt.Errorf("app.OwnershipHolds: %w", err)
	}
	out := OwnershipHoldsView{AccountID: v.ID, Holds: make([]OwnershipHoldView, 0, len(hs)), Open: domain.OpenHolds(hs)}
	for _, h := range hs {
		out.Holds = append(out.Holds, s.holdView(ctx, h))
	}
	out.ResolveBlocked = holdResolveBlocked(p, v)
	out.CanResolve = out.ResolveBlocked == ""
	if v.OnPlatform() == domain.PlatformTrading212 {
		if out.Ledgers, err = s.t212LedgerViews(ctx, v.ID); err != nil {
			return OwnershipHoldsView{}, fmt.Errorf("app.OwnershipHolds: %w", err)
		}
	}
	return out, nil
}

// t212LedgerViews are the account's ledgers with something to show (the holder's shares or
// cactusTrade's), by ticker.
func (s *Service) t212LedgerViews(ctx context.Context, accountID string) ([]T212LedgerView, error) {
	ls, err := s.d.Store.T212Ledgers().List(ctx, accountID)
	if err != nil {
		return nil, err
	}
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, accountID)
	if err != nil {
		return nil, err
	}
	ms, err := s.d.Store.InstrumentMatches().List(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var out []T212LedgerView
	for _, l := range ls {
		v := T212LedgerView{Ticker: l.Ticker, Holder: l.Holder, Ours: l.Ours(t212Recorded(ours, l.Ticker)), Quantity: l.Seen, UpdatedAt: l.UpdatedAt}
		if v.Holder <= 0 && v.Ours <= 0 {
			continue
		}
		if i := slices.IndexFunc(ms, func(m domain.InstrumentMatch) bool { return m.Ticker == l.Ticker }); i >= 0 {
			if in, _, err := s.d.Store.Instruments().Get(ctx, ms[i].Instrument); err == nil {
				v.Symbol = in.Symbol
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) holdView(ctx context.Context, h domain.OwnershipHold) OwnershipHoldView {
	hv := OwnershipHoldView{OwnershipHold: h}
	if h.Instrument > 0 {
		if in, _, err := s.d.Store.Instruments().Get(ctx, h.Instrument); err == nil {
			hv.Symbol = in.Symbol
		}
	}
	return hv
}

// ResolveOwnershipHold records whose a held position is (R97-b, D96): HoldHolder — the account
// holder's, never touched by cactusTrade again (permanent); HoldOurs — cactusTrade's, adopted
// by the reconciliation that follows at once and from then on closed like any of its
// positions. The account's owner or an admin with trade access, in a web session; a hold is
// resolved once (ErrConflict). A Trading 212 ticker hold (97.8): HoldOurs — cactusTrade goes
// on trading the ticker and the reading is decided by Q1 once (a hand sale takes cactusTrade's
// shares first; it may release them); HoldHolder — the whole ticker is the holder's from now
// on: cactusTrade cancels its own stops there, releases its positions (nothing is sold) and
// never trades it again. The account is reconciled again right after
// (a failure only leaves it for the supervisor's next pass). Audited, with an event.
func (s *Service) ResolveOwnershipHold(ctx context.Context, p Principal, accountID string, positionID int64, ticker string, res domain.HoldResolution) (OwnershipHoldView, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessView)
	if err != nil {
		return OwnershipHoldView{}, err
	}
	if why := holdResolveBlocked(p, v); why != "" {
		return OwnershipHoldView{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	if res != domain.HoldOurs && res != domain.HoldHolder {
		return OwnershipHoldView{}, domain.Invalid("resolution", "ours or holder")
	}
	h, err := s.d.Store.OwnershipHolds().Get(ctx, v.ID, positionID, ticker)
	if err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	if h.OnPlatform() != v.OnPlatform() {
		return OwnershipHoldView{}, domain.Invalid("ticker", "the hold is not of this account's platform")
	}
	done, err := h.Resolve(res, p.Username, s.d.Clock.Now().UTC())
	if err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	if err := s.d.Store.OwnershipHolds().Resolve(ctx, done); err != nil {
		return OwnershipHoldView{}, fmt.Errorf("app.ResolveOwnershipHold: %w", err)
	}
	what := map[domain.HoldResolution]string{
		domain.HoldHolder: "the account holder's: cactusTrade never touches it",
		domain.HoldOurs:   "cactusTrade's: it is managed and closed like any position of cactusTrade's",
	}[res]
	s.audit(ctx, p, "ownership.resolve", v.ID, fmt.Sprintf("%s: %s", done.Subject(), res))
	s.emitFor(ctx, v.ID, p.Username, "ownership.resolved", domain.SeverityInfo,
		fmt.Sprintf("%s on %s resolved", done.Subject(), v.Name), p.Username+" said it is "+what+".")
	if (v.Tradable() || v.T212Trading()) && s.hasKeys(ctx, v.Account) {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resolveReconcileTimeout)
		defer cancel()
		if _, err := s.Reconcile(rctx, v.ID); err != nil {
			s.d.Log.WarnContext(ctx, "reconciling after a hold was resolved failed; the supervisor tries again", "account", v.ID, "err", err)
		}
	}
	return s.holdView(ctx, done), nil
}

// resolveReconcileTimeout bounds the reconciliation that follows a resolution (the request
// waits for it; what it does not finish the supervisor's next pass does).
const resolveReconcileTimeout = 30 * time.Second

// adoptResolved records as cactusTrade's a position a person resolved as "ours" (R97-b) that
// eToro holds and nothing recorded yet. Its asset class comes from its instrument; when that
// cannot be read it is not adopted yet (a problem: the next pass tries again).
func (s *Service) adoptResolved(ctx context.Context, a domain.Account, p domain.Position, h domain.OwnershipHold) string {
	cls, ok := s.assetClassOf(ctx, a, p.Instrument)
	if !ok {
		return fmt.Sprintf("position %d (resolved as cactusTrade's): the asset class of instrument %d cannot be read, so it is not adopted yet", p.ID, p.Instrument)
	}
	ap := domain.AgentPosition{AccountID: a.ID, PositionID: p.ID, Instrument: p.Instrument, Direction: p.Direction(), Asset: cls, OpenedAt: s.d.Clock.Now().UTC()}
	switch err := s.d.Store.AgentPositions().Add(ctx, ap); {
	case errors.Is(err, domain.ErrConflict):
		return "" // adopted already (another pass): announced then
	case err != nil:
		return fmt.Sprintf("adopting position %d (resolved as cactusTrade's) failed: %v", p.ID, err)
	}
	s.orderEvent(ctx, a, p.Direction(), p.Asset, "position.adopted", domain.SeverityWarning,
		"Position in "+s.instrumentLabel(ctx, p.Instrument)+" adopted as cactusTrade's",
		fmt.Sprintf("eToro holds position %d ($%s); %s said cactusTrade opened it, so it is now closed like any position of cactusTrade", p.ID, p.Amount, h.ResolvedBy))
	return ""
}

// holdOf reads the ownership hold of an eToro position (found false: none). An unreadable
// hold store is read once more before the error is returned (the caller fails closed).
func (s *Service) holdOf(ctx context.Context, accountID string, positionID int64) (domain.OwnershipHold, bool, error) {
	var err error
	for range 2 {
		var h domain.OwnershipHold
		h, err = s.d.Store.OwnershipHolds().Get(ctx, accountID, positionID, "")
		switch {
		case err == nil:
			return h, true, nil
		case errors.Is(err, domain.ErrNotFound):
			return domain.OwnershipHold{}, false, nil
		}
	}
	return domain.OwnershipHold{}, false, fmt.Errorf("reading the ownership hold of position %d: %w", positionID, err)
}

// closeProofKey marks a context whose caller proved the position cactusTrade's by its own
// order's executions just now (a non-conforming fill of ours being closed).
type closeProofKey struct{ position int64 }

// withFillProof marks ctx: position was proved by the fill of our own order just read.
func withFillProof(ctx context.Context, position int64) context.Context {
	return context.WithValue(ctx, closeProofKey{position}, true)
}

// suspectShortKey marks a context that closes a short under an open ownership hold (D99).
type suspectShortKey struct{ position int64 }

// withSuspectShortClose marks ctx as the D99 close of the suspect short position.
func withSuspectShortClose(ctx context.Context, position int64) context.Context {
	return context.WithValue(ctx, suspectShortKey{position}, true)
}

func ctxFlag(ctx context.Context, key any) bool {
	v, _ := ctx.Value(key).(bool)
	return v
}

// closeGuard is the last guard of every eToro close (D96, D99, R97 review of 97.1–97.5). A
// position under an ownership hold is never closed — with one exception: an OPEN hold of a
// SHORT, closed by the D99 path (the session's short close time or the kill switch), never one
// resolved "holder". An unreadable hold store refuses the close (read twice). Until the
// account's agent positions were proved again in this process (reprove), a position is closed
// only when proved locally: a hold resolved "ours", the open order's stored position id with
// the same instrument and direction, or the fill of our order just read; anything else waits
// for the next reconciliation (a pre-R97 heuristic adoption may be the holder's).
func (s *Service) closeGuard(ctx context.Context, a domain.Account, ap domain.AgentPosition) error {
	h, held, err := s.holdOf(ctx, a.ID, ap.PositionID)
	if err != nil {
		return fmt.Errorf("%w: %w", err, domain.ErrUnavailable)
	}
	suspect := ctxFlag(ctx, suspectShortKey{ap.PositionID})
	switch {
	case suspect && held && h.Open() && h.Direction == domain.Short && ap.Direction == domain.Short:
		return nil // D99: an open-hold short is closed before its session ends (no short overnight)
	case suspect:
		return fmt.Errorf("position %d is not a short under an open ownership hold: %w", ap.PositionID, domain.ErrConflict)
	case held && h.Resolution == domain.HoldOurs:
		return nil // a person said it is cactusTrade's
	case held:
		return fmt.Errorf("position %d is under an ownership hold: cactusTrade never closes it: %w", ap.PositionID, domain.ErrConflict)
	case s.rt.isReproved(a.ID) || ctxFlag(ctx, closeProofKey{ap.PositionID}):
		return nil
	}
	o, err := s.d.Store.Orders().Get(ctx, ap.OpenRequestID)
	switch {
	case err == nil && o.Kind == domain.OrderOpen && o.AccountID == a.ID && o.PositionID == ap.PositionID &&
		o.Instrument == ap.Instrument && o.Direction == ap.Direction:
		return nil
	case err != nil && !errors.Is(err, domain.ErrNotFound) && ap.OpenRequestID != "":
		return fmt.Errorf("reading order %s of position %d: %w: %w", ap.OpenRequestID, ap.PositionID, err, domain.ErrUnavailable)
	}
	s.d.Log.WarnContext(ctx, "close refused: the position is not proved cactusTrade's yet", "account", a.ID, "position", ap.PositionID, "request", ap.OpenRequestID)
	return fmt.Errorf("position %d is not proved cactusTrade's yet (its re-proof after the start has not run): the next reconciliation decides: %w", ap.PositionID, domain.ErrUnavailable)
}

// closeSuspectShorts closes the eToro shorts under an OPEN ownership hold (owner's decision
// D99, 2026-12-06: "Close suspect shorts at close"): one of cactusTrade's orders may have
// opened such a short, and no short is held overnight (CLAUDE.md §2.3, §7). It closes them like
// any short: at the short close time (the session flatten, or at once for an unknown session) or when
// killed (the kill switch or the drawdown trip), each with a danger event. A short resolved
// "holder" is never closed (D96), nor a long under any hold, nor a position eToro does not
// list as a short in pf. A short already being closed by an order of ours is left to it. It
// returns how many closes were sent and problems.
func (s *Service) closeSuspectShorts(ctx context.Context, a domain.Account, pf domain.Portfolio, killed bool, now time.Time, l domain.RiskLimits) (int, []string) {
	holds, err := s.d.Store.OwnershipHolds().ListOpen(ctx, a.ID)
	if err != nil {
		return 0, []string{"reading the ownership holds failed: " + err.Error()}
	}
	listed := map[int64]domain.Position{}
	for _, p := range pf.Positions {
		listed[p.ID] = p
	}
	var shorts []domain.AgentPosition
	for _, h := range holds {
		p, ok := listed[h.PositionID]
		if h.OnPlatform() != domain.PlatformEtoro || h.Direction != domain.Short || !ok || p.Long {
			continue
		}
		shorts = append(shorts, domain.AgentPosition{AccountID: a.ID, PositionID: p.ID, Instrument: p.Instrument, Direction: domain.Short, OpenedAt: p.OpenedAt})
	}
	if len(shorts) == 0 {
		return 0, nil
	}
	var exits []domain.Exit
	if killed {
		for _, sp := range shorts {
			exits = append(exits, domain.Exit{PositionID: sp.PositionID, Instrument: sp.Instrument, Reason: domain.ExitKilled, Detail: "the kill switch is on"})
		}
	} else {
		// Closed like any short (D99): at its flatten time, or at once when its session is not
		// known (SessionExitsDue gives only those two).
		exits = domain.SessionExitsDue(shorts, s.sessionsFor(ctx, shorts, now), now, l, false)
	}
	if len(exits) == 0 {
		return 0, nil
	}
	open, err := s.d.Store.Orders().ListOpen(ctx, a.ID)
	if err != nil {
		return 0, []string{"reading our orders failed: " + err.Error()}
	}
	var problems []string
	n := 0
	for _, ex := range exits {
		if slices.ContainsFunc(open, func(o domain.Order) bool { return o.Kind == domain.OrderClose && o.PositionID == ex.PositionID }) {
			continue // a close of ours is working on it: settleOrder follows it
		}
		i := slices.IndexFunc(shorts, func(sp domain.AgentPosition) bool { return sp.PositionID == ex.PositionID })
		why := "D99, short under an open ownership hold: " + string(ex.Reason) + ": " + ex.Detail
		if _, err := s.closePosition(withSuspectShortClose(ctx, ex.PositionID), a, shorts[i], why, nil); err != nil {
			problems = append(problems, fmt.Sprintf("closing the held short %d: %v", ex.PositionID, err))
			continue
		}
		n++
		s.orderEvent(ctx, a, domain.Short, domain.AssetShare, "position.suspect_short_closed", domain.SeverityDanger,
			"Held short in "+s.instrumentLabel(ctx, shorts[i].Instrument)+" closed before the session ends",
			fmt.Sprintf("position %d is under an open ownership hold (one of cactusTrade's orders may have opened it, but nothing proves it). No short is held overnight, so it was closed (%s; owner's decision D99). A short resolved as the account holder's is never closed.", ex.PositionID, ex.Detail))
	}
	return n, problems
}
