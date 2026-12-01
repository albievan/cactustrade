package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// R61: a question is answered by the research LLM; every share it names is checked and found
// on eToro, nothing is added and no order is sent.
func TestAskInstruments(t *testing.T) {
	ctx := context.Background()
	re := newResearchEnv(t)
	re.r.picks = []domain.ResearchPick{
		pick("NVDA", "NASDAQ", "NVIDIA Corporation", ""),
		pick("HSBA", "LSE", "HSBC", ""),
		pick("SAP", "XETRA", "SAP", ""),     // not an exchange cactusTrade trades
		pick("ZZZZ", "NYSE", "Nothing", ""), // eToro lists no such share
		pick("BARC", "LSE", "Barclays", ""), // fifth: more than the 4 asked for
	}
	j, err := re.svc.AskInstruments(ctx, re.admin, "  the top 4 electric automotive companies ")
	if err != nil || j.State != AskRunning || j.Question != "the top 4 electric automotive companies" || j.By != "admin" {
		t.Fatalf("job = %+v %v", j, err)
	}
	a := re.answer(t, j.ID, AskDone)
	got := re.r.gotReq
	if got.Question != "the top 4 electric automotive companies" || got.Max != 4 || len(got.Themes) != 0 || len(got.Watchlist) != 0 ||
		re.r.gotKey != "sk-ant-research-0123456789" {
		t.Fatalf("request = %+v key %q", got, re.r.gotKey)
	}
	var syms []string
	for _, s := range a.Shares {
		syms = append(syms, s.Instrument.Symbol)
	}
	if strings.Join(syms, ",") != "NVDA,HSBA.L" || a.Shares[0].Reason != "In the news: NVDA" || len(a.Shares[0].Sources) != 1 {
		t.Fatalf("shares = %+v", a.Shares)
	}
	why := map[string]string{}
	for _, r := range a.Refused {
		why[r.Symbol] = r.Reason
	}
	if len(why) != 3 || !strings.Contains(why["ZZZZ"], "eToro lists no share") || why["BARC"] != "more shares than asked for" || why["SAP"] == "" {
		t.Fatalf("refused = %+v", a.Refused)
	}
	if len(re.watch(t)) != 1 || re.sim.Opens != 0 {
		t.Fatal("a question added a share or sent an order")
	}
	c, err := re.store.LLMCalls().Get(ctx, a.CallID)
	if err != nil || c.Purpose != domain.LLMPurposeSearch || c.CostMicros <= 0 || a.Cost != c.CostMicros || a.Model != "served-research" {
		t.Fatalf("call = %+v %v; answer cost %d", c, err, a.Cost)
	}

	// the answer is reported in the feed, for whatever page the user is on
	evs, _ := re.store.Events().List(ctx, []string{re.acct.ID}, 5)
	if len(evs) == 0 || evs[0].Kind != "ask.done" || !strings.Contains(evs[0].Title, "Answer ready: 2 shares for") ||
		!strings.Contains(evs[0].Detail, "NVDA, HSBA.L") || evs[0].Actor != "admin" {
		t.Fatalf("event = %+v", evs)
	}

	// pacing: not again at once; after the gap it is fine
	if _, err := re.svc.AskInstruments(ctx, re.admin, "electric car makers"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a question straight after another = %v", err)
	}
	re.clock.T = re.clock.T.Add(questionGap)
	re.r.err = errors.New("provider down")
	j, err = re.svc.AskInstruments(ctx, re.admin, "electric car makers")
	if err != nil {
		t.Fatal(err)
	}
	a = re.answer(t, j.ID, AskFailed)
	if a.Error == "" || len(a.Shares) != 0 || re.r.gotReq.Max != domain.DefaultQuestionMax {
		t.Fatalf("a provider failure = %+v", a)
	}
	if evs, _ := re.store.Events().List(ctx, []string{re.acct.ID}, 1); evs[0].Kind != "ask.failed" || !strings.Contains(evs[0].Detail, "provider down") {
		t.Fatalf("failure event = %+v", evs)
	}
	if js, _ := re.svc.AskJobs(ctx, re.admin); len(js) != 2 || js[0].ID != j.ID || js[1].State != AskDone {
		t.Fatalf("jobs = %+v", js)
	}
	// at most MaxQuestionsPerDay in 24 hours
	re.clock.T = re.clock.T.Add(time.Minute)
	re.svc.research.asked[re.acct.ID] = make([]time.Time, MaxQuestionsPerDay)
	for i := range MaxQuestionsPerDay {
		re.svc.research.asked[re.acct.ID][i] = re.clock.T.Add(-time.Hour)
	}
	if _, err := re.svc.AskInstruments(ctx, re.admin, "electric car makers"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("question %d = %v", MaxQuestionsPerDay+1, err)
	}
	re.clock.T = re.clock.T.Add(24 * time.Hour)
	re.r.err = nil
	j, err = re.svc.AskInstruments(ctx, re.admin, "electric car makers")
	if err != nil {
		t.Fatalf("a day later = %v", err)
	}
	re.answer(t, j.ID, AskDone)
}

// A question goes on after the request that asked it has ended (the user left the page).
func TestAskOutlivesTheRequest(t *testing.T) {
	re := newResearchEnv(t)
	re.r.picks = []domain.ResearchPick{pick("NVDA", "NASDAQ", "NVIDIA Corporation", "")}
	rctx, cancel := context.WithCancel(context.Background())
	j, err := re.svc.AskInstruments(rctx, re.admin, "chip makers")
	cancel() // the browser went away
	if err != nil {
		t.Fatal(err)
	}
	if a := re.answer(t, j.ID, AskDone); len(a.Shares) != 1 {
		t.Fatalf("answer = %+v", a)
	}
	// only maxAskJobs are kept, newest first
	for i := range maxAskJobs + 2 {
		re.clock.T = re.clock.T.Add(questionGap)
		j, err := re.svc.AskInstruments(context.Background(), re.admin, "question "+string(rune('a'+i)))
		if err != nil {
			t.Fatal(err)
		}
		re.svc.waitAsk(j.ID)
	}
	if js, _ := re.svc.AskJobs(context.Background(), re.admin); len(js) != maxAskJobs || js[0].Question != "question g" {
		t.Fatalf("jobs = %d, first %q", len(js), js[0].Question)
	}
}

// answer waits for the job and returns its answer, failing unless it ended in state want.
func (re *researchEnv) answer(t *testing.T, id, want string) Answer {
	t.Helper()
	re.svc.waitAsk(id)
	js, err := re.svc.AskJobs(context.Background(), re.admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range js {
		if j.ID == id {
			if j.State != want || j.FinishedAt.IsZero() {
				t.Fatalf("job %s = %s, want %s (%+v)", id, j.State, want, j.Answer)
			}
			return j.Answer
		}
	}
	t.Fatalf("job %s not listed", id)
	return Answer{}
}

func TestAskInstrumentsRefused(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name     string
		question string
		want     error
		setup    func(t *testing.T, re *researchEnv) Principal
	}{
		{"too short", "ev", domain.ErrInvalid, func(*testing.T, *researchEnv) Principal { return Principal{} }},
		{"no account", "electric cars", domain.ErrNotFound, func(t *testing.T, re *researchEnv) Principal { return re.user(t, "vera", domain.RoleViewer) }},
		{"view share only", "electric cars", domain.ErrForbidden, func(t *testing.T, re *researchEnv) Principal {
			op := re.user(t, "otto", domain.RoleOperator)
			_ = re.svc.ShareAccount(ctx, re.admin, re.acct.ID, "otto", domain.AccessView)
			return op
		}},
		{"no researcher", "electric cars", domain.ErrUnavailable, func(_ *testing.T, re *researchEnv) Principal {
			re.svc.d.Researcher = nil
			return re.admin
		}},
		{"research switched off", "electric cars", domain.ErrConflict, func(t *testing.T, re *researchEnv) Principal {
			if _, err := re.svc.SetResearchSettings(ctx, re.admin, domain.ResearchConfig{MaxShares: 5, RunsPerDay: 0}); err != nil {
				t.Fatal(err)
			}
			return re.admin
		}},
		{"no profile", "electric cars", domain.ErrInvalid, func(_ *testing.T, re *researchEnv) Principal {
			_ = re.svc.DeleteLLMProfile(ctx, re.admin, re.prof.ID)
			return re.admin
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			re := newResearchEnv(t)
			p := tt.setup(t, re)
			if p.Username == "" {
				p = re.admin
			}
			if _, err := re.svc.AskInstruments(ctx, p, tt.question); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if re.r.calls != 0 {
				t.Fatal("the LLM was asked")
			}
		})
	}
}
