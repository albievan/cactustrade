package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// AI summaries of knowledge notes (PLAN 85.12, D81): purpose knowledge, no tools, no
// credential but the profile's own key. The note's title, kind and codes reach the model only
// inside the delimited untrusted-data block (domain.KnowledgeSummaryPrompt); the answer is
// plain text, cleaned by domain.CleanSummary. It is shown and handed to the reviewer as data;
// it never sizes or originates a trade.

var _ ports.Summarizer = (*Client)(nil)

// summaryMaxTokens bounds the answer (the summary is at most 400 bytes).
const summaryMaxTokens = 400

// Summarize asks the configured provider for a note's summary (see ports.Summarizer). Every
// path fills the trace; neither the trace nor the error holds the key.
func (c *Client) Summarize(ctx context.Context, cfg domain.LLMConfig, apiKey string, in ports.SummaryInput) (string, domain.LLMCall, error) {
	call := domain.LLMCall{Provider: cfg.Provider, Model: cfg.Model}
	fail := func(err error) (string, domain.LLMCall, error) {
		_, call, err = finish(&call, apiKey, err)
		return "", call, err
	}
	p, ok := domain.LLMProviderByID(cfg.Provider)
	if !ok {
		return fail(fmt.Errorf("llm: unknown provider %q", cfg.Provider))
	}
	if p.Anthropic && call.Model == "" {
		call.Model = domain.DefaultAnthropicModel
	}
	if p.KeyRequired && apiKey == "" {
		return fail(fmt.Errorf("llm: the %s API key is not set: %w", p.Label, domain.ErrCredentialsMissing))
	}
	ctx, cancel := context.WithTimeout(ctx, timeout(cfg))
	defer cancel()
	start := c.clock()
	prompt := domain.KnowledgeSummaryPrompt(in.Title, in.Kind, in.Codes)
	var text string
	var err error
	if p.Anthropic {
		text, err = c.summarizeAnthropic(ctx, cfg, apiKey, prompt, &call)
	} else {
		text, err = c.summarizeOpenAI(ctx, cfg, apiKey, prompt, &call)
	}
	call.Latency = c.clock().Sub(start)
	if err != nil {
		return fail(err)
	}
	summary := domain.CleanSummary(text)
	if summary == "" {
		return fail(fmt.Errorf("llm %s: the summary is empty", cfg.Provider))
	}
	_, call, _ = finish(&call, apiKey, nil)
	return summary, call, nil
}

// summarizeAnthropic sends one Messages request without any tool and returns the text.
func (c *Client) summarizeAnthropic(ctx context.Context, cfg domain.LLMConfig, apiKey, prompt string, call *domain.LLMCall) (string, error) {
	params := anthropic.MessageNewParams{
		Model:     call.Model,
		MaxTokens: summaryMaxTokens,
		System:    []anthropic.TextBlockParam{{Text: domain.KnowledgeSummarySystemPrompt}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(prompt))},
		// deliberately no Tools (CLAUDE.md §2.5, D81)
	}
	if b, err := json.Marshal(params); err == nil {
		call.Prompt = string(b)
	}
	rec := &recorder{}
	client := c.anthropicClient(cfg, apiKey)
	resp, err := client.Messages.New(ctx, params, option.WithMiddleware(rec.middleware))
	rec.into(call)
	if err != nil {
		return "", fmt.Errorf("llm anthropic: %w", err)
	}
	if resp.Model != "" {
		call.Model = resp.Model
	}
	call.InputTokens, call.OutputTokens = resp.Usage.InputTokens, resp.Usage.OutputTokens
	if resp.StopReason == anthropic.StopReasonRefusal {
		return "", errors.New("llm anthropic: the model declined to summarise the note")
	}
	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	return text.String(), nil
}

// summaryChatRequest is the whole OpenAI-compatible request: the system and user message.
// There is deliberately no tools, tool_choice, functions or plugins field (CLAUDE.md §2.5).
type summaryChatRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
}

func (c *Client) summarizeOpenAI(ctx context.Context, cfg domain.LLMConfig, apiKey, prompt string, call *domain.LLMCall) (string, error) {
	body, err := json.Marshal(summaryChatRequest{
		Model:     cfg.Model,
		Messages:  []chatMessage{{Role: "system", Content: domain.KnowledgeSummarySystemPrompt}, {Role: "user", Content: prompt}},
		MaxTokens: summaryMaxTokens, // the answer is bounded on every provider, as for Anthropic
	})
	if err != nil {
		return "", fmt.Errorf("llm %s: %w", cfg.Provider, err)
	}
	call.Prompt = string(body)
	data, err := c.do(ctx, http.MethodPost, cfg.Endpoint()+"/chat/completions", apiKey, body)
	call.Response = string(data)
	if err != nil {
		return "", fmt.Errorf("llm %s: %w", cfg.Provider, err)
	}
	var resp chatResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("llm %s: the response is not JSON: %w", cfg.Provider, err)
	}
	if resp.Model != "" {
		call.Model = resp.Model
	}
	call.InputTokens, call.OutputTokens = resp.Usage.PromptTokens, resp.Usage.CompletionTokens
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("llm %s: no answer", cfg.Provider)
	}
	return resp.Choices[0].Message.Content, nil
}
