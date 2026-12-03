package httpapi

import (
	"net/http"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

// The Knowledge page (PLAN 85.9, D76–D83). Who may do what is decided by the use cases
// (learning_view.go); this file only maps them. Reads are in the read class, the mode, learn
// now and the reset in the mutation class; bodies are JSON (64 KiB).

func toKnowledgeVersion(v app.KnowledgeVersionView) KnowledgeVersion {
	return KnowledgeVersion{
		Id: v.ID, Seq: v.Seq, CreatedAt: v.CreatedAt, Outcomes: v.Outcomes, Reset: v.Reset, By: v.ByName, Note: v.Note,
	}
}

// knowledgeConstants are the learning parameters (D79), fixed in the program.
func knowledgeConstants() KnowledgeConstants {
	scopes := make([]string, 0, len(domain.RecordScopes))
	for _, sc := range domain.RecordScopes {
		scopes = append(scopes, string(sc))
	}
	return KnowledgeConstants{
		PriorK: domain.LearnPriorK, MinSample: domain.LearnMinSample, MinSampleEnlarge: domain.LearnMinSampleEnlarge,
		SkipBelowBp: int(domain.LearnSkipBelowBp), EnlargeFromBp: int(domain.LearnEnlargeFromBp), EnlargeFullBp: int(domain.LearnEnlargeFullBp),
		MinFactorBp: int(domain.LearnMinFactorBp), MaxFactorBp: int(domain.LearnMaxFactorBp),
		EventReleaseFactorBp: int(domain.EventReleaseFactorBp), EventFilingFactorBp: int(domain.EventFilingFactorBp),
		LearnAfterCloseMinutes: int(app.LearnAfterClose / time.Minute), Scopes: scopes,
	}
}

func toKnowledgeStatus(v app.KnowledgeView) KnowledgeStatus {
	out := KnowledgeStatus{
		AccountId: v.Account.ID, AccountName: v.Account.Name, AccountMode: string(v.Account.Mode), Mode: LearnMode(v.Settings.Mode),
		Records: make([]TrackRecord, 0, len(v.Records)), Constants: knowledgeConstants(),
		CanLearnNow: v.LearnNowWhy == "", CanSetMode: v.CanSetMode, CanApply: v.CanApply, CanReset: v.CanReset, ResetPhrase: v.ResetPhrase,
		LearnNowReason: optText(v.LearnNowWhy),
	}
	if !v.Settings.UpdatedAt.IsZero() {
		out.ModeUpdatedAt = ptr(v.Settings.UpdatedAt)
	}
	if v.Version != nil {
		out.Version = ptr(toKnowledgeVersion(*v.Version))
	}
	if !v.LastLearnedAt.IsZero() {
		out.LastLearnedAt = ptr(v.LastLearnedAt)
	}
	for _, r := range v.Records {
		out.Records = append(out.Records, TrackRecord{
			Scope: TrackRecordScope(r.Scope), Key: r.Key, Label: r.Label, Trades: r.N, Wins: r.Wins, MeanRBp: r.MeanRbp,
			ScoreBp: int64(r.Score), Action: RecordAction(r.Action), FactorBp: int(r.FactorBp),
		})
	}
	return out
}

func toKnowledgeOutcome(o domain.TradeOutcome) KnowledgeOutcome {
	return KnowledgeOutcome{
		PositionId: o.PositionID, InstrumentId: int64(o.Instrument), Symbol: o.Symbol, Market: string(o.Market),
		Direction: KnowledgeOutcomeDirection(o.Direction), Playbook: o.Playbook, Regime: string(o.Regime), Verdict: string(o.Verdict),
		Entry: dec(o.Entry), StopLoss: dec(o.Stop), OpenRate: dec(o.Open), CloseRate: dec(o.Close),
		OpenedAt: o.OpenedAt, ClosedAt: o.ClosedAt, HoldSeconds: o.HoldSeconds,
		NetCents: int64(o.Net), InvestedCents: int64(o.Invested), RiskCents: int64(o.Risk),
		RBp: int64(o.Rbp), SlippageBp: int64(o.SlippageBp), LearnedAt: o.LearnedAt,
	}
}

// GetKnowledge returns the account's learning (view access).
func (s *Server) GetKnowledge(w http.ResponseWriter, r *http.Request, accountID string) {
	v, err := s.svc.Knowledge(r.Context(), state(r).principal, accountID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKnowledgeStatus(v))
}

// SetKnowledgeSettings sets the account's learning mode.
func (s *Server) SetKnowledgeSettings(w http.ResponseWriter, r *http.Request, accountID string) {
	var req KnowledgeSettingsRequest
	if !decode(w, r, &req) {
		return
	}
	v, err := s.svc.SetLearnMode(r.Context(), state(r).principal, accountID, domain.LearnMode(req.Mode))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKnowledgeStatus(v))
}

// LearnKnowledgeNow learns from the account's closed trades now.
func (s *Server) LearnKnowledgeNow(w http.ResponseWriter, r *http.Request, accountID string) {
	run, err := s.svc.LearnNow(r.Context(), state(r).principal, accountID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := KnowledgeLearnResult{
		Version:   toKnowledgeVersion(app.KnowledgeVersionView{KnowledgeVersion: run.Version, ByName: state(r).principal.Username}),
		Positions: run.Positions, Skipped: make(map[string]int, len(run.Skipped)),
	}
	if out.Positions == nil {
		out.Positions = []int64{}
	}
	for k, n := range run.Skipped {
		out.Skipped[string(k)] = n
	}
	writeJSON(w, http.StatusOK, out)
}

// ResetKnowledge forgets the account's track records (typed phrase).
func (s *Server) ResetKnowledge(w http.ResponseWriter, r *http.Request, accountID string) {
	var req KnowledgeResetRequest
	if !decode(w, r, &req) {
		return
	}
	v, err := s.svc.ResetKnowledge(r.Context(), state(r).principal, accountID, req.Confirm)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKnowledgeStatus(v))
}

// ListKnowledgeVersions lists the account's versions, newest first (view access).
func (s *Server) ListKnowledgeVersions(w http.ResponseWriter, r *http.Request, accountID string, params ListKnowledgeVersionsParams) {
	var before int64
	if params.BeforeSeq != nil {
		before = *params.BeforeSeq
	}
	limit := 0
	if params.Limit != nil {
		limit = *params.Limit
	}
	vs, err := s.svc.KnowledgeVersions(r.Context(), state(r).principal, accountID, before, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]KnowledgeVersion, 0, len(vs))
	for _, v := range vs {
		out = append(out, toKnowledgeVersion(v))
	}
	writeJSON(w, http.StatusOK, out)
}

// ListKnowledgeOutcomes lists the outcomes learnt, newest close first (view access).
func (s *Server) ListKnowledgeOutcomes(w http.ResponseWriter, r *http.Request, accountID string, params ListKnowledgeOutcomesParams) {
	var before time.Time
	if params.Before != nil {
		before = *params.Before
	}
	var beforePos int64
	if params.BeforePositionId != nil {
		beforePos = *params.BeforePositionId
	}
	limit := 0
	if params.Limit != nil {
		limit = *params.Limit
	}
	os, err := s.svc.KnowledgeOutcomes(r.Context(), state(r).principal, accountID, before, beforePos, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]KnowledgeOutcome, 0, len(os))
	for _, o := range os {
		out = append(out, toKnowledgeOutcome(o))
	}
	writeJSON(w, http.StatusOK, out)
}
