package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// blockingPuller reports progress and waits until cancelled.
type blockingPuller struct{}

func (blockingPuller) PullModel(ctx context.Context, _ domain.LLMConfig, _ string, progress func(ports.PullProgress)) error {
	progress(ports.PullProgress{Status: "pulling abc", Total: 10, Completed: 4})
	<-ctx.Done()
	return ctx.Err()
}

// TestLlmPull is R57: start (202), status, a second start (409), cancel; CSRF and bad input.
func TestLlmPull(t *testing.T) {
	x := newAgentTCWith(t, func(d *app.Deps) { d.Puller = blockingPuller{} })
	var setup LlmSetup // R59: the model list to pick from
	if code := x.getJSON("/api/v1/llm", &setup); code != 200 || len(setup.OllamaModels) != len(domain.OllamaModels) || setup.OllamaModels[0].Name != domain.OllamaModels[0].Name {
		t.Fatalf("ollama models %d %+v", code, setup.OllamaModels)
	}
	var st map[string]any
	if code := x.getJSON("/api/v1/llm/pull", &st); code != 200 || st["state"] != "idle" {
		t.Fatalf("idle %d %v", code, st)
	}
	body := `{"provider":"ollama_local","baseUrl":"http://host.docker.internal:11434/v1","model":"llama3.2"}`
	if code, _, _ := x.do("POST", "/api/v1/llm/pull", body); code != 403 {
		t.Fatalf("without CSRF %d", code)
	}
	if code, _, _ := x.do("POST", "/api/v1/llm/pull", `{"provider":"openai","model":"gpt"}`, x.csrfHdr()...); code != 400 {
		t.Fatalf("not Ollama %d", code)
	}
	code, m, _ := x.do("POST", "/api/v1/llm/pull", body, x.csrfHdr()...)
	if code != 202 || m["state"] != "running" || m["model"] != "llama3.2" {
		t.Fatalf("start %d %v", code, m)
	}
	if code, _, _ := x.do("POST", "/api/v1/llm/pull", body, x.csrfHdr()...); code != 409 {
		t.Fatalf("second start %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for x.getJSON("/api/v1/llm/pull", &st); st["completed"] != 4.0 && time.Now().Before(deadline); x.getJSON("/api/v1/llm/pull", &st) {
		time.Sleep(5 * time.Millisecond)
	}
	if st["status"] != "pulling abc" || st["total"] != 10.0 {
		t.Fatalf("progress %v", st)
	}
	code, m, _ = x.do("DELETE", "/api/v1/llm/pull", "", x.csrfHdr()...)
	if code != 200 || m["state"] != "cancelled" || m["finishedAt"] == nil {
		t.Fatalf("cancel %d %v", code, m)
	}
	if code := x.anon("GET", "/api/v1/llm/pull", ""); code != 401 {
		t.Fatalf("anonymous %d", code)
	}
}
