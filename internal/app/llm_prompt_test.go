package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestReviewerPrompt: everyone sees how the reviewer is prompted; only an admin in the web
// UI changes the instructions (audited); the fixed rules always follow (D47).
func TestReviewerPrompt(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	viewer := e.user(t, "vera", domain.RoleViewer)
	r := &fakeReviewer{v: domain.Verdict{Kind: domain.VerdictApprove, Reason: "ok"}}
	e.svc.d.LLM = r

	v, err := e.svc.ReviewerPrompt(ctx, viewer)
	if err != nil || v.Custom || v.Instructions != domain.DefaultReviewerInstructions || v.Default != domain.DefaultReviewerInstructions ||
		v.Rules != domain.ReviewerRules || v.SampleSystem != domain.ReviewerSystemPrompt("") || !strings.Contains(v.SampleUser, "TEST ONLY") {
		t.Fatalf("default view = %+v %v", v, err)
	}
	if _, err := e.svc.SetReviewerInstructions(ctx, viewer, "x"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a viewer changed the prompt")
	}
	api := e.admin
	api.Via = ViaAPIKey
	if _, err := e.svc.SetReviewerInstructions(ctx, api, "x"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("an API key changed the prompt")
	}
	for _, bad := range []string{"a\x00b", "a\u200bb", strings.Repeat("a", domain.MaxReviewerInstructions+1)} {
		if _, err := e.svc.SetReviewerInstructions(ctx, e.admin, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("accepted %q…", bad[:3])
		}
	}

	v, err = e.svc.SetReviewerInstructions(ctx, e.admin, "  Be strict about\r\npenny stocks.  ")
	if err != nil || !v.Custom || v.Instructions != "Be strict about\npenny stocks." || v.SampleSystem != "Be strict about\npenny stocks.\n\n"+domain.ReviewerRules {
		t.Fatalf("custom view = %+v %v", v, err)
	}
	if !hasAudit(e, "llm.prompt", "custom instructions, 29 characters") {
		t.Fatal("prompt change not audited")
	}
	// a test sends the instructions in use
	p, err := e.svc.SaveLLMProfile(ctx, e.admin, domain.LLMProfile{Name: "DS", LLMConfig: domain.LLMConfig{Provider: "deepseek", Model: "deepseek-chat"}}, sp("sk-1"))
	if err != nil {
		t.Fatal(err)
	}
	if res, err := e.svc.TestLLM(ctx, e.admin, p.ID); err != nil || !res.OK || r.gotIn.Instructions != "Be strict about\npenny stocks." {
		t.Fatalf("test = %+v %v (instructions %q)", res, err, r.gotIn.Instructions)
	}

	// the built-in text, or nothing, restores the built-in instructions
	for _, back := range []string{domain.DefaultReviewerInstructions, ""} {
		v, err = e.svc.SetReviewerInstructions(ctx, e.admin, back)
		if err != nil || v.Custom || v.Instructions != domain.DefaultReviewerInstructions {
			t.Fatalf("restore %q… = %+v %v", back[:min(len(back), 8)], v, err)
		}
	}
	if !hasAudit(e, "llm.prompt", "built-in instructions") {
		t.Fatal("restore not audited")
	}

	// an unreadable store is an error (the reviewer then rejects: fail closed)
	fs := &failingSettingsStore{Store: e.store, getErr: errors.New("db down")}
	e.svc.d.Store = fs
	if _, err := e.svc.ReviewerPrompt(ctx, viewer); err == nil {
		t.Fatal("prompt view without a store")
	}
	if _, err := e.svc.reviewerInstructions(ctx); err == nil {
		t.Fatal("instructions without a store")
	}
	fs.getErr, fs.setErr = nil, errors.New("db down")
	if _, err := e.svc.SetReviewerInstructions(ctx, e.admin, "x"); err == nil {
		t.Fatal("stored without a store")
	}
	// without a reviewer adapter the system prompt is still shown
	e.svc.d.Store, e.svc.d.LLM = e.store, nil
	if v, err := e.svc.ReviewerPrompt(ctx, viewer); err != nil || v.SampleSystem != domain.ReviewerSystemPrompt("") || v.SampleUser != "" {
		t.Fatalf("view without an adapter = %+v %v", v, err)
	}
}

// TestTestLLMForm: the profile form is tested as typed, before saving, with the same key
// rules as Load models; the result carries the whole exchange; nothing is stored (D47).
func TestTestLLMForm(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	viewer := e.user(t, "vera", domain.RoleViewer)
	form := domain.LLMProfile{Name: "New", LLMConfig: domain.LLMConfig{Provider: "openai", Model: "gpt-x"}}
	if _, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{Profile: form, Key: "sk-typed"}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("test without a reviewer")
	}
	r := &fakeReviewer{v: domain.Verdict{Kind: domain.VerdictReduce, SizeBp: 5_000, Reason: "wide stop"}}
	e.svc.d.LLM = r
	if _, err := e.svc.TestLLMForm(ctx, viewer, LLMFormTest{Profile: form, Key: "k"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a viewer tested")
	}
	api := e.admin
	api.Via = ViaAPIKey
	if _, err := e.svc.TestLLMForm(ctx, api, LLMFormTest{Profile: form, Key: "k"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("an API key tested")
	}

	res, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{Profile: form, Key: " sk-typed "})
	if err != nil || !res.OK || res.Verdict.Kind != domain.VerdictReduce || r.gotKey != "sk-typed" || r.gotCfg.Model != "gpt-x" ||
		res.Request != "{}" || res.CallID == "" {
		t.Fatalf("typed key = %+v %v", res, err)
	}
	c, err := e.store.LLMCalls().Get(ctx, res.CallID)
	if err != nil || c.Purpose != domain.LLMPurposeTest || c.ProfileID != "" || c.AccountID != "" {
		t.Fatalf("logged call = %+v %v", c, err)
	}
	if !hasAudit(e, "llm.test", "unsaved:New") {
		t.Fatal("form test not audited")
	}
	if st, _ := e.svc.LLMSetup(ctx, e.admin); len(st.Profiles) != 0 {
		t.Fatal("a form test stored a profile")
	}

	// refusals: no key where one is needed, a bad key, a key over http, an invalid form
	for name, req := range map[string]LLMFormTest{
		"no key":          {Profile: form},
		"key with space":  {Profile: form, Key: "a b"},
		"key over http":   {Profile: domain.LLMProfile{LLMConfig: domain.LLMConfig{Provider: "ollama", Model: "llama", BaseURL: "http://gpu-box:11434/v1"}}, Key: "k"},
		"no model":        {Profile: domain.LLMProfile{LLMConfig: domain.LLMConfig{Provider: "openai"}}, Key: "k"},
		"unknown provide": {Profile: domain.LLMProfile{LLMConfig: domain.LLMConfig{Provider: "nope", Model: "m"}}, Key: "k"},
	} {
		if _, err := e.svc.TestLLMForm(ctx, e.admin, req); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// a local model needs no key
	local := domain.LLMProfile{LLMConfig: domain.LLMConfig{Provider: "ollama_local", Model: "llama"}}
	if res, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{Profile: local}); err != nil || !res.OK || r.gotKey != "" {
		t.Fatalf("ollama local = %+v %v", res, err)
	}

	// editing a saved profile: its stored key, only for the same provider and address
	p, err := e.svc.SaveLLMProfile(ctx, e.admin, domain.LLMProfile{Name: "DS", LLMConfig: domain.LLMConfig{Provider: "deepseek", Model: "deepseek-chat"}}, sp("sk-stored"))
	if err != nil {
		t.Fatal(err)
	}
	edited := domain.LLMProfile{Name: "DS", LLMConfig: domain.LLMConfig{Provider: "deepseek", Model: "deepseek-reasoner"}}
	res, err = e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{ProfileID: p.ID, Profile: edited})
	if err != nil || !res.OK || r.gotKey != "sk-stored" || r.gotCfg.Model != "deepseek-reasoner" {
		t.Fatalf("stored key = %+v %v (key %q)", res, err, r.gotKey)
	}
	if c, _ := e.store.LLMCalls().Get(ctx, res.CallID); c.ProfileID != p.ID {
		t.Fatalf("an edited profile's test is logged under %q, want %q", c.ProfileID, p.ID)
	}
	if st, _ := e.svc.LLMSetup(ctx, e.admin); st.Profiles[0].Model != "deepseek-chat" {
		t.Fatal("a form test changed the saved profile")
	}
	moved := edited
	moved.BaseURL = "https://evil.example/v1"
	if _, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{ProfileID: p.ID, Profile: moved}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("stored key sent to another address: %v", err)
	}
	other := edited
	other.Provider = "openai"
	if _, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{ProfileID: p.ID, Profile: other}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("stored key sent to another provider: %v", err)
	}
	if _, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{ProfileID: "nope", Profile: edited}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing profile: %v", err)
	}

	// a profile id that names nothing is refused even with a typed key
	if _, err := e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{ProfileID: "nope", Profile: form, Key: "sk-typed"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("made-up profile id: %v", err)
	}
	if !hasAudit(e, "llm.test", "form test, openai at https://api.openai.com/v1") {
		t.Fatal("the audit does not say where the key went")
	}

	// a provider failure is a result with the whole message and the raw answer
	long := "HTTP 400: " + strings.Repeat("model not found; ", 40)
	r.err = errors.New(long)
	res, err = e.svc.TestLLMForm(ctx, e.admin, LLMFormTest{Profile: form, Key: "sk-typed"})
	if err != nil || res.OK || res.Error != long {
		t.Fatalf("failure = %+v %v", res, err)
	}
	if !hasAudit(e, "llm.test", "failed") {
		t.Fatal("failed test not audited")
	}
}

// TestReviewInstructionsReachEveryReview: the agent, the scanner and the profile test all
// send the admin's instructions; an unreadable store rejects instead (fail closed).
func TestReviewInstructionsReachEveryReview(t *testing.T) {
	ae := newAgentEnv(t)
	r := ae.reviewing(t, verdict(domain.Verdict{Kind: domain.VerdictReject, Reason: "no"}, nil))
	if _, err := ae.svc.SetReviewerInstructions(ae.ctx, ae.admin, "Reject anything in mining."); err != nil {
		t.Fatal(err)
	}
	ae.tick(t)
	if rc, ok := ae.svc.llmCheck(ae.ctx, ae.a.ID, "", *longCand(instNYSE), nil); !ok || rc.Pass {
		t.Fatalf("llmCheck = %+v %v", rc, ok)
	}
	r.mu.Lock()
	seen := append([]ports.ReviewInput(nil), r.seen...)
	r.mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("reviews = %d, want the agent's and the scanner's", len(seen))
	}
	for i, in := range seen {
		if in.Instructions != "Reject anything in mining." {
			t.Fatalf("review %d instructions = %q", i, in.Instructions)
		}
	}

	// only the instructions are unreadable: the profiles load, so only the instruction check
	// can stop the review
	ae.svc.d.Store = noInstructions{ae.store}
	n := len(seen)
	calls := func() int {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.seen)
	}
	if rc, ok := ae.svc.llmCheck(ae.ctx, ae.a.ID, "", *longCand(instNYSE), nil); !ok || rc.Pass || !strings.Contains(rc.Detail, "instructions unreadable") {
		t.Fatalf("llmCheck without instructions = %+v %v", rc, ok)
	}
	dl := &decisionLog{}
	it := &InstrumentTrace{}
	size, ok := ae.svc.agentReview(ae.ctx, ae.a, learnTick{mode: domain.LearnOff}, domain.Instrument{ID: instNYSE}, *longCand(instNYSE), 100_00, nil, domain.Portfolio{}, dl, it)
	if ok || size != 0 || dl.d.Verdict.Kind != domain.VerdictReject || !strings.Contains(dl.d.Verdict.Reason, "instructions unreadable") {
		t.Fatalf("agentReview without instructions = %v %v %+v", size, ok, dl.d.Verdict)
	}
	st, _ := ae.svc.LLMSetup(ae.ctx, ae.admin)
	if _, err := ae.svc.TestLLM(ae.ctx, ae.admin, st.Profiles[0].ID); err == nil {
		t.Fatal("tested without the instructions")
	}
	if calls() != n {
		t.Fatal("the reviewer was asked without the instructions")
	}
}

// noInstructions is a store whose review-instructions setting cannot be read.
type noInstructions struct{ *fakes.Store }

func (s noInstructions) Settings() ports.Settings { return noInstructionSettings{s.Store.Settings()} }

type noInstructionSettings struct{ ports.Settings }

func (s noInstructionSettings) Get(ctx context.Context, k string) (string, error) {
	if k == settingLLMInstructions {
		return "", errors.New("instructions unreadable")
	}
	return s.Settings.Get(ctx, k)
}
