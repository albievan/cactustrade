package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Plain-language questions in the watchlist search (PLAN R61, D53): "the top 10 electric
// automotive companies". The research LLM, with its provider's web search as its only tool,
// names shares; its answer is untrusted data, parsed strictly, and every share is looked up
// on eToro like any search result. Asking adds nothing: the user adds what they choose with
// the ordinary Add button (the eligibility path). Nothing is traded because of an answer.
//
// A question runs in the background (R66, owner 2026-12-01: "let the ai ask run in the
// background and report back with the result in case user browse away from watch list"):
// AskInstruments answers at once with the running job, the answer arrives in AskJobs and as an
// event in the feed, whatever page the user is on. Leaving the page cancels nothing.

const (
	// MaxQuestionsPerDay bounds the questions one account asks in 24 hours (each is a paid
	// LLM call with web searches); questionGap is the shortest time between two.
	MaxQuestionsPerDay = 50
	questionGap        = 5 * time.Second
	// AskTimeout bounds one question in the background: the longest research timeout (5
	// minutes) and a margin.
	AskTimeout = 6 * time.Minute
	// maxAskJobs is how many questions per account are kept (newest first, this process).
	maxAskJobs = 5
)

// The states of a question.
const (
	AskRunning = "running"
	AskDone    = "done"
	AskFailed  = "failed"
)

// AskJob is one question answered in the background. Answer is filled when it has ended;
// Answer.Error says why a failed one failed.
type AskJob struct {
	ID         string
	Question   string
	By         string
	State      string
	StartedAt  time.Time
	FinishedAt time.Time
	Answer     Answer
}

// askJobs keeps each account's latest questions in memory (a restart forgets them; the feed
// keeps the event).
type askJobs struct {
	mu        sync.Mutex
	byAccount map[string][]AskJob
	done      map[string]chan struct{} // closed when the job ends (tests wait on it)
}

func newAskJobs() *askJobs {
	return &askJobs{byAccount: map[string][]AskJob{}, done: map[string]chan struct{}{}}
}

func (a *askJobs) put(accountID string, j AskJob) {
	a.mu.Lock()
	defer a.mu.Unlock()
	js := a.byAccount[accountID]
	if i := slices.IndexFunc(js, func(x AskJob) bool { return x.ID == j.ID }); i >= 0 {
		js[i] = j
		return
	}
	a.byAccount[accountID] = append([]AskJob{j}, js[:min(len(js), maxAskJobs-1)]...)
}

func (a *askJobs) list(accountID string) []AskJob {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.byAccount[accountID])
}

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

// AskInstruments starts answering a plain-language question with shares (trade access, like
// search) and returns the running job at once; the checks that can refuse it run first.
func (s *Service) AskInstruments(ctx context.Context, p Principal, question string) (AskJob, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return AskJob{}, err
	}
	return s.startAsk(ctx, p, v, question, false)
}

// askJobsKey is the key of an account's questions in s.asks: the share watchlist's under the
// account id, the crypto watchlist's (R96) apart from them.
func askJobsKey(accountID string, crypto bool) string {
	if crypto {
		return accountID + "|crypto"
	}
	return accountID
}

// startAsk is AskInstruments for account v: coins only when crypto is set (AskCrypto, R96
// 96.14), shares otherwise. Both kinds share the account's question limits (claimQuestion).
func (s *Service) startAsk(ctx context.Context, p Principal, v domain.AccountView, question string, crypto bool) (AskJob, error) {
	q, err := domain.ValidateQuestion(question)
	if err != nil {
		return AskJob{}, err
	}
	if s.d.Researcher == nil {
		return AskJob{}, fmt.Errorf("questions need web research, which is not available: %w", domain.ErrUnavailable)
	}
	if err := s.needBroker(); err != nil {
		return AskJob{}, err
	}
	cfg, err := s.researchConfig(ctx)
	if err != nil {
		return AskJob{}, fmt.Errorf("app.AskInstruments: %w", err)
	}
	if cfg.RunsPerDay == 0 {
		return AskJob{}, fmt.Errorf("web research is switched off (0 runs a day on the LLM page), and questions use it: %w", domain.ErrConflict)
	}
	pr, key, err := s.researchProfile(ctx, cfg)
	if err != nil {
		return AskJob{}, err
	}
	// The job outlives the request: the user may leave the page (or the server's timeouts end
	// the request); only AskTimeout ends it.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), AskTimeout)
	mctx, err := s.marketCtx(actx, v)
	if err != nil {
		cancel()
		return AskJob{}, err
	}
	release, err := s.claimQuestion(v.ID)
	if err != nil {
		cancel()
		return AskJob{}, err
	}
	job := AskJob{ID: s.d.Random.ID(), Question: q, By: p.Username, State: AskRunning, StartedAt: s.d.Clock.Now().UTC()}
	done := make(chan struct{})
	s.asks.mu.Lock()
	s.asks.done[job.ID] = done
	s.asks.mu.Unlock()
	key2 := askJobsKey(v.ID, crypto)
	s.asks.put(key2, job)
	go func(job AskJob) { // its own copy: the caller gets the running job
		defer close(done)
		defer cancel()
		defer release()
		a := s.answerQuestion(actx, mctx, v, pr, key, q, crypto)
		job.Answer, job.FinishedAt, job.State = a, s.d.Clock.Now().UTC(), AskDone
		if a.Error != "" {
			job.State = AskFailed
		}
		s.asks.put(key2, job)
		s.reportAnswer(actx, v.ID, job, crypto)
	}(job)
	return job, nil
}

// AskJobs lists the current account's latest questions, newest first (trade access).
func (s *Service) AskJobs(ctx context.Context, p Principal) ([]AskJob, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return nil, err
	}
	return s.asks.list(askJobsKey(v.ID, false)), nil
}

// waitAsk waits until the job has ended (tests).
func (s *Service) waitAsk(id string) {
	s.asks.mu.Lock()
	done := s.asks.done[id]
	s.asks.mu.Unlock()
	if done != nil {
		<-done
	}
}

// reportAnswer tells the feed (the bell, on every page) that a question has an answer. A
// crypto question's events are "ask.crypto_done" / "ask.crypto_failed" and point to the crypto
// watchlist.
func (s *Service) reportAnswer(ctx context.Context, accountID string, j AskJob, crypto bool) {
	kind, noun, page := "ask.", "share", "Watchlist"
	if crypto {
		kind, noun, page = "ask.crypto_", "coin", "Crypto watchlist"
	}
	if j.State == AskFailed {
		s.emitFor(ctx, accountID, j.By, kind+"failed", domain.SeverityWarning,
			"Your question could not be answered: “"+domain.Truncate(j.Question, 80)+"”", domain.Truncate(j.Answer.Error, 500))
		return
	}
	syms := make([]string, 0, len(j.Answer.Shares))
	for _, sh := range j.Answer.Shares {
		syms = append(syms, sh.Instrument.Symbol)
	}
	n := len(syms)
	detail := "Open the " + page + " to see them and add the ones you want."
	if n > 0 {
		detail = strings.Join(syms, ", ") + ". " + detail
	}
	s.emitFor(ctx, accountID, j.By, kind+"done", domain.SeverityInfo,
		"Answer ready: "+strconv.Itoa(n)+" "+noun+plural(n)+" for “"+domain.Truncate(j.Question, 80)+"”", detail)
}

// answerQuestion asks the research LLM and checks every share it names (the job's work); for
// a crypto question (R96) every coin it names, which must be a coin eToro lists as such.
func (s *Service) answerQuestion(ctx, mctx context.Context, v domain.AccountView, pr domain.LLMProfile, key, q string, crypto bool) Answer {
	req := ports.ResearchRequest{
		Date: s.d.Clock.Now().UTC(), Exchanges: slices.Clone(domain.ResearchExchanges), Max: domain.QuestionCount(q), Question: q,
	}
	validate, listing, noun := domain.ValidateResearchPick, s.pickListing, "shares"
	if crypto {
		req.Exchanges, req.Crypto = []string{domain.CryptoResearchExchange}, true
		validate, listing, noun = domain.ValidateCryptoPick, s.pickCoin, "coins"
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
		return out
	}
	out.Refused = append(out.Refused, res.Refused...)
	seen := map[domain.InstrumentID]bool{}
	for i, raw := range res.Picks {
		if i >= req.Max {
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: domain.PrintableSymbol(raw.Symbol), Reason: "more " + noun + " than asked for"})
			continue
		}
		pk, err := validate(raw)
		if err != nil {
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: domain.PrintableSymbol(raw.Symbol), Reason: err.Error()})
			continue
		}
		in, why := listing(ctx, mctx, v, pk)
		switch {
		case why != "":
			out.Refused = append(out.Refused, domain.ResearchRefusal{Symbol: pk.Symbol, Reason: why})
		case !seen[in.ID]:
			seen[in.ID] = true
			out.Shares = append(out.Shares, AskedShare{Instrument: in, Reason: pk.Reason, Sources: pk.Sources})
		}
	}
	return out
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
