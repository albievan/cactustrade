package httpapi

import (
	"net/http"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

func toLlmProfile(p app.LLMProfileView) LlmProfile {
	return LlmProfile{
		Id: p.ID, Name: p.Name, Provider: string(p.Provider), Model: p.Model, BaseUrl: p.BaseURL,
		TimeoutSeconds: p.TimeoutSeconds, KeySet: p.KeySet,
		InputPricePerMTok: price(p.InputPrice), OutputPricePerMTok: price(p.OutputPrice),
	}
}

// fromLlmProfileInput converts the request; the prices arrive as decimal strings (USD per
// million tokens) and are stored as micros (OD13).
func fromLlmProfileInput(id string, in LlmProfileInput) (domain.LLMProfile, error) {
	ip, err := parsePrice("inputPricePerMTok", in.InputPricePerMTok)
	if err != nil {
		return domain.LLMProfile{}, err
	}
	op, err := parsePrice("outputPricePerMTok", in.OutputPricePerMTok)
	if err != nil {
		return domain.LLMProfile{}, err
	}
	return domain.LLMProfile{ID: id, Name: in.Name, LLMConfig: domain.LLMConfig{
		Provider: domain.LLMProviderID(in.Provider), Model: in.Model, BaseURL: in.BaseUrl, TimeoutSeconds: in.TimeoutSeconds,
	}, InputPrice: ip, OutputPrice: op}, nil
}

func toLlmSetup(st app.LLMSetup) LlmSetup {
	out := LlmSetup{
		Settings:              LlmSettings{Enabled: st.Settings.Enabled, ActiveProfileId: st.Settings.Active},
		Profiles:              make([]LlmProfile, 0, len(st.Profiles)),
		DefaultAnthropicModel: domain.DefaultAnthropicModel,
	}
	for _, p := range st.Profiles {
		out.Profiles = append(out.Profiles, toLlmProfile(p))
	}
	out.OllamaModels = make([]OllamaModel, 0, len(domain.OllamaModels))
	for _, m := range domain.OllamaModels {
		out.OllamaModels = append(out.OllamaModels, OllamaModel{Name: m.Name, Maker: m.Maker, Size: m.Size, Note: m.Note})
	}
	for _, p := range domain.LLMProviders {
		out.Providers = append(out.Providers, LlmProvider{
			Id: string(p.ID), Label: p.Label, DefaultBaseUrl: p.DefaultBaseURL, KeyRequired: p.KeyRequired, Note: p.Note, WebSearch: p.WebSearch,
		})
	}
	return out
}

// GetLlmSetup returns the reviewer's profiles and the provider list.
func (s *Server) GetLlmSetup(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.LLMSetup(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmSetup(st))
}

// SetLlmSettings switches reviewing on or off and picks the default profile.
func (s *Server) SetLlmSettings(w http.ResponseWriter, r *http.Request) {
	var req LlmSettings
	if !decode(w, r, &req) {
		return
	}
	st, err := s.svc.SetLLMSettings(r.Context(), state(r).principal, domain.LLMSettings{Enabled: req.Enabled, Active: req.ActiveProfileId})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmSetup(st))
}

// CreateLlmProfile adds a profile.
func (s *Server) CreateLlmProfile(w http.ResponseWriter, r *http.Request) {
	var req LlmProfileInput
	if !decode(w, r, &req) {
		return
	}
	in, err := fromLlmProfileInput("", req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.svc.SaveLLMProfile(r.Context(), state(r).principal, in, req.ApiKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toLlmProfile(p))
}

// UpdateLlmProfile changes a profile.
func (s *Server) UpdateLlmProfile(w http.ResponseWriter, r *http.Request, id string) {
	var req LlmProfileInput
	if !decode(w, r, &req) {
		return
	}
	in, err := fromLlmProfileInput(id, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.svc.SaveLLMProfile(r.Context(), state(r).principal, in, req.ApiKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmProfile(p))
}

// DeleteLlmProfile removes a profile.
func (s *Server) DeleteLlmProfile(w http.ResponseWriter, r *http.Request, id string) {
	if err := s.svc.DeleteLLMProfile(r.Context(), state(r).principal, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListLlmModels lists a provider's models.
func (s *Server) ListLlmModels(w http.ResponseWriter, r *http.Request) {
	var req LlmModelsRequest
	if !decode(w, r, &req) {
		return
	}
	in := app.LLMModelsRequest{Config: domain.LLMConfig{Provider: domain.LLMProviderID(req.Provider), BaseURL: req.BaseUrl}}
	if req.ApiKey != nil {
		in.Key = *req.ApiKey
	}
	if req.ProfileId != nil {
		in.ProfileID = *req.ProfileId
	}
	ms, err := s.svc.LLMModels(r.Context(), state(r).principal, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ms == nil {
		ms = []string{}
	}
	writeJSON(w, http.StatusOK, ms)
}

// TestLlmProfile reviews a made-up trade with one profile.
func (s *Server) TestLlmProfile(w http.ResponseWriter, r *http.Request, id string) {
	res, err := s.svc.TestLLM(r.Context(), state(r).principal, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmTestResult(res))
}

// TestLlmForm tests the profile form as typed (nothing is stored).
func (s *Server) TestLlmForm(w http.ResponseWriter, r *http.Request) {
	var req LlmFormTest
	if !decode(w, r, &req) {
		return
	}
	pr, err := fromLlmProfileInput("", req.Profile)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := app.LLMFormTest{Profile: pr}
	if req.Profile.ApiKey != nil {
		in.Key = *req.Profile.ApiKey
	}
	if req.ProfileId != nil {
		in.ProfileID = *req.ProfileId
	}
	res, err := s.svc.TestLLMForm(r.Context(), state(r).principal, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmTestResult(res))
}

func toLlmTestResult(res app.LLMTestResult) LlmTestResult {
	out := LlmTestResult{
		Ok: res.OK, LatencyMs: res.Latency.Milliseconds(), InputTokens: ptr(res.InputTokens), OutputTokens: ptr(res.OutputTokens),
		CostUsd: usd(res.Cost),
	}
	if res.Model != "" {
		out.Model = ptr(res.Model)
	}
	if res.CallID != "" {
		out.CallId = ptr(res.CallID)
	}
	if res.OK {
		v := LlmTestResultVerdict(res.Verdict.Kind)
		out.Verdict, out.SizeMultiplier, out.Reason = &v, ptr(float32(res.Verdict.SizeBp)/float32(domain.FullSize)), ptr(res.Verdict.Reason)
	} else {
		out.Error = ptr(res.Error)
	}
	if res.Request != "" {
		out.Request = ptr(res.Request)
	}
	if res.Response != "" {
		out.Response = ptr(res.Response)
	}
	return out
}

func toReviewerPrompt(v app.ReviewerPromptView) ReviewerPrompt {
	return ReviewerPrompt{
		Instructions: v.Instructions, Custom: v.Custom, DefaultInstructions: v.Default, Rules: v.Rules,
		SampleSystem: v.SampleSystem, SampleUser: v.SampleUser,
	}
}

// GetReviewerPrompt shows how the reviewer is prompted.
func (s *Server) GetReviewerPrompt(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.ReviewerPrompt(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toReviewerPrompt(v))
}

// SetReviewerPrompt stores the reviewer's instructions.
func (s *Server) SetReviewerPrompt(w http.ResponseWriter, r *http.Request) {
	var req ReviewerInstructions
	if !decode(w, r, &req) {
		return
	}
	v, err := s.svc.SetReviewerInstructions(r.Context(), state(r).principal, req.Instructions)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toReviewerPrompt(v))
}

func toLlmPullStatus(st app.LLMPullStatus) LlmPullStatus {
	out := LlmPullStatus{State: LlmPullStatusState(st.State), StartedAt: optTime(st.StartedAt), FinishedAt: optTime(st.FinishedAt)}
	opt := func(v string) *string {
		if v == "" {
			return nil
		}
		return ptr(v)
	}
	out.Model, out.Endpoint, out.By, out.Status, out.Error = opt(st.Model), opt(st.Endpoint), opt(st.By), opt(st.Status), opt(st.Error)
	if st.Total > 0 {
		out.Total, out.Completed = ptr(st.Total), ptr(st.Completed)
	}
	return out
}

// GetLlmPull shows the latest Ollama model download (R57).
func (s *Server) GetLlmPull(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.LLMPullStatus(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmPullStatus(st))
}

// StartLlmPull asks an Ollama server to download a model (R57).
func (s *Server) StartLlmPull(w http.ResponseWriter, r *http.Request) {
	var req LlmPullRequest
	if !decode(w, r, &req) {
		return
	}
	in := app.LLMPullRequest{Provider: domain.LLMProviderID(req.Provider), Model: req.Model}
	if req.BaseUrl != nil {
		in.BaseURL = *req.BaseUrl
	}
	st, err := s.svc.StartLLMPull(r.Context(), state(r).principal, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toLlmPullStatus(st))
}

// CancelLlmPull stops the running download (R57).
func (s *Server) CancelLlmPull(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.CancelLLMPull(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLlmPullStatus(st))
}
