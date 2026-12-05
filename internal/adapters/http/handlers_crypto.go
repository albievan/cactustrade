package httpapi

import (
	"net/http"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

// Crypto (R96, 96.15; owner's decisions D91–D94): the crypto watchlist with its search and
// Ask, the crypto lever, and the crypto agent's controls. Every rule (who may, on which
// account, in a web session or with an API key, demo only, coins only) lives in the use cases;
// these handlers only translate. The share agent's equivalents are handlers_agent.go,
// handlers_market.go and handlers_webresearch.go.

// ListCryptoWatchlist lists an account's crypto watchlist (D91).
func (s *Server) ListCryptoWatchlist(w http.ResponseWriter, r *http.Request, params ListCryptoWatchlistParams) {
	items, err := s.svc.CryptoWatchlist(r.Context(), state(r).principal, accountParam(params.AccountId))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]WatchItem, 0, len(items))
	for _, it := range items {
		out = append(out, toWatchItem(it))
	}
	writeJSON(w, http.StatusOK, out)
}

// AddToCryptoWatchlist adds a coin to an account's crypto watchlist (D91).
func (s *Server) AddToCryptoWatchlist(w http.ResponseWriter, r *http.Request, params AddToCryptoWatchlistParams) {
	var req AddWatchRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.svc.AddToCryptoWatchlist(r.Context(), state(r).principal, accountParam(params.AccountId), domain.InstrumentID(req.InstrumentId))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toWatchItem(it))
}

// RemoveFromCryptoWatchlist removes a coin from an account's crypto watchlist.
func (s *Server) RemoveFromCryptoWatchlist(w http.ResponseWriter, r *http.Request, instrumentID int64, params RemoveFromCryptoWatchlistParams) {
	if err := s.svc.RemoveFromCryptoWatchlist(r.Context(), state(r).principal, accountParam(params.AccountId), domain.InstrumentID(instrumentID)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SearchCrypto searches eToro for coins.
func (s *Server) SearchCrypto(w http.ResponseWriter, r *http.Request, params SearchCryptoParams) {
	res, err := s.svc.SearchCrypto(r.Context(), state(r).principal, accountParam(params.AccountId), params.Q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]Instrument, 0, len(res))
	for _, in := range res {
		out = append(out, toInstrument(in))
	}
	writeJSON(w, http.StatusOK, out)
}

// AskCrypto starts answering a plain-language question with coins in the background; the
// answer is 202 with the running job, as for the share Ask.
func (s *Server) AskCrypto(w http.ResponseWriter, r *http.Request, params AskCryptoParams) {
	var req AskRequest
	if !decode(w, r, &req) {
		return
	}
	j, err := s.svc.AskCrypto(r.Context(), state(r).principal, accountParam(params.AccountId), req.Question)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAskJob(j))
}

// ListCryptoAskJobs lists an account's latest crypto questions, newest first.
func (s *Server) ListCryptoAskJobs(w http.ResponseWriter, r *http.Request, params ListCryptoAskJobsParams) {
	js, err := s.svc.CryptoAskJobs(r.Context(), state(r).principal, accountParam(params.AccountId))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]AskJob, 0, len(js))
	for _, j := range js {
		out = append(out, toAskJob(j))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetCryptoLever returns an account's crypto lever (D92).
func (s *Server) GetCryptoLever(w http.ResponseWriter, r *http.Request, params GetCryptoLeverParams) {
	v, err := s.svc.CryptoLever(r.Context(), state(r).principal, accountParam(params.AccountId))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCryptoLever(v))
}

// SetCryptoLever switches an account's crypto lever (D92); the use case applies every rule
// (the account's owner, a web session, eToro only).
func (s *Server) SetCryptoLever(w http.ResponseWriter, r *http.Request, params SetCryptoLeverParams) {
	var req CryptoLeverChange
	if !decode(w, r, &req) {
		return
	}
	v, err := s.svc.SetCryptoLever(r.Context(), state(r).principal, accountParam(params.AccountId), req.On)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCryptoLever(v))
}

func toCryptoLever(v app.CryptoLeverView) CryptoLever {
	out := CryptoLever{AccountId: v.AccountID, On: v.On, CanEdit: v.CanEdit}
	if v.EditBlocked != "" {
		out.EditBlockedReason = ptr(v.EditBlocked)
	}
	return out
}

// StartCryptoAgent starts the crypto agent (web session only; D94).
func (s *Server) StartCryptoAgent(w http.ResponseWriter, r *http.Request, params StartCryptoAgentParams) {
	st, err := s.svc.StartAgentKind(r.Context(), state(r).principal, accountParam(params.AccountId), domain.AgentCrypto)
	if err != nil {
		s.failAgent(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAgentStatus(st))
}

// PauseCryptoAgent pauses the crypto agent.
func (s *Server) PauseCryptoAgent(w http.ResponseWriter, r *http.Request, params PauseCryptoAgentParams) {
	st, err := s.svc.PauseAgentKind(r.Context(), state(r).principal, accountParam(params.AccountId), domain.AgentCrypto)
	if err != nil {
		s.failAgent(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAgentStatus(st))
}

// StopCryptoAgent stops the crypto agent.
func (s *Server) StopCryptoAgent(w http.ResponseWriter, r *http.Request, params StopCryptoAgentParams) {
	st, err := s.svc.StopAgentKind(r.Context(), state(r).principal, accountParam(params.AccountId), domain.AgentCrypto)
	if err != nil {
		s.failAgent(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAgentStatus(st))
}

// KillCryptoAgent kills the crypto agent: only crypto is flattened (D94). The body
// ({"reason": …}) is optional, as for the account's kill switch.
func (s *Server) KillCryptoAgent(w http.ResponseWriter, r *http.Request, params KillCryptoAgentParams) {
	var req KillRequest
	if r.ContentLength != 0 && r.Header.Get("Content-Type") != "" && !decode(w, r, &req) {
		return
	}
	reason := ""
	if req.Reason != nil {
		reason = *req.Reason
	}
	rep, err := s.svc.KillCrypto(r.Context(), state(r).principal, accountParam(params.AccountId), reason)
	if err != nil {
		s.failAgent(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKillReport(rep))
}

// ResetCryptoKill resets the crypto kill (admin, web session, typed phrase).
func (s *Server) ResetCryptoKill(w http.ResponseWriter, r *http.Request, params ResetCryptoKillParams) {
	var req ResetKillRequest
	if !decode(w, r, &req) {
		return
	}
	st, err := s.svc.ResetCryptoKill(r.Context(), state(r).principal, accountParam(params.AccountId), req.Confirm)
	if err != nil {
		s.failAgent(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAgentStatus(st))
}

// toAgentRound is an agent's latest round on the wire.
func toAgentRound(r *app.AgentRound) *AgentRound {
	if r == nil {
		return nil
	}
	out := &AgentRound{At: r.At, AgeSeconds: int64(r.Age / time.Second), Checked: r.Checked, InSession: r.InSession, Entries: r.Entries, Errors: r.Errors}
	if r.Skipped != "" {
		out.Skipped = ptr(r.Skipped)
	}
	return out
}

// toCryptoAgent is an account's crypto agent block (D94) on the wire.
func toCryptoAgent(v app.CryptoAgentView) *CryptoAgent {
	out := &CryptoAgent{
		Available: v.Available, State: AgentState(v.State), StateSince: optTime(v.StateSince), Killed: v.Killed, Lever: v.Lever,
		CapBp: int(v.Cap), Coins: v.Coins, OpenPositions: v.OpenPositions, PendingOrders: v.Pending,
		Controls: CryptoControls{
			Start: v.Controls.Start, Pause: v.Controls.Pause, Stop: v.Controls.Stop, Kill: v.Controls.Kill, Reset: v.Controls.Reset,
		},
		ResetPhrase: v.ResetPhrase, Missing: make([]CryptoMissingItem, 0, len(v.Missing)), LastRound: toAgentRound(v.LastRound),
		Learning: v.Learning,
	}
	if out.State == "" {
		out.State = AgentStateStopped
	}
	if v.StartBlocked != "" {
		out.Controls.StartBlockedReason = ptr(v.StartBlocked)
	}
	for _, m := range v.Missing {
		out.Missing = append(out.Missing, CryptoMissingItem{What: CryptoMissing(m.What), Text: m.Text, CanFix: m.CanFix})
	}
	return out
}

// optKind is an agent's kind on the wire (nil when unset).
func optKind(k domain.AgentKind) *AgentKind {
	if k == "" {
		return nil
	}
	return ptr(AgentKind(k))
}

// optAsset is an order's or position's asset class on the wire: always set, "" reads as a
// share (domain.AssetClass's zero value).
func optAsset(a domain.AssetClass) *AssetClass {
	if a.Crypto() {
		return ptr(AssetClassCrypto)
	}
	if a == "" || a == domain.AssetShare {
		return ptr(AssetClassShare)
	}
	return nil // an unknown class is not named (the contract has no such value)
}
