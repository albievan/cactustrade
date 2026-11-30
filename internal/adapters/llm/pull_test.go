package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

func TestOllamaRoot(t *testing.T) {
	for in, want := range map[string]string{
		"http://host.docker.internal:11434/v1": "http://host.docker.internal:11434",
		"http://gpu-box:11434/v1/":             "http://gpu-box:11434",
		"https://ollama.example/proxy":         "https://ollama.example/proxy",
		"http://localhost:11434":               "http://localhost:11434",
	} {
		if got := OllamaRoot(in); got != want {
			t.Errorf("OllamaRoot(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPullModel(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	answer := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"status":"pulling manifest"}` + "\n" +
			`{"status":"pulling dde5aa3fc5ff","digest":"sha256:dde5","total":2019377376,"completed":1000}` + "\n\n" +
			`{"status":"verifying sha256 digest"}` + "\n" + `{"status":"success"}` + "\n"))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		switch gotBody["model"] {
		case "llama3.2":
			answer(w)
		case "nope":
			_, _ = w.Write([]byte(`{"status":"pulling manifest"}` + "\n" + `{"error":"pull model manifest: file does not exist"}` + "\n"))
		case "cut":
			_, _ = w.Write([]byte(`{"status":"pulling manifest"}` + "\n"))
		case "garbage":
			_, _ = w.Write([]byte("<html>\n"))
		case "gone":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"disk full"}`))
		}
	}))
	defer srv.Close()
	c := New(&http.Client{Timeout: time.Nanosecond}) // the client's own limit must not cut a download
	cfg := domain.LLMConfig{Provider: "ollama", BaseURL: srv.URL + "/v1"}
	var seen []ports.PullProgress
	if err := c.PullModel(context.Background(), cfg, "llama3.2", func(p ports.PullProgress) { seen = append(seen, p) }); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/pull" || gotAuth != "" || gotBody["stream"] != true {
		t.Fatalf("request %s auth %q body %v", gotPath, gotAuth, gotBody)
	}
	if len(seen) != 4 || seen[1] != (ports.PullProgress{Status: "pulling dde5aa3fc5ff", Total: 2019377376, Completed: 1000}) || seen[3].Status != "success" {
		t.Fatalf("progress %+v", seen)
	}
	for model, want := range map[string]string{
		"nope":    "ollama: pull model manifest: file does not exist",
		"cut":     `ollama: the download ended without "success"`,
		"garbage": "ollama: unreadable progress line",
		"gone":    "ollama: HTTP 404: this address has no Ollama /api/pull",
		"other":   "ollama: HTTP 500: disk full",
	} {
		err := c.PullModel(context.Background(), cfg, model, func(ports.PullProgress) {})
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", model, err, want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.PullModel(ctx, cfg, "llama3.2", func(ports.PullProgress) {}); err == nil {
		t.Error("a cancelled download succeeded")
	}
}

// TestPullModelRefusesRedirects: a pull never follows a redirect to another host (the
// client New built refuses them; the pull's copy keeps that).
func TestPullModelRefusesRedirects(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/pull", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := New(&http.Client{})
	err := c.PullModel(context.Background(), domain.LLMConfig{Provider: "ollama", BaseURL: srv.URL + "/v1"}, "llama3.2", func(ports.PullProgress) {})
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") || hit {
		t.Fatalf("err = %v, other server hit = %v", err, hit)
	}
}
