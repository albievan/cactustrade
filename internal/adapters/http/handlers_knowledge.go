package httpapi

import (
	"net/http"
	"net/url"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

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
		FomcDatesUntil: openapi_types.Date{Time: v.FOMCDatesUntil}, FomcDatesNeedUpdate: v.FOMCNeedsUpdate,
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

// Notes, sources and feeds (85.11). Who may is decided by the use cases
// (knowledge_sources.go); notes are untrusted text, sent as JSON strings for the web to show
// as text.

func toKnowledgeNote(n app.NoteView) KnowledgeNote {
	codes := n.Codes
	if codes == nil {
		codes = []string{}
	}
	return KnowledgeNote{
		Id: n.ID, Source: NoteSource(n.Source), Kind: KnowledgeNoteKind(n.Kind), Title: n.Title, Url: n.URL, Host: n.Host,
		Codes: codes, InstrumentId: int64(n.Instrument), Symbol: n.Symbol, PublishedAt: n.PublishedAt, FetchedAt: n.FetchedAt,
		Summary: optText(n.Summary), SummaryModel: optText(n.SummaryModel),
	}
}

// ListKnowledgeNotes lists the public notes on the account's Knowledge page (view access).
func (s *Server) ListKnowledgeNotes(w http.ResponseWriter, r *http.Request, accountID string, params ListKnowledgeNotesParams) {
	var inst *domain.InstrumentID
	if params.Instrument != nil {
		inst = ptr(domain.InstrumentID(*params.Instrument))
	}
	var before time.Time
	if params.Before != nil {
		before = *params.Before
	}
	beforeID, limit := "", 0
	if params.BeforeId != nil {
		beforeID = *params.BeforeId
	}
	if params.Limit != nil {
		limit = *params.Limit
	}
	ns, err := s.svc.KnowledgeNotes(r.Context(), state(r).principal, accountID, inst, before, beforeID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]KnowledgeNote, 0, len(ns))
	for _, n := range ns {
		out = append(out, toKnowledgeNote(n))
	}
	writeJSON(w, http.StatusOK, out)
}

func toKnowledgeSources(v app.SourcesView) KnowledgeSources {
	out := KnowledgeSources{
		Contact: v.Contact, UserAgent: v.UserAgent, UpdatedBy: v.UpdatedBy, Sources: make([]KnowledgeSource, 0, len(v.Sources)),
		Summaries: v.Summaries, SummariesPerDay: v.SummariesPerDay, SummariesToday: v.SummariesToday,
		SummaryProfile: optText(v.SummaryProfile), SummaryUnavailable: optText(v.SummaryWhy),
	}
	if !v.UpdatedAt.IsZero() {
		out.UpdatedAt = ptr(v.UpdatedAt)
	}
	for _, src := range v.Sources {
		hosts := src.Hosts
		if hosts == nil {
			hosts = []string{}
		}
		k := KnowledgeSource{
			Source: NoteSource(src.Source), Label: src.Label, Hosts: hosts, On: src.On, Terms: src.Terms, CanEnable: src.CanEnable, LastError: src.LastError,
		}
		if !src.LastFetch.IsZero() {
			k.LastFetch = ptr(src.LastFetch)
		}
		out.Sources = append(out.Sources, k)
	}
	return out
}

// GetKnowledgeSources returns the public sources' settings (admin).
func (s *Server) GetKnowledgeSources(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.KnowledgeSources(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKnowledgeSources(v))
}

// SetKnowledgeSources switches the public sources and sets the contact (admin, web session).
func (s *Server) SetKnowledgeSources(w http.ResponseWriter, r *http.Request) {
	var req KnowledgeSourcesRequest
	if !decode(w, r, &req) {
		return
	}
	on := make(map[domain.NoteSource]bool, len(req.Enabled))
	for _, src := range req.Enabled {
		on[domain.NoteSource(src)] = true
	}
	v, err := s.svc.SetKnowledgeSources(r.Context(), state(r).principal, on, req.Contact, req.Summaries)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toKnowledgeSources(v))
}

func toKnowledgeFeed(f app.FeedView) KnowledgeFeed {
	out := KnowledgeFeed{
		Id: f.ID, InstrumentId: int64(f.Instrument), Symbol: f.Symbol, Url: f.URL, Host: noteHostOf(f.URL), AddedBy: f.AddedByName,
		AddedAt: f.AddedAt, Enabled: f.Enabled, LastError: f.LastError,
	}
	if !f.LastFetch.IsZero() {
		out.LastFetch = ptr(f.LastFetch)
	}
	return out
}

// noteHostOf is an address's host ("" when it has none).
func noteHostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ListKnowledgeFeeds lists the IR feeds (admin).
func (s *Server) ListKnowledgeFeeds(w http.ResponseWriter, r *http.Request) {
	fs, err := s.svc.KnowledgeFeeds(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]KnowledgeFeed, 0, len(fs))
	for _, f := range fs {
		out = append(out, toKnowledgeFeed(f))
	}
	writeJSON(w, http.StatusOK, out)
}

// AddKnowledgeFeed adds an IR feed for a share (admin, web session).
func (s *Server) AddKnowledgeFeed(w http.ResponseWriter, r *http.Request) {
	var req KnowledgeFeedRequest
	if !decode(w, r, &req) {
		return
	}
	f, err := s.svc.AddKnowledgeFeed(r.Context(), state(r).principal, domain.InstrumentID(req.InstrumentId), req.Url)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toKnowledgeFeed(f))
}

// DeleteKnowledgeFeed removes an IR feed (admin, web session).
func (s *Server) DeleteKnowledgeFeed(w http.ResponseWriter, r *http.Request, feedID string) {
	if err := s.svc.DeleteKnowledgeFeed(r.Context(), state(r).principal, feedID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetKnowledgeWhatIf: the account's learnt trades as made and as apply mode would have made
// them (app.KnowledgeWhatIf decides who may and what is counted).
func (s *Server) GetKnowledgeWhatIf(w http.ResponseWriter, r *http.Request, accountID string) {
	v, err := s.svc.KnowledgeWhatIf(r.Context(), state(r).principal, accountID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows := make([]KnowledgeWhatIfRow, 0, len(v.Rows))
	for _, x := range v.Rows {
		rows = append(rows, KnowledgeWhatIfRow{
			PositionId: x.PositionID, Symbol: x.Symbol, Direction: KnowledgeWhatIfRowDirection(x.Direction), ClosedAt: x.ClosedAt,
			Action: KnowledgeWhatIfRowAction(x.Action), FactorBp: int(x.FactorBp), ActualCents: int64(x.Actual), WhatIfCents: int64(x.WhatIf),
		})
	}
	out := KnowledgeWhatIf{
		Mode: LearnMode(v.Mode), Trades: v.Trades, ActualCents: int64(v.Actual), WhatIfCents: int64(v.WhatIf),
		Kept: v.Kept, Skipped: v.Skipped, Shrunk: v.Shrunk, Enlarged: v.Enlarged, Applied: v.Applied, Changed: v.Changed,
		Capped: v.Capped, Rows: rows,
	}
	if !v.From.IsZero() {
		from, to := v.From, v.To
		out.From, out.To = &from, &to
	}
	writeJSON(w, http.StatusOK, out)
}

func toFinnhubSetup(v app.FinnhubSetup) FinnhubSetup {
	out := FinnhubSetup{KeySet: v.KeySet, Company: v.Company, On: v.On, LastError: v.LastError, Categories: make([]FinnhubCategory, 0, len(v.Categories))}
	for _, c := range v.Categories {
		out.Categories = append(out.Categories, FinnhubCategory(c))
	}
	if !v.KeyUpdatedAt.IsZero() {
		out.KeyUpdatedAt = ptr(v.KeyUpdatedAt)
	}
	if !v.LastFetch.IsZero() {
		out.LastFetch = ptr(v.LastFetch)
	}
	return out
}

// GetFinnhubSetup returns Finnhub's setup (admin; R119). Never the key.
func (s *Server) GetFinnhubSetup(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.FinnhubSetupView(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toFinnhubSetup(v))
}

// SetFinnhub stores Finnhub's settings and, when given, its API key (admin, web session).
func (s *Server) SetFinnhub(w http.ResponseWriter, r *http.Request) {
	var req FinnhubRequest
	if !decode(w, r, &req) {
		return
	}
	set := domain.FinnhubSettings{Company: req.Company, Categories: make([]string, 0, len(req.Categories))}
	for _, c := range req.Categories {
		set.Categories = append(set.Categories, string(c))
	}
	v, err := s.svc.SetFinnhub(r.Context(), state(r).principal, set, req.ApiKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toFinnhubSetup(v))
}
