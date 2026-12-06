package domain

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestCryptoTarget(t *testing.T) {
	// BCH on 2026-12-06: entry 178.28, the strategy's stop 176.47 (tp 181.90, 2 R), the crypto
	// stop 155.20: the target moves to 2 R of the wider stop.
	entry, old, stop := Micros(178_280_000), Micros(176_469_307), Micros(155_200_568)
	tp := entry + 2*(entry-old)
	got := CryptoTarget(entry, old, stop, tp)
	if want := entry + 2*(entry-stop); got < want-1 || got > want {
		t.Fatalf("target %s, want %s", got, want)
	}
	for _, c := range []struct {
		name               string
		entry, old, st, tp Micros
	}{
		{"target at the entry", 100, 90, 80, 100},
		{"target below the entry", 100, 90, 80, 95},
		{"old stop above the entry", 100, 110, 80, 120},
		{"new stop not wider", 100, 90, 95, 120},
		{"no old stop", 100, 0, 80, 120},
		{"new stop at 0", 100, 90, 0, 120},
	} {
		if got := CryptoTarget(c.entry, c.old, c.st, c.tp); got != c.tp {
			t.Errorf("%s: %d, want %d unchanged", c.name, got, c.tp)
		}
	}
	if got := CryptoTarget(math.MaxInt64-10, math.MaxInt64-11, 1, math.MaxInt64-5); got != math.MaxInt64 {
		t.Fatalf("not saturated: %d", got)
	}
}

// Property: the target never moves in, keeps (within rounding down) the strategy's
// reward-to-risk on the wider stop, and never rises past what that ratio allows.
func TestCryptoTargetKeepsRewardRisk(t *testing.T) {
	r := rand.New(rand.NewPCG(1206, 101))
	for range 5000 {
		entry := Micros(r.Int64N(1e12) + 1_000_000)
		old := entry - Micros(r.Int64N(int64(entry)/10)+1)
		st := old - Micros(r.Int64N(int64(old)/2))
		tp := entry + Micros(r.Int64N(int64(entry)/5)+1)
		got := CryptoTarget(entry, old, st, tp)
		if got < tp {
			t.Fatalf("moved in: %d < %d", got, tp)
		}
		// (got − entry) × (entry − old) ≤ (tp − entry) × (entry − st), and one micro less than
		// the exact target at most.
		if cmpMul(int64(got-entry), int64(entry-old), int64(tp-entry), int64(entry-st)) > 0 {
			t.Fatalf("beyond the ratio: entry %d old %d new %d tp %d → %d", entry, old, st, tp, got)
		}
		if cmpMul(int64(got-entry+1), int64(entry-old), int64(tp-entry), int64(entry-st)) <= 0 && st < old {
			t.Fatalf("rounded more than one micro down: entry %d old %d new %d tp %d → %d", entry, old, st, tp, got)
		}
	}
}
