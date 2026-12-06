package app

import (
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestCryptoEntryTargetFollowsStop (R101): the crypto entry's target moves out with the wider
// crypto stop, keeping the strategy's reward-to-risk, and the decision log keeps both.
func TestCryptoEntryTargetFollowsStop(t *testing.T) {
	ce := newCryptoTickEnv(t)
	cand := ce.cand(instBTC)
	if tr := ce.tick(t); tr.Entries != 2 {
		t.Fatalf("trace = %+v", tr)
	}
	ds, err := ce.store.Decisions().List(ce.ctx, ce.a.ID, time.Time{}, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Signal.Instrument != instBTC {
			continue
		}
		s := d.Signal
		if s.StopLoss >= cand.StopLossRate || s.TakeProfit <= cand.TakeProfitRate ||
			s.TakeProfit != domain.CryptoTarget(s.Entry, cand.StopLossRate, s.StopLoss, cand.TakeProfitRate) {
			t.Fatalf("stop %s target %s (strategy %s / %s)", s.StopLoss, s.TakeProfit, cand.StopLossRate, cand.TakeProfitRate)
		}
		return
	}
	t.Fatalf("no BTC decision in %+v", ds)
}
