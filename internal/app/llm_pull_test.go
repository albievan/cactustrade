package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// fakePuller reports one progress line, then waits for release (or the context) and ends
// with err.
type fakePuller struct {
	mu      sync.Mutex
	gotCfg  domain.LLMConfig
	gotName string
	release chan struct{}
	err     error
}

func (f *fakePuller) PullModel(ctx context.Context, cfg domain.LLMConfig, model string, progress func(ports.PullProgress)) error {
	f.mu.Lock()
	f.gotCfg, f.gotName = cfg, model
	rel, err := f.release, f.err
	f.mu.Unlock()
	progress(ports.PullProgress{Status: "pulling abc", Total: 200, Completed: 50})
	select {
	case <-rel:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func waitPull(t *testing.T, e *env, want string) LLMPullStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := e.svc.LLMPullStatus(context.Background(), e.admin)
		if err != nil {
			t.Fatal(err)
		}
		if st.State == want {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("download state %q, want %q (%+v)", st.State, want, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestLLMPull is R57 (D48): an admin in the web UI downloads an Ollama model; one at a time,
// with progress, cancel and an audit entry.
func TestLLMPull(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	req := LLMPullRequest{Provider: "ollama_local", BaseURL: "http://host.docker.internal:11434/v1", Model: " llama3.2 "}
	if _, err := e.svc.StartLLMPull(ctx, e.admin, req); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("without a puller: %v", err)
	}
	f := &fakePuller{release: make(chan struct{})}
	e.svc.d.Puller = f
	if st, err := e.svc.LLMPullStatus(ctx, e.admin); err != nil || st.State != PullIdle {
		t.Fatalf("idle = %+v %v", st, err)
	}

	viewer := e.user(t, "vera", domain.RoleViewer)
	if _, err := e.svc.StartLLMPull(ctx, viewer, req); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a viewer started a download")
	}
	if _, err := e.svc.LLMPullStatus(ctx, viewer); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a viewer read the download")
	}
	if _, err := e.svc.StartLLMPull(ctx, apiKey(e.admin), req); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("an API key started a download")
	}
	for _, bad := range []LLMPullRequest{
		{Provider: "openai", Model: "gpt-5"},
		{Provider: "ollama_local", Model: ""},
		{Provider: "ollama_local", Model: "-rm"},
		{Provider: "ollama_local", Model: "a b"},
		{Provider: "ollama_local", Model: "../../etc"},
		{Provider: "ollama_local", Model: "x;rm"},
		{Provider: "ollama_local", Model: strings.Repeat("a", 201)},
		{Provider: "ollama", Model: "llama3.2"}, // a remote server needs its address
		{Provider: "ollama", BaseURL: "http://169.254.169.254/v1", Model: "llama3.2"},
		{Provider: "ollama", BaseURL: "ftp://box/v1", Model: "llama3.2"},
	} {
		if _, err := e.svc.StartLLMPull(ctx, e.admin, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}

	st, err := e.svc.StartLLMPull(ctx, e.admin, req)
	if err != nil || st.State != PullRunning || st.Model != "llama3.2" || st.Endpoint != "http://host.docker.internal:11434/v1" || st.By != "admin" {
		t.Fatalf("start = %+v %v", st, err)
	}
	if !hasAudit(e, "llm.pull", "download llama3.2 from http://host.docker.internal:11434/v1") {
		t.Fatal("start not audited")
	}
	if _, err := e.svc.StartLLMPull(ctx, e.admin, LLMPullRequest{Provider: "ollama_local", Model: "qwen2.5:7b"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second download while one runs: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for st, _ = e.svc.LLMPullStatus(ctx, e.admin); st.Completed != 50 && time.Now().Before(deadline); st, _ = e.svc.LLMPullStatus(ctx, e.admin) {
		time.Sleep(5 * time.Millisecond)
	}
	if st.Status != "pulling abc" || st.Total != 200 || st.Completed != 50 {
		t.Fatalf("progress = %+v", st)
	}
	close(f.release)
	st = waitPull(t, e, PullDone)
	if st.Status != "success" || st.FinishedAt.IsZero() || f.gotName != "llama3.2" || f.gotCfg.Provider != "ollama_local" {
		t.Fatalf("done = %+v (asked %q %+v)", st, f.gotName, f.gotCfg)
	}

	// a failure shows the server's message; a new download may start after it
	f.mu.Lock()
	f.release, f.err = make(chan struct{}), errors.New("ollama: pull model manifest: file does not exist")
	f.mu.Unlock()
	if _, err := e.svc.StartLLMPull(ctx, e.admin, LLMPullRequest{Provider: "ollama", BaseURL: "http://gpu-box:11434/v1", Model: "hf.co/user/repo:Q4_K_M"}); err != nil {
		t.Fatal(err)
	}
	close(f.release)
	if st = waitPull(t, e, PullFailed); st.Error != "ollama: pull model manifest: file does not exist" {
		t.Fatalf("failed = %+v", st)
	}

	// cancel: only an admin in the web UI; nothing running is fine
	f.mu.Lock()
	f.release, f.err = make(chan struct{}), nil
	f.mu.Unlock()
	if _, err := e.svc.StartLLMPull(ctx, e.admin, LLMPullRequest{Provider: "ollama_local", Model: "qwen2.5:7b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelLLMPull(ctx, viewer); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a viewer cancelled the download")
	}
	if st, err = e.svc.CancelLLMPull(ctx, e.admin); err != nil || st.State != PullCancelled || st.Model != "qwen2.5:7b" {
		t.Fatalf("cancel = %+v %v", st, err)
	}
	if !hasAudit(e, "llm.pull", "cancelled the download of qwen2.5:7b") {
		t.Fatal("cancel not audited")
	}
	if st, err = e.svc.CancelLLMPull(ctx, e.admin); err != nil || st.State != PullCancelled {
		t.Fatalf("cancel with nothing running = %+v %v", st, err)
	}
}
