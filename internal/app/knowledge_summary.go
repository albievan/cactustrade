package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// AI summaries of knowledge notes (PLAN 85.12, D81). When an admin has switched summaries on
// (a source setting, off by default) and an LLM profile is configured, each note the fetch
// stored is summarised by that LLM: purpose knowledge, no tools, only the note's title, kind
// and codes inside the delimited untrusted block, the answer cleaned to plain text of at most
// 400 bytes. At most domain.KnowledgeSummariesPerDay calls per UTC day (counted from the LLM
// call log, so a restart does not reset it; a failed call counts too). Every call is logged
// with its usage and cost (the AI usage page). A failure leaves the summary empty (NULL) and
// never fails the fetch. A summary is data: it is shown as text and reaches the reviewer only
// inside the untrusted block (85.13); it never sizes or originates a trade.

// SummaryRun is what the summaries of one fetch did.
type SummaryRun struct {
	Why     string // why nothing was summarised ("" = it ran, or there was nothing new)
	Done    int    // summaries stored
	Failed  int    // calls or writes that failed (the summary stays empty)
	Capped  int    // notes left without a summary because the day's cap was reached
	Profile string // the profile's name
}

// summaryProfile is the LLM the summaries use: the active profile on the LLM page, with its
// key. why says why there is none usable ("" = there is one).
func (s *Service) summaryProfile(ctx context.Context) (domain.LLMProfile, string, string) {
	st, ps, err := s.loadLLM(ctx)
	if err != nil {
		return domain.LLMProfile{}, "", "the LLM setup cannot be read: " + err.Error()
	}
	i := slices.IndexFunc(ps, func(p domain.LLMProfile) bool { return p.ID == st.Active && st.Active != "" })
	if i < 0 {
		return domain.LLMProfile{}, "", "no LLM is configured (choose a profile on the LLM page)"
	}
	pr := ps[i]
	if err := pr.Validate(); err != nil {
		return domain.LLMProfile{}, "", "the LLM profile " + pr.Name + " is not set up completely: " + err.Error()
	}
	key, err := s.llmKey(ctx, pr.ID)
	if err != nil {
		return domain.LLMProfile{}, "", "the LLM key cannot be read: " + err.Error()
	}
	if prov, _ := domain.LLMProviderByID(pr.Provider); prov.KeyRequired && key == "" {
		return domain.LLMProfile{}, "", "the LLM profile " + pr.Name + " has no API key"
	}
	if key != "" {
		if err := pr.ValidateKeyTransport(); err != nil {
			return domain.LLMProfile{}, "", "the LLM profile " + pr.Name + " would send its key unencrypted"
		}
	}
	return pr, key, ""
}

// summaryDayStart is the start of now's UTC day: the cap counts from it.
func summaryDayStart(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// summariesToday counts the summary calls (purpose knowledge) made since the start of now's
// UTC day, failed ones included.
func (s *Service) summariesToday(ctx context.Context, now time.Time) (int, error) {
	us, err := s.d.Store.LLMCalls().Usage(ctx, summaryDayStart(now))
	if err != nil {
		return 0, fmt.Errorf("counting today's summaries: %w", err)
	}
	var n int64
	for _, u := range us {
		if u.Purpose == domain.LLMPurposeKnowledge {
			n += u.Calls
		}
	}
	return int(n), nil
}

// summarizeNotes writes the AI summaries of the notes the fetch stored (see above). It never
// returns an error: what failed is counted in the run.
func (s *Service) summarizeNotes(ctx context.Context, set domain.SourceSettings, notes []domain.KnowledgeNote) SummaryRun {
	var run SummaryRun
	switch {
	case len(notes) == 0:
		return run
	case !set.Summaries:
		return run // off (the default): nothing to say
	case s.d.Summarizer == nil:
		run.Why = "AI summaries are not available in this process"
		return run
	}
	pr, key, why := s.summaryProfile(ctx)
	if why != "" {
		run.Why = why
		return run
	}
	run.Profile = pr.Name
	used, err := s.summariesToday(ctx, s.d.Clock.Now())
	if err != nil {
		// The cap cannot be checked: no call (fail closed on cost).
		run.Why = err.Error()
		return run
	}
	for i, n := range notes {
		if used >= domain.KnowledgeSummariesPerDay {
			run.Capped = len(notes) - i
			break
		}
		if ctx.Err() != nil {
			run.Why = "the fetch was cancelled"
			break
		}
		used++
		start := s.d.Clock.Now()
		summary, call, err := s.d.Summarizer.Summarize(ctx, pr.LLMConfig, key, ports.SummaryInput{Title: n.Title, Kind: n.Kind, Codes: n.Codes})
		summary = domain.CleanSummary(summary) // the adapter cleaned it; a fake or a future one may not
		if err == nil && summary == "" {
			err = errors.New("the summary is empty")
		}
		if err != nil && call.Error == "" {
			call.Error = err.Error()
		}
		if lerr := s.logCall(ctx, &call, "", domain.LLMPurposeKnowledge, pr, start); lerr != nil {
			// A call that cannot be logged cannot be counted against the cap: stop here.
			s.d.Log.WarnContext(ctx, "knowledge summary: logging the LLM call failed", "note", n.ID, "profile", pr.ID, "err", lerr)
			run.Failed++
			run.Why = "an LLM call could not be logged: the summaries stopped"
			break
		}
		if err != nil {
			run.Failed++
			continue
		}
		if err := s.d.Store.Knowledge().SetNoteSummary(ctx, n.ID, summary, domain.Truncate(call.Model, 128)); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				s.d.Log.WarnContext(ctx, "knowledge summary: storing it failed", "note", n.ID, "err", err)
			}
			run.Failed++
			continue
		}
		run.Done++
	}
	return run
}
