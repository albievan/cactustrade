package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Plain-language questions in the watchlist search (PLAN R61, D53): "the top 10 electric
// automotive companies". The research LLM, with its provider's web search as its only tool,
// names shares; its answer is untrusted data, parsed strictly, and every share is looked up
// on eToro like any search result. Asking adds nothing: the user adds what they choose with
// the ordinary Add button (the eligibility path). Nothing is traded because of an answer.

const (
	// MaxQuestionsPerDay bounds the questions one account asks in 24 hours (each is a paid
	// LLM call with web searches); questionGap is the shortest time between two.
	MaxQuestionsPerDay = 50
	questionGap        = 5 * time.Second
)

// AskedShare is one share an answer named that eToro lists on a market cactusTrade trades.
type AskedShare struct {
	Instrument domain.Instrument
	Reason     string
	Sources    []string
}

// Answer is what a question found. A provider failure is Error (no shares), not an error of
// the use case, like a research run.
type Answer struct {
	Question     string
	Shares       []AskedShare
	Refused      []domain.ResearchRefusal
	Error        string
	CallID       string
	Model        string
	InputTokens  int64
	OutputTokens int64
	Cost         domain.Micros
}

// AskInstruments answers a plain-language question with shares (trade access, like search).
func (s *Service) AskInstruments(ctx context.Context, p Principal, question string) (Answer, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return Answer{}, err
	}
	q, err := domain.ValidateQuestion(question)
	if err != nil {
		return Answer{}, err
	}
	if s.d.Researcher == nil {
		return Answer{}, fmt.Errorf("questions need web research, which is not available: %w", domain.ErrUnavailable)
	}
	if err := s.needBroker(); err != nil {
		return Answer{}, err
	}
	cfg, err := s.researchConfig(ctx)
	if err != nil {
		return Answer{}, fmt.Errorf("app.AskInstruments: %w", err)
	}
	if cfg.RunsPerDay == 0 {
		return Answer{}, fmt.Errorf("web research is switched off (0 runs a day on the LLM page), and questions use it: %w", domain.ErrConflict)
	}
	pr, key, err := s.researchProfile(ctx, cfg)
	if err != nil {
		return Answer{}, err
	}
	mctx, err := s.marketCtx(ctx, v)
	if err != nil {
		return Answer{}, err
	}
	release, err := s.claimQuestion(v.ID)
	if err != nil {
		return Answer{}, err
	}
	defer release()
	req := ports.ResearchRequest{
		Date: s.d.Clock.Now().UTC(), Exchanges: slices.Clone(domain.ResearchExchanges), Max: domain.QuestionCount(q), Question: q,
	}
	start := s.d.Clock.Now()
	res, call, err := s.d.Researcher.Research(ctx, pr.LLMConfig, key, req)
	if err != nil && call.Error == "" {
		call.Error = err.Error()
	}
	if lerr := s.logCall(ctx, &call, v.ID, domain.LLMPurposeSearch, pr, start); lerr != nil {
		s.d.Log.WarnContext(ctx, "question: logging the LLM call failed", "account", v.ID, "profile", pr.ID, "err", lerr)
		call.ID = ""
	}
	out := Answer{Question: q, CallID: call.ID, Model: call.Model, InputTokens: call.InputTokens, OutputTokens: call.OutputTokens, Cost: call.CostMicros}
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	out.Refused = append(out.Refused, res.Refused...)
	seen := map[domain.InstrumentID]bool{}
	for i, raw := range res.Picks {
		if i >= req.Max {
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: domain.PrintableSymbol(raw.Symbol), Reason: "more shares than asked for"})
			continue
		}
		pk, err := domain.ValidateResearchPick(raw)
		if err != nil {
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: domain.PrintableSymbol(raw.Symbol), Reason: err.Error()})
			continue
		}
		in, why := s.pickListing(ctx, mctx, v, pk)
		switch {
		case why != "":
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: pk.Symbol, Reason: why})
		case !seen[in.ID]:
			seen[in.ID] = true
			out.Shares = append(out.Shares, AskedShare{Instrument: in, Reason: pk.Reason, Sources: pk.Sources})
		}
	}
	return out, nil
}

// claimQuestion counts a question before the LLM is asked (a failed call costs too): one at
// a time per account, questionGap apart, at most MaxQuestionsPerDay in 24 hours. The count
// is kept in memory: a restart forgets it.
func (s *Service) claimQuestion(accountID string) (func(), error) {
	l := s.research
	l.mu.Lock()
	defer l.mu.Unlock()
	key := "question." + accountID
	if l.running[key] {
		return nil, fmt.Errorf("a question is already being answered for this account: %w", domain.ErrConflict)
	}
	now := s.d.Clock.Now().UTC()
	asked := recentRuns(l.asked[accountID], now)
	if len(asked) >= MaxQuestionsPerDay {
		return nil, fmt.Errorf("%d questions were asked in the last 24 hours, the most allowed: %w", len(asked), domain.ErrConflict)
	}
	if n := len(asked); n > 0 && now.Sub(asked[n-1]) < questionGap {
		return nil, fmt.Errorf("a question was asked a moment ago; try again in a few seconds: %w", domain.ErrConflict)
	}
	l.asked[accountID] = append(asked, now)
	l.running[key] = true
	return func() {
		l.mu.Lock()
		delete(l.running, key)
		l.mu.Unlock()
	}, nil
}
