package app

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestEtoroHandPositionsNeverClosed (property, R97 97.4, D96): whatever cactusTrade does on an
// eToro account — entries that fill, are lost, refused or left pending; reconciliations (also
// after a restart: the re-proof); supervisor passes across the session's close; a drawdown
// trip; the kill switch, the crypto kill and a force close — and whatever the account holder
// does by hand meanwhile (positions opened in the same shares, both directions, and closed),
// no close is ever sent for a position the holder opened, and every position cactusTrade
// closes is one its own order opened.
func TestEtoroHandPositionsNeverClosed(t *testing.T) {
	outcomes := []fakes.SimOutcome{
		fakes.SimFill, fakes.SimFill, fakes.SimLostAnswer, fakes.SimServerError, fakes.SimPendingThenFill,
		fakes.SimPartial, fakes.SimReject, fakes.SimRefused, fakes.SimRateLimitedProcessed,
	}
	insts := []domain.InstrumentID{instNYSE, instLSE}
	var closes, hands, holds, adopted int // the property must bite: every kind happens
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(97, seed))
		x := supEnv(t, agentStart)
		x.b.RefLookupNotFound = r.IntN(2) == 0
		x.b.LookupLag = time.Duration(r.IntN(4)) * time.Minute
		limits := domain.DefaultRiskLimits
		for range 30 {
			switch k := r.IntN(10); {
			case k < 3: // an entry of ours
				x.b.OpenScript = []fakes.SimOutcome{outcomes[r.IntN(len(outcomes))]}
				req := x.entry([]domain.Direction{domain.Long, domain.Short}[r.IntN(2)])
				req.Instrument, req.PortfolioAt = insts[r.IntN(len(insts))], x.clock.Now()
				_, _ = x.svc.placeEntry(x.ctx, x.a, req, limits)
			case k < 5: // the holder buys or shorts by hand, often the same share
				x.b.HandOpen(insts[r.IntN(len(insts))], []domain.Direction{domain.Long, domain.Short}[r.IntN(2)], domain.Cents(10_00+r.IntN(90_00)))
			case k == 5: // the holder closes one of theirs by hand
				if hs := x.b.HandPositions; len(hs) > 0 {
					x.b.HandClose(hs[r.IntN(len(hs))])
				}
			case k == 6: // a restart: the next reconciliation proves cactusTrade's positions again
				x.svc.rt.mu.Lock()
				delete(x.svc.rt.reproved, x.a.ID)
				x.svc.rt.mu.Unlock()
				_, _ = x.svc.Reconcile(x.ctx, x.a.ID)
			default: // time passes: supervisor passes (session exits, follow-ups, reconciliation)
				x.clock.Advance(time.Duration(1+r.IntN(90)) * time.Minute)
				_, _ = x.svc.Supervise(x.ctx, x.a.ID)
			}
		}
		// Then everything that closes: a drawdown trip, the crypto kill, the kill switch, a
		// force close.
		x.b.Cash -= 900_000_00
		_, _ = x.svc.Supervise(x.ctx, x.a.ID)
		_, _ = x.svc.KillCrypto(x.ctx, x.admin, x.a.ID, "drill")
		_, _ = x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill")
		_, _ = x.svc.ForceClose(x.ctx, x.admin, x.a.ID, adminPassword)
		for range 3 {
			x.clock.Advance(SupervisorInterval)
			_, _ = x.svc.Supervise(x.ctx, x.a.ID)
		}
		closes += len(x.b.ClosedPositions)
		hands += len(x.b.HandPositions)
		holds += len(x.holds(t))
		adopted += x.countEvents(t, "position.adopted")
		for _, id := range x.b.ClosedPositions {
			if slices.Contains(x.b.HandPositions, id) {
				t.Fatalf("seed %d: the holder's position %d was closed (closes %v, hand %v)", seed, id, x.b.ClosedPositions, x.b.HandPositions)
			}
		}
		noViolations(t, x.b)
	}
	t.Logf("%d closes, %d hand positions, %d holds, %d adoptions", closes, hands, holds, adopted)
	if closes == 0 || hands == 0 || holds == 0 || adopted == 0 {
		t.Fatalf("the property did not bite: %d closes, %d hand positions, %d holds, %d adoptions", closes, hands, holds, adopted)
	}
}
