package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// maxPullLine bounds one progress line of Ollama's answer.
const maxPullLine = 64 << 10

// OllamaRoot is the server address of an Ollama endpoint: the OpenAI-compatible address
// without its trailing /v1 (http://host:11434/v1 → http://host:11434).
func OllamaRoot(endpoint string) string {
	return strings.TrimSuffix(strings.TrimRight(endpoint, "/"), "/v1")
}

type pullLine struct {
	Status    string `json:"status"`
	Total     int64  `json:"total"`
	Completed int64  `json:"completed"`
	Error     string `json:"error"`
}

// PullModel asks the Ollama server at cfg's address to download model (R57): Ollama's native
// POST /api/pull, streaming one JSON progress line at a time until "success" or an error. It
// sends no key. The caller bounds ctx; the client's own time limit does not apply (a download
// may take long).
func (c *Client) PullModel(ctx context.Context, cfg domain.LLMConfig, model string, progress func(ports.PullProgress)) error {
	body, err := json.Marshal(map[string]any{"model": model, "stream": true})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, OllamaRoot(cfg.Endpoint())+"/api/pull", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	h := http.Client{Transport: c.HTTP.Transport, CheckRedirect: c.HTTP.CheckRedirect, Jar: c.HTTP.Jar} // no overall time limit
	resp, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxPullLine))
		var l pullLine
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &l) == nil && l.Error != "" {
			msg = l.Error
		}
		if resp.StatusCode == http.StatusNotFound && msg == "" || strings.Contains(msg, "404 page not found") {
			msg = "this address has no Ollama /api/pull (is it an Ollama server?)"
		}
		return fmt.Errorf("ollama: HTTP %d: %s", resp.StatusCode, msg)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 4096), maxPullLine)
	done := false
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var l pullLine
		if err := json.Unmarshal(line, &l); err != nil {
			return fmt.Errorf("ollama: unreadable progress line: %w", err)
		}
		if l.Error != "" {
			return fmt.Errorf("ollama: %s", l.Error)
		}
		progress(ports.PullProgress{Status: l.Status, Total: l.Total, Completed: l.Completed})
		if l.Status == "success" {
			done = true
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	if !done {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ollama: the download ended without \"success\"")
	}
	return nil
}
