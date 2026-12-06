package app

import (
	"context"
	"errors"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
)

// Start or stop every agent at once (owner, 2026-12-06: "Add functionality to stop/start all
// agents"). Each agent goes through the one-account use cases (StartAgentKind,
// StopAgentKind) with every check, audit row and event they have; nothing here decides who may
// or whether an agent may start. Real-money accounts are started only when the caller asks for
// them explicitly (includeReal), each still under every real-money condition.

// BulkOutcome says what happened to one agent.
type BulkOutcome string

// Outcomes of a bulk start or stop.
const (
	BulkDone    BulkOutcome = "done"    // started or stopped now
	BulkAlready BulkOutcome = "already" // it was already running (start) or stopped (stop)
	BulkSkipped BulkOutcome = "skipped" // left alone on purpose (Why says why)
	BulkRefused BulkOutcome = "refused" // the one-account use case refused (Why is its reason)
)

// BulkAgentResult is one agent's line in a bulk start or stop.
type BulkAgentResult struct {
	AccountID   string
	AccountName string
	Mode        domain.TradingMode
	Kind        domain.AgentKind
	Outcome     BulkOutcome
	State       domain.AgentState // the agent's state afterwards ("" when unknown)
	Why         string
}

// Reasons an agent is skipped.
const (
	msgBulkRealLeftOut = "a real-money account: tick \"also real-money accounts\" to start it"
	msgBulkLeverOff    = "the crypto lever is off for this account"
	msgBulkKilled      = "killed: an admin must reset it first"
	msgBulkLeverRead   = "the crypto lever could not be read"
)

// StartAllAgents starts the share agent and, where the account's crypto lever is on, the
// crypto agent of every account the agent trades that the caller can see. Real-money accounts
// are left out unless includeReal. Each start is StartAgentKind's (a web session, trade
// access, every condition); a refusal is reported per agent and does not stop the others.
func (s *Service) StartAllAgents(ctx context.Context, p Principal, includeReal bool) ([]BulkAgentResult, error) {
	return s.bulkAgents(ctx, p, true, includeReal)
}

// StopAllAgents stops every agent (share and crypto) of every account the agent trades that
// the caller can see. Exits go on as with a one-account stop; a killed agent is left killed.
func (s *Service) StopAllAgents(ctx context.Context, p Principal) ([]BulkAgentResult, error) {
	return s.bulkAgents(ctx, p, false, true)
}

func (s *Service) bulkAgents(ctx context.Context, p Principal, start, includeReal bool) ([]BulkAgentResult, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return nil, err
	}
	vs, err := s.Accounts(ctx, p)
	if err != nil {
		return nil, err
	}
	out := []BulkAgentResult{}
	for _, v := range vs {
		if !v.Agentable() {
			continue
		}
		kinds := []domain.AgentKind{domain.AgentShares}
		if v.OnPlatform() == domain.PlatformEtoro {
			kinds = append(kinds, domain.AgentCrypto)
		}
		for _, k := range kinds {
			r := BulkAgentResult{AccountID: v.ID, AccountName: v.Name, Mode: v.Mode, Kind: k}
			cur := s.agentStateOf(ctx, v.ID, k)
			switch {
			case start:
				s.bulkStart(ctx, p, v, k, cur, includeReal, &r)
			default:
				s.bulkStop(ctx, p, v, k, cur, &r)
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Service) bulkStart(ctx context.Context, p Principal, v domain.AccountView, k domain.AgentKind, cur domain.AgentState, includeReal bool, r *BulkAgentResult) {
	r.State = cur
	switch {
	case v.Mode == domain.ModeReal && !includeReal:
		r.Outcome, r.Why = BulkSkipped, msgBulkRealLeftOut
		return
	case cur == domain.AgentKilled:
		r.Outcome, r.Why = BulkSkipped, msgBulkKilled
		return
	}
	if k == domain.AgentCrypto {
		on, err := s.readCryptoLever(ctx, v.ID)
		switch {
		case err != nil:
			r.Outcome, r.Why = BulkRefused, msgBulkLeverRead
			return
		case !on:
			r.Outcome, r.Why = BulkSkipped, msgBulkLeverOff
			return
		}
	}
	// A running real agent is started again by this person (StartAgentKind marks it started
	// here after a restart, OD26), so it is not short-cut as "already".
	st, err := s.StartAgentKind(ctx, p, v.ID, k)
	if err != nil {
		s.bulkRefused(ctx, r, err)
		return
	}
	r.State = st.State
	r.Outcome = BulkDone
	if cur == domain.AgentRunning {
		r.Outcome = BulkAlready
	}
}

func (s *Service) bulkStop(ctx context.Context, p Principal, v domain.AccountView, k domain.AgentKind, cur domain.AgentState, r *BulkAgentResult) {
	r.State = cur
	switch cur {
	case domain.AgentStopped:
		r.Outcome = BulkAlready
		return
	case domain.AgentKilled:
		r.Outcome, r.Why = BulkSkipped, "killed (already no new entries)"
		return
	}
	st, err := s.StopAgentKind(ctx, p, v.ID, k)
	if err != nil {
		s.bulkRefused(ctx, r, err)
		return
	}
	r.Outcome, r.State = BulkDone, st.State
}

// bulkWhy is a refusal's reason for people: a fixable setup step's message; for a known
// refusal (forbidden, conflict, unavailable, invalid, view-only, a missing key) the use case's
// message without the "app.X: " prefixes; anything else is not shown (it may carry internals)
// and the caller logs it.
func bulkWhy(err error) (string, bool) {
	var me *domain.MissingError
	if errors.As(err, &me) {
		return me.Msg, true
	}
	var pe *domain.PlatformError
	var ve *domain.ValidationError
	known := errors.As(err, &pe) || errors.As(err, &ve)
	for _, k := range []error{
		domain.ErrForbidden, domain.ErrConflict, domain.ErrUnavailable, domain.ErrInvalid, domain.ErrViewOnly,
		domain.ErrCredentialsMissing, domain.ErrNotFound, domain.ErrUnauthenticated, domain.ErrBusy,
	} {
		known = known || errors.Is(err, k)
	}
	if !known {
		return "it could not be changed: see the log", false
	}
	msg := err.Error()
	for strings.HasPrefix(msg, "app.") {
		_, rest, ok := strings.Cut(msg, ": ")
		if !ok {
			break
		}
		msg = rest
	}
	return msg, true
}

// bulkRefused records a refusal on r, logging one that is not shown.
func (s *Service) bulkRefused(ctx context.Context, r *BulkAgentResult, err error) {
	why, shown := bulkWhy(err)
	r.Outcome, r.Why = BulkRefused, why
	if !shown {
		s.d.Log.WarnContext(ctx, "bulk agent change failed", "account", r.AccountID, "kind", r.Kind, "err", err)
	}
}
