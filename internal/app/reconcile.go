package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// ReconcileEvery is how often the supervisor reconciles an account (PLAN 4.8).
const ReconcileEvery = 5 * time.Minute

// fillVisibleAfter is how long a recorded fill may be missing from eToro's portfolio before
// reconciliation takes it for closed (U11, unverified until 4.17). The agent keeps a fill's
// cash reserved as long (domain.Reservation.WithUnseenFills, review B1).
const fillVisibleAfter = domain.FillVisibleAfter

// Reconciliation is the outcome of an account's latest reconciliation with eToro. Entries
// need OK; after a restart an agent that was running resumes by itself only when it is OK
// (OD5).
type Reconciliation struct {
	AccountID string
	// OK: the portfolio was read, every order of ours was resolved or is legitimately in
	// flight, and no position cactusTrade did not open is non-conforming.
	OK bool
	// At is when it ran (zero = never in this process).
	At time.Time
	// Reason says why it is not OK ("" when OK), or what was done.
	Reason string
}

// Reconciled returns the account's latest reconciliation in this process. Never reconciled
// is not OK (fail closed).
func (s *Service) Reconciled(accountID string) Reconciliation {
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	if r, ok := s.rt.reconciled[accountID]; ok {
		return r
	}
	return Reconciliation{AccountID: accountID, Reason: "not reconciled yet"}
}

// setReconciled stores the result and raises a warning event and alert when the account
// becomes unreconciled or the reason changes (not on every pass).
func (s *Service) setReconciled(ctx context.Context, a domain.Account, ok bool, reason string) Reconciliation {
	r := Reconciliation{AccountID: a.ID, OK: ok, At: s.d.Clock.Now().UTC(), Reason: reason}
	s.rt.mu.Lock()
	prev, seen := s.rt.reconciled[a.ID]
	s.rt.reconciled[a.ID] = r
	s.rt.mu.Unlock()
	switch {
	case !ok && (!seen || prev.OK || prev.Reason != reason):
		s.emitFor(ctx, a.ID, "agent", "reconcile.failed", domain.SeverityWarning, "Reconciliation of "+a.Name+" failed: no new entries", reason)
	case ok && seen && !prev.OK:
		s.emitFor(ctx, a.ID, "agent", "reconcile.ok", domain.SeverityInfo, a.Name+" is reconciled again", "")
	}
	return r
}

// unreconcile marks an account not reconciled (no new entries until the next clean
// reconciliation), without an alert: it is the expected result of an owner's action, such as
// new keys (PLAN 7.1.3).
func (s *Service) unreconcile(accountID, reason string) {
	s.rt.mu.Lock()
	defer s.rt.mu.Unlock()
	s.rt.reconciled[accountID] = Reconciliation{AccountID: accountID, At: s.d.Clock.Now().UTC(), Reason: reason}
}

// ReconcileAll reconciles every eToro account that has keys, at start-up before any
// supervisor or agent loop, then every ReconcileEvery from the supervisor. Real-mode accounts
// are only read: their orders and positions are matched, nothing is sent. Accounts
// that fail are returned not OK; the error is only for a store failure listing them.
func (s *Service) ReconcileAll(ctx context.Context) ([]Reconciliation, error) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.ReconcileAll: %w", err)
	}
	var out []Reconciliation
	for _, a := range as {
		if !a.Agentable() || !s.hasKeys(ctx, a) {
			continue // a Trading 212 practice account is reconciled too (R45.7)
		}
		r, err := s.Reconcile(ctx, a.ID)
		if err != nil {
			s.d.Log.WarnContext(ports.WithAccount(ctx, a), "reconciliation failed", "account", a.ID, "err", err)
			r = s.Reconciled(a.ID)
		}
		out = append(out, r)
	}
	return out, nil
}

// hasKeys reports whether an account's eToro key pair is set (a read error counts as no).
func (s *Service) hasKeys(ctx context.Context, a domain.Account) bool {
	st, err := s.d.Secrets.Status(ctx)
	if err != nil {
		s.d.Log.WarnContext(ctx, "reading the key status failed", "account", a.ID, "err", err)
		return false
	}
	ak, uk := domain.AccountKeyNames(a)
	_, aok := st[ak]
	_, uok := st[uk]
	return aok && uok
}

// Reconcile matches one eToro account with eToro (PLAN 4.8): every order of ours that is not
// final is resolved by eToro's order id when known, else its request id (adopted when eToro has it; abandoned when eToro still
// does not know it lookupGiveUp after it was sent), then the agent positions are matched with
// a fresh portfolio: ours that are gone are closed locally. Positions cactusTrade did not
// open are never touched (OD1); a non-conforming one keeps the account unreconciled (entries
// blocked) and raises an alert. Any broker or store error leaves it unreconciled and is also
// returned; a mismatch is a not-OK result without an error.
func (s *Service) Reconcile(ctx context.Context, accountID string) (Reconciliation, error) {
	a, err := s.d.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return Reconciliation{}, fmt.Errorf("app.Reconcile: %w", err)
	}
	if a.T212Trading() {
		return s.t212Reconcile(ports.WithAccount(ctx, a), a) // its own path (T212-b)
	}
	if !a.Tradable() {
		return Reconciliation{}, fmt.Errorf("app.Reconcile: %s: %w", a.Name, domain.ErrViewOnly)
	}
	ctx = ports.WithAccount(ctx, a) // log lines name the account and mode (PLAN 7.2)
	if s.d.Broker == nil {
		return s.setReconciled(ctx, a, false, "the eToro client is not configured"), nil
	}
	bctx := ports.WithAccount(ctx, a)
	pf, err := s.d.Broker.Portfolio(bctx)
	if err != nil {
		return s.setReconciled(ctx, a, false, "reading the portfolio failed: "+err.Error()), fmt.Errorf("app.Reconcile: %w", err)
	}
	orders, err := s.d.Store.Orders().ListOpen(ctx, a.ID)
	if err != nil {
		return s.setReconciled(ctx, a, false, "reading our orders failed: "+err.Error()), fmt.Errorf("app.Reconcile: %w", err)
	}
	var problems []string
	for _, o := range orders {
		if p := s.settleOrder(ctx, a, o, pf, orders); p != "" {
			problems = append(problems, p)
		}
	}
	// Adopted fills may have opened positions after the first read: match with a fresh one.
	if pf, err = s.d.Broker.Portfolio(bctx); err != nil {
		return s.setReconciled(ctx, a, false, "reading the portfolio failed: "+err.Error()), fmt.Errorf("app.Reconcile: %w", err)
	}
	// Once per process, before anything is matched or closed: every open agent position is
	// proved again (R97 97.4: an earlier version adopted by a heuristic).
	if !s.rt.isReproved(a.ID) {
		rp := s.reprove(ctx, a)
		if len(rp) == 0 {
			s.rt.setReproved(a.ID)
		}
		problems = append(problems, rp...)
	}
	problems = append(problems, s.matchPositions(ctx, a, pf)...)
	if len(problems) > 0 {
		return s.setReconciled(ctx, a, false, strings.Join(problems, "; ")), nil
	}
	return s.setReconciled(ctx, a, true, ""), nil
}

// settleOrder resolves one order that is not final, with one broker read, and returns a
// problem ("" = resolved or legitimately in flight). open lists the account's open orders
// (to find a cancel's target).
func (s *Service) settleOrder(ctx context.Context, a domain.Account, o domain.Order, pf domain.Portfolio, open []domain.Order) string {
	now := s.d.Clock.Now()
	sent := o.SentAt
	if sent.IsZero() {
		sent = o.CreatedAt
	}
	stale := now.Sub(sent) >= lookupGiveUp
	bctx := ports.WithAccount(ctx, a)
	switch o.Kind {
	case domain.OrderOpen:
		st, err := s.d.Broker.Lookup(bctx, o.RequestID, o.EtoroOrderID)
		switch {
		case err == nil:
			if _, err := s.applyOpenStatus(ctx, a, o, st); err != nil {
				return fmt.Sprintf("order %s: %v", o.RequestID, err)
			}
		case errors.Is(err, domain.ErrNotFound) && stale && !domain.CanMove(o.State, domain.OrderAbandoned):
			// eToro accepted it (pending or partly filled), so it is never abandoned (review-c):
			// it stays reserved, its instrument blocked, and is looked up again on every pass.
			// One warning, not one per pass (live findings 2026-11-24).
			s.warnOnce(ctx, a, o, "order.unresolved", fmt.Sprintf("%s order for %s accepted by eToro but not found by lookup", o.Kind, s.instrumentLabel(ctx, o.Instrument)),
				fmt.Sprintf("eToro order %d is %s here and its lookups answer 404; its cash stays reserved and entries in it wait. Check it on eToro", o.EtoroOrderID, o.State))
		case errors.Is(err, domain.ErrNotFound) && stale:
			if _, err := s.abandon(ctx, a, o, fmt.Sprintf("eToro does not know it %s after it was sent", lookupGiveUp)); err != nil {
				return fmt.Sprintf("order %s: %v", o.RequestID, err)
			}
		case errors.Is(err, domain.ErrNotFound):
			// In flight (U2: a new order may take a moment to show): its instrument stays
			// blocked and its cash reserved until it resolves.
		default:
			return fmt.Sprintf("looking up order %s failed: %v", o.RequestID, err)
		}
	case domain.OrderClose:
		return s.settleClose(ctx, a, o, pf, stale)
	case domain.OrderCancel:
		for _, t := range open {
			if t.Kind == domain.OrderOpen && t.EtoroOrderID == o.TargetOrderID && !t.State.Final() {
				if stale {
					if _, err := s.abandon(ctx, a, o, "cancel not confirmed: the target is still open"); err != nil {
						return fmt.Sprintf("order %s: %v", o.RequestID, err)
					}
				}
				return ""
			}
		}
		if _, err := s.move(ctx, o, domain.OrderFilled, "nothing left to cancel: the target order is final", nil); err != nil {
			return fmt.Sprintf("order %s: %v", o.RequestID, err)
		}
	}
	return ""
}

// settleClose resolves a close order: by its eToro order id when known, else by the
// portfolio (eToro has no lookup of closes by request id, U3).
func (s *Service) settleClose(ctx context.Context, a domain.Account, o domain.Order, pf domain.Portfolio, stale bool) string {
	ap, getErr := s.d.Store.AgentPositions().Get(ctx, a.ID, o.PositionID)
	if getErr != nil {
		ap = domain.AgentPosition{AccountID: a.ID, PositionID: o.PositionID, Instrument: o.Instrument, Direction: o.Direction}
	}
	if o.EtoroOrderID > 0 {
		st, err := s.d.Broker.CloseOrder(ports.WithAccount(ctx, a), o.EtoroOrderID)
		if err != nil {
			return fmt.Sprintf("reading close order %s failed: %v", o.RequestID, err)
		}
		if _, err := s.applyCloseStatus(ctx, a, ap, o, st); err != nil {
			return fmt.Sprintf("close order %s: %v", o.RequestID, err)
		}
		return ""
	}
	// A position recorded within fillVisibleAfter of the read may just not show yet (U11): its
	// absence does not prove the close.
	open := getErr == nil && pf.AsOf.Sub(ap.OpenedAt) < fillVisibleAfter
	for _, p := range pf.Positions {
		open = open || p.ID == o.PositionID
	}
	if open {
		if stale {
			if _, err := s.abandon(ctx, a, o, "close not confirmed and the position is still open: the supervisor closes it again"); err != nil {
				return fmt.Sprintf("order %s: %v", o.RequestID, err)
			}
		}
		return ""
	}
	if _, err := s.move(ctx, o, domain.OrderFilled, "the position is gone from the portfolio", nil); err != nil {
		return fmt.Sprintf("order %s: %v", o.RequestID, err)
	}
	if ap.Open() && getErr == nil {
		s.markClosed(ctx, a, ap, "gone from the portfolio")
	}
	return ""
}

// matchPositions matches the agent positions with the portfolio and returns problems. A
// position under an ownership hold (open, or the holder's: R97, D96) is never reopened,
// adopted or made a suspect again; a position one of our orders may have opened but none proves becomes
// an open hold; an open hold keeps the account unreconciled (no new entries) until a person
// resolves it. Exits of the positions cactusTrade proved are not affected.
func (s *Service) matchPositions(ctx context.Context, a domain.Account, pf domain.Portfolio) []string {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return []string{"reading the agent positions failed: " + err.Error()}
	}
	holds, err := s.d.Store.OwnershipHolds().List(ctx, a.ID)
	if err != nil {
		// Unknown holds: nothing is reopened or adopted (any of them may be held).
		return []string{"reading the ownership holds failed: " + err.Error()}
	}
	held := heldPositions(holds)
	resolvedOurs := map[int64]domain.OwnershipHold{}
	for _, h := range holds {
		if h.OnPlatform() == domain.PlatformEtoro && h.Resolution == domain.HoldOurs {
			resolvedOurs[h.PositionID] = h
		}
	}
	inPF := map[int64]bool{}
	for _, p := range pf.Positions {
		inPF[p.ID] = true
	}
	var (
		problems   []string
		unrecorded []domain.Position
		reopen     []domain.AgentPosition
	)
	for _, ap := range ours {
		// A fill may take a moment to show in the portfolio (U11): a position recorded
		// within fillVisibleAfter of the read is not taken for closed.
		if !inPF[ap.PositionID] && pf.AsOf.Sub(ap.OpenedAt) >= fillVisibleAfter {
			s.markClosed(ctx, a, ap, "closed at eToro (stop-loss, take-profit or by hand)")
			continue
		}
		if !ap.Asset.Known() {
			// Never guessed (R96 96.10): no new orders until it is fixed; exits still work.
			problems = append(problems, fmt.Sprintf("position %d of ours has an unknown asset class (%q)", ap.PositionID, ap.Asset))
		}
	}
	for _, p := range pf.Positions {
		ap, err := s.d.Store.AgentPositions().Get(ctx, a.ID, p.ID)
		switch {
		case err == nil && !ap.Open() && held[p.ID]:
			// Held (D96): never reopened, so never closed by cactusTrade.
		case err == nil && !ap.Open():
			reopen = append(reopen, ap) // ours again only when proved (below)
		case err == nil:
		case errors.Is(err, domain.ErrNotFound) && held[p.ID]:
			// Held: never adopted, and no second hold.
		case errors.Is(err, domain.ErrNotFound) && resolvedOurs[p.ID].Resolution == domain.HoldOurs:
			// A person said it is cactusTrade's (97.5): adopted.
			if pr := s.adoptResolved(ctx, a, p, resolvedOurs[p.ID]); pr != "" {
				problems = append(problems, pr)
			}
		case errors.Is(err, domain.ErrNotFound):
			unrecorded = append(unrecorded, p)
		default:
			problems = append(problems, fmt.Sprintf("reading position %d failed: %v", p.ID, err))
		}
	}
	problems = append(problems, s.reopenProved(ctx, a, reopen)...)
	// Positions no one recorded: ours when our own order's executions prove it (R97-a); a
	// suspect (one of our orders may have opened it) is held for a person; otherwise the
	// holder's (OD1, D96), left alone.
	adopted, suspects, aerr := s.adopt(ctx, a, unrecorded, held)
	if aerr != "" {
		problems = append(problems, aerr)
	}
	created, herr := s.holdSuspects(ctx, a, suspects)
	if herr != "" {
		problems = append(problems, herr)
	}
	// OD1 over every position that is not cactusTrade's — held ones included (open or
	// resolved "holder"; review of 97.1–97.5): one that is not a real share long or a CFD short
	// at leverage 1 is never closed by cactusTrade and blocks entries until the owner acts.
	if mine, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID); err != nil {
		problems = append(problems, "reading the agent positions failed: "+err.Error())
	} else {
		agent := map[int64]bool{}
		for _, ap := range mine {
			agent[ap.PositionID] = true
		}
		for _, p := range pf.Positions {
			if !agent[p.ID] && !adopted[p.ID] && !p.Conforms() {
				problems = append(problems, fmt.Sprintf("position %d (not opened by cactusTrade) is not a real share long or a CFD short at leverage 1: close it on eToro", p.ID))
			}
		}
	}
	if p := openHoldsProblem(append(holds, created...)); p != "" {
		problems = append(problems, p)
	}
	return problems
}

// isReproved reports whether the account's open agent positions were proved again in this
// process (R97 97.4).
func (r *runtimeState) isReproved(accountID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reproved[accountID]
}

// setReproved marks the account's agent positions proved again in this process.
func (r *runtimeState) setReproved(accountID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reproved[accountID] = true
}

// reprove proves again every open agent position of the account (R97 97.4): before R97 the
// reconciliation adopted positions by a heuristic (same instrument and direction, after an
// order of ours), so a position the holder opened by hand may be recorded as cactusTrade's.
// One proved by its own order's executions stays; one that cannot be is released to an
// ownership hold (releaseUnproved). It returns problems (a failed read: decided on the next
// pass, which tries again).
func (s *Service) reprove(ctx context.Context, a domain.Account) []string {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return []string{"reading the agent positions failed: " + err.Error()}
	}
	_, unproved, problems := s.proveOwn(ctx, a, ours)
	for _, ap := range ours {
		if unproved[ap.PositionID] {
			if p := s.releaseUnproved(ctx, a, ap, "recorded as cactusTrade's, but no execution of its own order proves it (an adoption by an earlier version)"); p != "" {
				problems = append(problems, p)
			}
		}
	}
	return problems
}

// reopenProved reopens the positions recorded closed that eToro still holds (e.g. a lost
// close answer), so the supervisor closes them again — only when proved cactusTrade's
// (proveOwn); one that cannot be is released to an ownership hold instead. It returns problems.
func (s *Service) reopenProved(ctx context.Context, a domain.Account, aps []domain.AgentPosition) []string {
	if len(aps) == 0 {
		return nil
	}
	proved, unproved, problems := s.proveOwn(ctx, a, aps)
	for _, ap := range aps {
		switch {
		case proved[ap.PositionID]:
			ap.ClosedAt = time.Time{}
			if err := s.d.Store.AgentPositions().Update(ctx, ap); err != nil {
				problems = append(problems, fmt.Sprintf("reopening position %d failed: %v", ap.PositionID, err))
			}
		case unproved[ap.PositionID]:
			if p := s.releaseUnproved(ctx, a, ap, "recorded as cactusTrade's and closed, still open at eToro, and no execution of its own order proves it"); p != "" {
				problems = append(problems, p)
			}
		}
	}
	return problems
}

// releaseUnproved takes an agent position cactusTrade cannot prove out of its hands (D96): an
// open ownership hold first (the reopen and close guards read it), then, when it is still
// recorded open, it is recorded closed locally — nothing is sent, and every close path reads
// only open agent positions — with one warning event. It returns a problem ("" = none).
func (s *Service) releaseUnproved(ctx context.Context, a domain.Account, ap domain.AgentPosition, why string) string {
	now := s.d.Clock.Now().UTC()
	h := domain.OwnershipHold{
		AccountID: a.ID, Platform: domain.PlatformEtoro, PositionID: ap.PositionID, Instrument: ap.Instrument, Direction: ap.Direction,
		OpenedAt: ap.OpenedAt, CreatedAt: now, Reason: truncate(why, domain.MaxHoldReason),
	}
	var problems []string
	err := s.d.Store.OwnershipHolds().Add(ctx, h)
	switch {
	case errors.Is(err, domain.ErrConflict):
	case err != nil:
		problems = append(problems, fmt.Sprintf("holding position %d failed: %v", ap.PositionID, err))
	}
	if ap.Open() {
		ap.ClosedAt = now
		if uerr := s.d.Store.AgentPositions().Update(ctx, ap); uerr != nil {
			problems = append(problems, fmt.Sprintf("releasing position %d failed: %v", ap.PositionID, uerr))
		}
	}
	if err == nil {
		s.d.Log.WarnContext(ctx, "position released: ownership not proved", "account", a.ID, "position", ap.PositionID, "request", ap.OpenRequestID)
		s.orderEvent(ctx, a, ap.Direction, ap.Asset, "position.unproven", domain.SeverityWarning,
			"Position in "+s.instrumentLabel(ctx, ap.Instrument)+" held: cactusTrade cannot prove it opened it",
			fmt.Sprintf("position %d was %s. cactusTrade will not close or change it, and opens nothing new on this account until a person says whose it is (Ownership holds)", ap.PositionID, why))
	}
	return strings.Join(problems, "; ")
}

// proveOwn checks that each agent position is cactusTrade's by its own order's executions
// (R97-a): the position id its open order stored from its own lookup, a lookup of that very
// order listing it (one lookup per order), or a person's resolution of its hold as "ours". It
// returns the positions proved, those that cannot be proved (unproved: the order is gone, or
// its lookup does not list them) and problems (a failed read: those positions are neither, and
// are decided on a later pass).
func (s *Service) proveOwn(ctx context.Context, a domain.Account, aps []domain.AgentPosition) (proved, unproved map[int64]bool, problems []string) {
	proved, unproved = map[int64]bool{}, map[int64]bool{}
	orders := map[string]domain.Order{}
	var lookup []domain.Order
	need := map[string][]domain.AgentPosition{}
	for _, ap := range aps {
		switch h, err := s.d.Store.OwnershipHolds().Get(ctx, a.ID, ap.PositionID, ""); {
		case err == nil && h.Resolution == domain.HoldOurs:
			proved[ap.PositionID] = true // a person said so
			continue
		case err != nil && !errors.Is(err, domain.ErrNotFound):
			problems = append(problems, fmt.Sprintf("reading the ownership hold of position %d failed: %v", ap.PositionID, err))
			continue
		}
		o, seen := orders[ap.OpenRequestID]
		if !seen && ap.OpenRequestID != "" {
			got, err := s.d.Store.Orders().Get(ctx, ap.OpenRequestID)
			switch {
			case errors.Is(err, domain.ErrNotFound):
			case err != nil:
				problems = append(problems, fmt.Sprintf("reading order %s of position %d failed: %v", ap.OpenRequestID, ap.PositionID, err))
				continue
			default:
				o, seen = got, true
				orders[ap.OpenRequestID] = got
			}
		}
		switch {
		case !seen || o.Kind != domain.OrderOpen:
			unproved[ap.PositionID] = true
		case o.PositionID == ap.PositionID && o.Instrument == ap.Instrument && o.Direction == ap.Direction:
			proved[ap.PositionID] = true
		default:
			if len(need[o.RequestID]) == 0 {
				lookup = append(lookup, o)
			}
			need[o.RequestID] = append(need[o.RequestID], ap)
		}
	}
	execs, failed := s.proofExecutions(ctx, a, lookup, &problems)
	for id, waiting := range need {
		if failed[id] {
			continue
		}
		o := orders[id]
		for _, ap := range waiting {
			if slices.Contains(execs[id], ap.PositionID) && o.Instrument == ap.Instrument && o.Direction == ap.Direction {
				proved[ap.PositionID] = true
			} else {
				unproved[ap.PositionID] = true
			}
		}
	}
	return proved, unproved, problems
}

// heldPositions is the eToro positions under an ownership hold that keeps cactusTrade's hands
// off them: open, or resolved as the holder's (permanent). One a person resolved as
// cactusTrade's is not held.
func heldPositions(hs []domain.OwnershipHold) map[int64]bool {
	held := map[int64]bool{}
	for _, h := range hs {
		if h.OnPlatform() == domain.PlatformEtoro && h.Resolution != domain.HoldOurs {
			held[h.PositionID] = true
		}
	}
	return held
}

// openHoldsProblem says why open holds block the account's entries ("" = none open).
func openHoldsProblem(hs []domain.OwnershipHold) string {
	var subjects []string
	for _, h := range hs {
		if h.Open() {
			subjects = append(subjects, h.Subject())
		}
	}
	if len(subjects) == 0 {
		return ""
	}
	return fmt.Sprintf("%s open: cactusTrade cannot prove it opened them, and a person must say whose they are (%s)",
		count(len(subjects), "ownership hold"), strings.Join(subjects, ", "))
}

// holdSuspects holds each suspect for a person (R97-b): an open ownership hold, never adopted,
// closed or changed, with a warning event when it is new. It returns the holds it created and a
// problem ("" = none).
func (s *Service) holdSuspects(ctx context.Context, a domain.Account, suspects []domain.Suspect) ([]domain.OwnershipHold, string) {
	now := s.d.Clock.Now().UTC()
	var (
		created  []domain.OwnershipHold
		problems []string
	)
	for _, sp := range suspects {
		p := sp.Position
		h := domain.OwnershipHold{
			AccountID: a.ID, Platform: domain.PlatformEtoro, PositionID: p.ID, Instrument: p.Instrument, Direction: p.Direction(),
			Amount: p.Amount, OpenedAt: p.OpenedAt, CreatedAt: now,
			Reason: truncate(fmt.Sprintf("cactusTrade's order %s may have opened it, but no lookup of that order lists it", strings.Join(sp.Orders, ", ")), domain.MaxHoldReason),
		}
		switch err := s.d.Store.OwnershipHolds().Add(ctx, h); {
		case errors.Is(err, domain.ErrConflict):
			continue // held already
		case err != nil:
			problems = append(problems, fmt.Sprintf("holding position %d failed: %v", p.ID, err))
			continue
		}
		created = append(created, h)
		s.d.Log.WarnContext(ctx, "position held: ownership not proved", "account", a.ID, "position", p.ID, "orders", strings.Join(sp.Orders, ","))
		s.orderEvent(ctx, a, p.Direction(), p.Asset, "position.unproven", domain.SeverityWarning,
			"Position in "+s.instrumentLabel(ctx, p.Instrument)+" held: cactusTrade cannot prove it opened it",
			fmt.Sprintf("eToro holds position %d ($%s); %s. cactusTrade will not close or change it, and opens nothing new on this account until a person says whose it is (Ownership holds)", p.ID, p.Amount, h.Reason))
	}
	return created, strings.Join(problems, "; ")
}

// adopt records as ours the unrecorded positions one of our recent open orders provably
// opened (domain.ProvenAdoptions, R97-a, D96): the position id the order stored from its own
// lookup, or eToro's lookup of that very order (by eToro's order id when known, else our
// request id) listing the position among its executions — a fill whose recording failed, or
// an order abandoned after its lookups kept answering 404 although eToro holds it (U2). Time,
// amount or instrument alone never adopt, and a held position never. Each adoption raises a
// warning event; from then on the supervisor closes the position like any of ours. Its asset
// class comes from its instrument (the cache, else eToro's metadata; R96 96.10): when that
// cannot be read, or disagrees with the order's, the position is still adopted (with the
// order's class, stored before the send; exits must work) but the reconciliation fails (no
// new orders). It returns the adopted position ids, the suspects (domain.UnprovenSuspects) and
// a problem ("" = none).
func (s *Service) adopt(ctx context.Context, a domain.Account, unrecorded []domain.Position, held map[int64]bool) (map[int64]bool, []domain.Suspect, string) {
	adopted := map[int64]bool{}
	if len(unrecorded) == 0 {
		return adopted, nil, ""
	}
	recent, err := s.d.Store.Orders().List(ctx, a.ID, recentOrders)
	if err != nil {
		return adopted, nil, "reading our recent orders failed: " + err.Error()
	}
	now := s.d.Clock.Now().UTC()
	var problems []string
	execs, failed := s.proofExecutions(ctx, a, domain.ProofLookups(recent, unrecorded, held, now), &problems)
	proven := domain.ProvenAdoptions(recent, unrecorded, execs, held)
	suspects := domain.UnprovenSuspects(recent, unrecorded, proven, held, failed, now)
	for _, ad := range proven {
		p, o := ad.Position, ad.Order
		asset := knownAsset(o.Asset)
		switch cls, ok := s.assetClassOf(ctx, a, p.Instrument); {
		case !ok:
			problems = append(problems, fmt.Sprintf("position %d: the asset class of instrument %d could not be read (adopted as the order's, %s)", p.ID, p.Instrument, asset.Norm()))
		case cls != asset.Norm():
			problems = append(problems, fmt.Sprintf("position %d: instrument %d is %s, but order %s was stored as %s (adopted as %s)", p.ID, p.Instrument, cls, o.RequestID, asset.Norm(), cls))
			asset = cls
		}
		ap := domain.AgentPosition{
			AccountID: a.ID, PositionID: p.ID, OpenRequestID: o.RequestID,
			Instrument: p.Instrument, Direction: o.Direction, Asset: asset, OpenedAt: now,
		}
		if err := s.d.Store.AgentPositions().Add(ctx, ap); err != nil && !errors.Is(err, domain.ErrConflict) {
			problems = append(problems, fmt.Sprintf("adopting position %d failed: %v", p.ID, err))
			continue
		}
		adopted[p.ID] = true
		s.orderEvent(ctx, a, o.Direction, o.Asset, "position.adopted", domain.SeverityWarning,
			"Position in "+s.instrumentLabel(ctx, p.Instrument)+" adopted as cactusTrade's",
			fmt.Sprintf("eToro holds position %d ($%s) that order %s (%s) provably opened (eToro lists it as that order's own execution) but that was never recorded; it is now closed like any position of cactusTrade", p.ID, p.Amount, o.RequestID, o.State))
	}
	return adopted, suspects, strings.Join(problems, "; ")
}

// proofExecutions looks each order up once (by eToro's order id when known, else our request
// id) and returns the position ids eToro lists as its executions, by request id, and the
// orders whose lookup failed (their suspects wait for the next pass). A 404 proves nothing;
// any other failure is added to problems (the reconciliation is then not OK).
func (s *Service) proofExecutions(ctx context.Context, a domain.Account, orders []domain.Order, problems *[]string) (execs map[string][]int64, failed map[string]bool) {
	execs, failed = map[string][]int64{}, map[string]bool{}
	bctx := ports.WithAccount(ctx, a)
	for _, o := range orders {
		st, err := s.d.Broker.Lookup(bctx, o.RequestID, o.EtoroOrderID)
		switch {
		case err == nil:
			for _, e := range st.Executions {
				execs[o.RequestID] = append(execs[o.RequestID], e.PositionID)
			}
		case errors.Is(err, domain.ErrNotFound):
		default:
			failed[o.RequestID] = true
			*problems = append(*problems, fmt.Sprintf("looking up order %s to prove its positions failed: %v", o.RequestID, err))
		}
	}
	return execs, failed
}

// withOwnAssets returns pf with each position's asset class (R96 96.10): eToro's portfolio
// does not say, and the crypto cap (D93: open + pending crypto) counts open crypto only
// through it. A position cactusTrade opened carries the class stored with its agent position;
// any other position (held on the account by hand) is classified by its instrument
// (assetClassOf: the instrument cache, else eToro's metadata), so a coin bought by hand counts
// against the cap too (review 2026-12-05); it is classified only for a crypto entry (crypto
// true), the only one the cap bears on, and a class that cannot be read then is an error.
// For a share entry such positions stay shares (the zero value). An agent position with an
// unknown class, or a failed read of ours, is an error: no entry is assessed on it
// (CLAUDE.md §2.6).
func (s *Service) withOwnAssets(ctx context.Context, a domain.Account, pf domain.Portfolio, crypto bool) (domain.Portfolio, error) {
	ours, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return pf, fmt.Errorf("reading our positions failed: %w", err)
	}
	asset := make(map[int64]domain.AssetClass, len(ours))
	for _, ap := range ours {
		if !ap.Asset.Known() {
			return pf, fmt.Errorf("position %d has an unknown asset class (%q): no entries until it is fixed: %w", ap.PositionID, ap.Asset, domain.ErrUnavailable)
		}
		asset[ap.PositionID] = ap.Asset
	}
	out := pf
	out.Positions = make([]domain.Position, len(pf.Positions))
	for i, p := range pf.Positions {
		cls, ours := asset[p.ID]
		switch {
		case ours:
			p.Asset = cls
		case crypto:
			held, ok := s.assetClassOf(ctx, a, p.Instrument)
			if !ok {
				return pf, fmt.Errorf("the asset class of position %d (instrument %d, not opened by cactusTrade) cannot be read: no crypto entries until it can: %w", p.ID, p.Instrument, domain.ErrUnavailable)
			}
			p.Asset = held
		}
		out.Positions[i] = p
	}
	return out, nil
}

// assetClassOf classifies an instrument (domain.AssetClassOf its type and exchange) from the
// instrument cache, else from eToro's instrument metadata. ok is false when neither says
// (no type known): the caller fails closed.
func (s *Service) assetClassOf(ctx context.Context, a domain.Account, id domain.InstrumentID) (domain.AssetClass, bool) {
	if in, _, err := s.d.Store.Instruments().Get(ctx, id); err == nil && in.Type != "" {
		return in.Asset(), true
	}
	if s.d.Market == nil {
		return "", false
	}
	ins, err := s.d.Market.Instruments(ports.WithAccount(ctx, a), []domain.InstrumentID{id})
	if err != nil {
		s.d.Log.WarnContext(ctx, "reading an instrument's type failed", "account", a.ID, "instrument", id, "err", err)
		return "", false
	}
	for _, in := range ins {
		if in.ID == id && in.Type != "" {
			return in.Asset(), true
		}
	}
	return "", false
}
