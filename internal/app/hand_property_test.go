package app

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestEtoroHandPositionsNeverClosed (property, R97 97.4, D96, D99): whatever cactusTrade does
// on an eToro account — entries that fill, are lost, refused or left pending; reconciliations
// (also after a restart: the re-proof, with the holder's positions seeded as pre-R97 heuristic
// adoptions tied to an abandoned or cancelled order, and the portfolio, every read or the hold
// store failing for that reconciliation); supervisor passes across the session's close; a
// drawdown trip; the kill switch, the crypto kill and a force close — and whatever the account
// holder and a person do meanwhile (positions opened in the same shares, both directions, and
// closed; holds resolved "ours" or "holder"), every position cactusTrade closes comes from one
// of its own orders' executions or a hold resolved "ours" — except D99: a SHORT under an OPEN
// hold (closed before its session ends). A position resolved "holder" is never closed.
func TestEtoroHandPositionsNeverClosed(t *testing.T) {
	outcomes := []fakes.SimOutcome{
		fakes.SimFill, fakes.SimFill, fakes.SimLostAnswer, fakes.SimServerError, fakes.SimPendingThenFill,
		fakes.SimPartial, fakes.SimReject, fakes.SimRefused, fakes.SimRateLimitedProcessed,
	}
	insts := []domain.InstrumentID{instNYSE, instLSE}
	dirs := []domain.Direction{domain.Long, domain.Short}
	var closes, hands, holds, adopted, legacy, refused, suspects, resolved int // the property must bite
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(97, seed))
		x := supEnv(t, agentStart)
		x.b.RefLookupNotFound = r.IntN(2) == 0
		x.b.LookupLag = time.Duration(r.IntN(4)) * time.Minute
		limits := domain.DefaultRiskLimits
		handDir := map[int64]domain.Direction{}
		for range 30 {
			switch k := r.IntN(11); {
			case k < 3: // an entry of ours
				x.b.OpenScript = []fakes.SimOutcome{outcomes[r.IntN(len(outcomes))]}
				req := x.entry(dirs[r.IntN(2)])
				req.Instrument, req.PortfolioAt = insts[r.IntN(len(insts))], x.clock.Now()
				_, _ = x.svc.placeEntry(x.ctx, x.a, req, limits)
			case k < 5: // the holder buys or shorts by hand, often the same share
				d := dirs[r.IntN(2)]
				p := x.b.HandOpen(insts[r.IntN(len(insts))], d, domain.Cents(10_00+r.IntN(90_00)))
				handDir[p.ID] = d
			case k == 5: // the holder closes one of theirs by hand
				if hs := x.b.HandPositions; len(hs) > 0 {
					x.b.HandClose(hs[r.IntN(len(hs))])
				}
			case k == 6: // a restart, maybe with a pre-R97 heuristic adoption of a hand position
				x.restart()
				if p, ok := openHand(x, r, handDir); ok && r.IntN(2) == 0 {
					st := []domain.OrderState{domain.OrderAbandoned, domain.OrderCancelled}[r.IntN(2)]
					spec := openSpec(p.Instrument)
					spec.Direction = handDir[p.ID]
					if spec.Direction == domain.Short {
						spec.StopLoss = 103_000_000
					}
					o := x.storedOrder(t, spec, x.clock.Now().Add(-time.Duration(1+r.IntN(30))*time.Minute), st)
					if x.store.AgentPositions().Add(x.ctx, domain.AgentPosition{
						AccountID: x.a.ID, PositionID: p.ID, OpenRequestID: o.RequestID,
						Instrument: p.Instrument, Direction: handDir[p.ID], OpenedAt: x.clock.Now(),
					}) == nil {
						legacy++
					}
				}
				fail := errors.New("down")
				switch r.IntN(4) {
				case 0:
					x.b.PortfolioErr = fail
				case 1:
					x.b.ReadErr = fail
				case 2:
					x.store.HoldsErr = fail
				}
				_, _ = x.svc.Reconcile(x.ctx, x.a.ID)
				if r.IntN(3) == 0 { // the kill while the re-proof has not run
					rep, _ := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill")
					for _, e := range rep.Errors {
						if len(e) > 0 && (contains(e, "not proved cactusTrade's yet") || contains(e, "ownership hold")) {
							refused++
						}
					}
				}
				x.b.PortfolioErr, x.b.ReadErr, x.store.HoldsErr = nil, nil, nil
			case k == 7: // a person resolves an open hold of a position eToro still holds
				for _, h := range x.holds(t) {
					if h.Open() && slices.ContainsFunc(x.b.Positions, func(p domain.Position) bool { return p.ID == h.PositionID }) {
						_, _ = x.svc.ResolveOwnershipHold(x.ctx, x.admin, x.a.ID, h.PositionID, "", []domain.HoldResolution{domain.HoldOurs, domain.HoldHolder}[r.IntN(2)])
						resolved++
						break
					}
				}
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
		hs := x.holds(t)
		holds += len(hs)
		adopted += x.countEvents(t, "position.adopted")
		for _, id := range x.b.ClosedPositions {
			if !slices.Contains(x.b.HandPositions, id) {
				continue // opened by an order of ours (the sim's own executions)
			}
			i := slices.IndexFunc(hs, func(h domain.OwnershipHold) bool { return h.PositionID == id })
			switch {
			case i >= 0 && hs[i].Resolution == domain.HoldOurs:
			case i >= 0 && hs[i].Open() && handDir[id] == domain.Short:
				suspects++ // D99
			default:
				t.Fatalf("seed %d: the holder's position %d (%s) was closed (hold %+v; closes %v, hand %v)", seed, id, handDir[id], hs, x.b.ClosedPositions, x.b.HandPositions)
			}
		}
		noViolations(t, x.b)
	}
	t.Logf("%d closes, %d hand positions, %d holds, %d adoptions, %d legacy, %d refused, %d D99 closes, %d resolved",
		closes, hands, holds, adopted, legacy, refused, suspects, resolved)
	if closes == 0 || hands == 0 || holds == 0 || adopted == 0 || legacy == 0 || refused == 0 || suspects == 0 || resolved == 0 {
		t.Fatalf("the property did not bite: %d closes, %d hand, %d holds, %d adoptions, %d legacy, %d refused, %d D99, %d resolved",
			closes, hands, holds, adopted, legacy, refused, suspects, resolved)
	}
}

// openHand picks a hand position eToro still holds that is neither an agent position nor held.
func openHand(x *execEnv, r *rand.Rand, handDir map[int64]domain.Direction) (domain.Position, bool) {
	var cands []domain.Position
	for _, p := range x.b.Positions {
		if _, hand := handDir[p.ID]; !hand {
			continue
		}
		if _, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, p.ID); err == nil {
			continue
		}
		if _, err := x.store.OwnershipHolds().Get(x.ctx, x.a.ID, p.ID, ""); err == nil {
			continue
		}
		cands = append(cands, p)
	}
	if len(cands) == 0 {
		return domain.Position{}, false
	}
	return cands[r.IntN(len(cands))], true
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
