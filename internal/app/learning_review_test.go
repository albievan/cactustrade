package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// blockedHistory is a broker whose trade-history read waits until release is closed, after
// saying so on entered.
type blockedHistory struct {
	ports.Broker
	entered chan struct{}
	release chan struct{}
}

func (b *blockedHistory) TradeHistory(ctx context.Context, since time.Time) ([]domain.ClosedTrade, error) {
	close(b.entered)
	<-b.release
	return b.Broker.TradeHistory(ctx, since)
}

// TestDataResetWaitsForLearning (review of 85.1–85.8, major 1): a data reset that starts
// while a learning run is inside its trade sync is refused, so the run can never write
// outcomes and a version folded from records the reset wiped; once the run has finished the
// reset goes ahead and leaves no version and no outcome.
func TestDataResetWaitsForLearning(t *testing.T) {
	r := newResetEnv(t)
	r.svc.d.Calendar = testCalendar{}
	if err := r.store.Watchlist().Add(r.ctx, r.a.ID, instNYSE, "test", r.clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.closedTrade(t, learnTrade{pos: 901, net: 15_00, closed: day(22, 16, 0)})
	bh := &blockedHistory{Broker: r.svc.d.Broker, entered: make(chan struct{}), release: make(chan struct{})}
	r.svc.d.Broker = bh
	type result struct {
		run LearnRun
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := r.svc.Learn(r.ctx, r.a.ID)
		done <- result{run, err}
	}()
	<-bh.entered
	r.clock.Advance(time.Minute)
	_, resetErr := r.reset(t)
	close(bh.release)
	res := <-done
	if resetErr == nil {
		// The reset wiped the knowledge under the run: nothing the run wrote may remain.
		if vs, _ := r.store.Knowledge().Versions(r.ctx, r.a.ID, 0, 10); len(vs) != 0 {
			t.Fatalf("a run in flight during the reset stored versions %+v", vs)
		}
		if os, _ := r.store.Knowledge().Outcomes(r.ctx, r.a.ID, time.Time{}, 0, 10); len(os) != 0 {
			t.Fatalf("a run in flight during the reset stored outcomes %+v", os)
		}
		t.Fatal("the reset ran while learning was in flight")
	}
	if !errors.Is(resetErr, domain.ErrConflict) || !errContains(resetErr, "learning after the close runs") {
		t.Fatalf("reset during learning: %v", resetErr)
	}
	if res.err != nil || !res.run.Learned() {
		t.Fatalf("learning: %+v %v", res.run, res.err)
	}
	// Learning has finished: the reset goes ahead and wipes what it learnt.
	r.svc.d.Broker = bh.Broker
	r.clock.Advance(time.Minute)
	if _, err := r.reset(t); err != nil {
		t.Fatal(err)
	}
	if vs, _ := r.store.Knowledge().Versions(r.ctx, r.a.ID, 0, 10); len(vs) != 0 {
		t.Fatalf("versions after the reset %+v", vs)
	}
	if os, _ := r.store.Knowledge().Outcomes(r.ctx, r.a.ID, time.Time{}, 0, 10); len(os) != 0 {
		t.Fatalf("outcomes after the reset %+v", os)
	}
}

// TestLearnClaimRefusedDuringReset: the other direction, under the same lock.
func TestLearnClaimRefusedDuringReset(t *testing.T) {
	var rt runtimeState
	if err := rt.beginReset(); err != nil {
		t.Fatal(err)
	}
	if why := rt.claimLearn("a1"); why != msgResetting {
		t.Fatalf("claim during a reset: %q", why)
	}
	if err := rt.beginReset(); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second reset: %v", err)
	}
	rt.resetting.Store(false)
	if why := rt.claimLearn("a1"); why != "" {
		t.Fatalf("claim after the reset: %q", why)
	}
	if why := rt.claimLearn("a1"); why != msgLearning {
		t.Fatalf("second claim: %q", why)
	}
	if err := rt.beginReset(); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reset while learning: %v", err)
	}
	rt.releaseLearn("a1")
	if err := rt.beginReset(); err != nil {
		t.Fatalf("reset after learning: %v", err)
	}
}

func errContains(err error, s string) bool { return err != nil && strings.Contains(err.Error(), s) }

// TestLearningEnlargementPlaybookCap (review of 85.1–85.8, minor 2): at medium aggressiveness
// the playbooks may suggest at most 20 % of the $10 000 sizing ($2 000); an enlargement of a
// $1 500 candidate stops at $2 000 (not $2 250), and a $2 000 candidate is not enlarged.
func TestLearningEnlargementPlaybookCap(t *testing.T) {
	tests := []struct {
		name      string
		suggested domain.Cents
		want      domain.Cents
		capped    bool
	}{
		{"enlarged up to the cap", 1_500_00, 2_000_00, true},
		{"at the cap: not enlarged", 2_000_00, 2_000_00, true},
		{"inside the cap: enlarged in full", 1_000_00, 1_500_00, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ae := learnAgent(t, domain.LearnApply, recEnlarge)
			if err := ae.store.Settings().Set(ae.ctx, aggressivenessKey(ae.a.ID), string(domain.AggressivenessMedium), ae.clock.Now()); err != nil {
				t.Fatal(err)
			}
			ae.setCand(func(id domain.InstrumentID) *domain.Candidate {
				c := longCand(id)
				c.SuggestedSize = tt.suggested
				return c
			})
			tr := ae.tick(t)
			if len(ae.b.Intents) != 1 || ae.b.Intents[0].Amount != tt.want {
				t.Fatalf("intents %+v, want $%s (trace %+v)", ae.b.Intents, tt.want, tr)
			}
			c, ok := stepOf(tr.Instruments[0], StepRecord)
			if !ok || !c.Pass || strings.Contains(c.Detail, "capped at the playbook's largest position $2000.00") != tt.capped {
				t.Fatalf("record step %+v", c)
			}
			ae.checkIntents(t)
		})
	}
}

// TestLearnPagingTies (review of 85.1–85.8, minor 3): with a page of 3, eight closed trades
// sharing one close time are all learnt once, and the next run (reading the stored outcomes
// the same way) folds only the new trade.
func TestLearnPagingTies(t *testing.T) {
	ae := newAgentEnv(t)
	ae.svc.learnPageSize = 3
	closed := day(23, 16, 0)
	var want []int64
	for i := range 8 {
		ae.closedTrade(t, learnTrade{pos: int64(20 + i), net: 15_00, closed: closed})
		want = append(want, int64(20+i))
	}
	ae.clock.Advance(day(23, 21, 30).Sub(ae.clock.Now()))
	r := ae.learn(t)
	if !r.Learned() || !slices.Equal(r.Positions, want) {
		t.Fatalf("first run %+v, want positions %v", r, want)
	}
	ae.closedTrade(t, learnTrade{pos: 40, net: -30_00, closed: day(24, 16, 0)})
	ae.clock.Advance(day(24, 21, 30).Sub(ae.clock.Now()))
	r = ae.learn(t)
	if !r.Learned() || !slices.Equal(r.Positions, []int64{40}) {
		t.Fatalf("second run %+v", r)
	}
	recs, err := ae.store.Knowledge().Records(ae.ctx, ae.a.ID, r.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec := recordOf(recs, domain.ScopeInstrument, "101"); rec.N != 9 {
		t.Fatalf("instrument record %+v, want 9 trades", rec)
	}
	noBrokerOrders(t, ae.b)
}

// TestDecisionReasonKeepsTheRiskText (review of 85.1–85.8, minor 6): the record's text
// follows the risk engine's reason, so the 500-byte cut never removes the risk engine's text.
func TestDecisionReasonKeepsTheRiskText(t *testing.T) {
	x := newExecEnv(t)
	risk := "allowed " + strings.Repeat("r", 440) + " END"
	dl := &decisionLog{
		d: domain.Decision{
			ID: "d-cut", AccountID: x.a.ID, At: x.clock.Now(), Signal: domain.DecisionSignal{Instrument: instNYSE, Direction: domain.Long},
			Risk: domain.DecisionRisk{Allowed: true, Size: 100_00, Reason: risk}, Outcome: domain.DecisionRejectedCost,
		},
		learn: "observe: would enlarge $2000.00 to $3000.00 (150 %, record score 10000 bp R over 40 trades)",
	}
	var it InstrumentTrace
	x.svc.finishDecision(x.ctx, dl, &it)
	d, err := x.store.Decisions().Get(x.ctx, x.a.ID, "d-cut")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.Risk.Reason, risk+"; record: observe: would enlarge") || len(d.Risk.Reason) > domain.MaxDecisionReason {
		t.Fatalf("stored reason %q (%d bytes)", d.Risk.Reason, len(d.Risk.Reason))
	}
}
