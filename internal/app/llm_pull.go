package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// PullTimeout bounds one model download (R57): large models take long on a slow line.
const PullTimeout = 2 * time.Hour

// The states of a model download.
const (
	PullIdle      = "idle"
	PullRunning   = "running"
	PullDone      = "done"
	PullFailed    = "failed"
	PullCancelled = "cancelled"
)

// LLMPullRequest is a download asked for on the LLM reviewer page: the provider and address
// on the form and the model's name.
type LLMPullRequest struct {
	Provider domain.LLMProviderID
	BaseURL  string
	Model    string
}

// LLMPullStatus is the latest model download of this process (R57).
type LLMPullStatus struct {
	State      string // PullIdle (none yet), PullRunning, PullDone, PullFailed, PullCancelled
	Model      string
	Endpoint   string
	By         string
	Status     string // Ollama's latest progress text
	Total      int64  // bytes of the layer being downloaded (0 = not reported)
	Completed  int64
	Error      string
	StartedAt  time.Time
	FinishedAt time.Time
}

// llmPull holds the download; one runs at a time per process.
type llmPull struct {
	mu     sync.Mutex
	st     LLMPullStatus
	cancel context.CancelFunc
	done   chan struct{}
}

func (l *llmPull) status() LLMPullStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.st.State == "" {
		return LLMPullStatus{State: PullIdle}
	}
	return l.st
}

// StartLLMPull asks an Ollama server to download a model (R57, D48; admin, web session,
// audited). Only the Ollama providers; the address follows the reviewer's address rules. The
// download runs after the answer, bounded by PullTimeout; LLMPullStatus follows it. A second
// download while one runs is a conflict.
func (s *Service) StartLLMPull(ctx context.Context, p Principal, req LLMPullRequest) (LLMPullStatus, error) {
	if err := s.llmAdmin(p); err != nil {
		return LLMPullStatus{}, err
	}
	if s.d.Puller == nil {
		return LLMPullStatus{}, fmt.Errorf("downloading models is not available: %w", domain.ErrUnavailable)
	}
	if req.Provider != "ollama" && req.Provider != "ollama_local" {
		return LLMPullStatus{}, domain.Invalid("provider", "only an Ollama server can download models")
	}
	model := strings.TrimSpace(req.Model)
	if !domain.ValidOllamaModelName(model) {
		return LLMPullStatus{}, domain.Invalid("model", "a model name such as llama3.2 or qwen2.5:7b (letters, digits and . _ : / @ -, at most 200)")
	}
	cfg := domain.LLMConfig{Provider: req.Provider, BaseURL: strings.TrimSpace(req.BaseURL), Model: model}
	if err := cfg.Validate(); err != nil {
		return LLMPullStatus{}, err
	}
	endpoint := cfg.Endpoint()
	s.pull.mu.Lock()
	if s.pull.st.State == PullRunning {
		running := s.pull.st.Model
		s.pull.mu.Unlock()
		return LLMPullStatus{}, fmt.Errorf("%s is still downloading: wait for it or cancel it: %w", running, domain.ErrConflict)
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), PullTimeout)
	done := make(chan struct{})
	s.pull.st = LLMPullStatus{State: PullRunning, Model: model, Endpoint: endpoint, By: p.Username, Status: "starting", StartedAt: s.d.Clock.Now().UTC()}
	s.pull.cancel, s.pull.done = cancel, done
	st := s.pull.st
	s.pull.mu.Unlock()
	s.audit(ctx, p, "llm.pull", "", fmt.Sprintf("download %s from %s", model, endpoint))
	go s.runPull(pctx, cancel, done, cfg)
	return st, nil
}

func (s *Service) runPull(ctx context.Context, cancel context.CancelFunc, done chan struct{}, cfg domain.LLMConfig) {
	defer close(done)
	defer cancel()
	err := s.d.Puller.PullModel(ctx, cfg, cfg.Model, func(pr ports.PullProgress) {
		s.pull.mu.Lock()
		defer s.pull.mu.Unlock()
		s.pull.st.Status, s.pull.st.Total, s.pull.st.Completed = pr.Status, pr.Total, pr.Completed
	})
	s.pull.mu.Lock()
	defer s.pull.mu.Unlock()
	s.pull.st.FinishedAt = s.d.Clock.Now().UTC()
	s.pull.cancel = nil
	switch {
	case err == nil:
		s.pull.st.State, s.pull.st.Status = PullDone, "success"
	case errors.Is(ctx.Err(), context.Canceled):
		s.pull.st.State, s.pull.st.Error = PullCancelled, "cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		s.pull.st.State, s.pull.st.Error = PullFailed, fmt.Sprintf("stopped after %s", PullTimeout)
	default:
		s.pull.st.State, s.pull.st.Error = PullFailed, err.Error()
	}
	s.d.Log.InfoContext(ctx, "ollama model download ended", "model", cfg.Model, "state", s.pull.st.State)
}

// LLMPullStatus is the latest model download of this process (admin).
func (s *Service) LLMPullStatus(_ context.Context, p Principal) (LLMPullStatus, error) {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return LLMPullStatus{}, err
	}
	return s.pull.status(), nil
}

// CancelLLMPull stops the running download (admin, web session, audited) and waits briefly
// for it to end. Nothing running is fine: the status is returned as it is.
func (s *Service) CancelLLMPull(ctx context.Context, p Principal) (LLMPullStatus, error) {
	if err := s.llmAdmin(p); err != nil {
		return LLMPullStatus{}, err
	}
	s.pull.mu.Lock()
	cancel, done, model := s.pull.cancel, s.pull.done, s.pull.st.Model
	s.pull.mu.Unlock()
	if cancel == nil {
		return s.pull.status(), nil
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
	}
	st := s.pull.status()
	if st.State != PullDone && st.State != PullFailed { // it ended before the cancel reached it otherwise
		s.audit(ctx, p, "llm.pull", "", "cancelled the download of "+model)
	}
	return st, nil
}
