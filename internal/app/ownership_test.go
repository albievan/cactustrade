package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// Ownership is proved, never inferred (PLAN R97 97.3, D96): eToro reconciliation adopts a
// position only by its own order's executions, holds a suspect for a person, and keeps its
// hands off every held position.

// handPosition puts a position the account holder opened by hand into eToro's portfolio.
func (x *execEnv) handPosition(id int64, inst domain.InstrumentID, long bool, opened time.Time) domain.Position {
	p := domain.Position{ID: id, Instrument: inst, Long: long, RealAsset: long, CFD: !long, Leverage: 1, Amount: 25_00, OpenRate: 100_000_000, OpenedAt: opened}
	if long {
		p.StopLossRate = 90_000_000
	} else {
		p.StopLossRate = 110_000_000
	}
	x.b.Positions = append(x.b.Positions, p)
	return p
}

// holds returns the account's ownership holds.
func (x *execEnv) holds(t *testing.T) []domain.OwnershipHold {
	t.Helper()
	hs, err := x.store.OwnershipHolds().List(x.ctx, x.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

// lostOpen places a long whose answer is lost and whose lookups by request id always answer
// 404 (eToro's demo, 2026-11-24): abandoned after 2 minutes; eToro holds its position.
func (x *execEnv) lostOpen(t *testing.T) (domain.Order, domain.Position) {
	t.Helper()
	x.b.RefLookupNotFound = true
	x.b.OpenScript = []fakes.SimOutcome{fakes.SimLostAnswer}
	o, _ := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits)
	if o.State != domain.OrderAbandoned {
		t.Fatalf("lost answer = %+v", o)
	}
	pf := x.b.Actual().Positions
	return o, pf[len(pf)-1]
}

// TestReconcileNeverAdoptsWithoutProof: a position one of our orders may have opened but none
// of its own lookups lists is never adopted: it is held for a person (one hold, one warning),
// the account is not reconciled while the hold is open, and nothing is sent for it. A position
// no order of ours may have opened is the holder's: neither adopted nor held.
func TestReconcileNeverAdoptsWithoutProof(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, x *execEnv) (held int64, hand []int64)
	}{
		{"a lost answer eToro filled (lookups 404)", func(t *testing.T, x *execEnv) (int64, []int64) {
			_, p := x.lostOpen(t)
			return p.ID, nil
		}},
		{"a hand buy after our abandoned order, same share", func(t *testing.T, x *execEnv) (int64, []int64) {
			o := x.storedOrder(t, openSpec(instNYSE), x.clock.Now().Add(-time.Hour), domain.OrderAbandoned)
			p := x.handPosition(5001, instNYSE, true, o.SentAt.Add(10*time.Minute))
			return p.ID, nil
		}},
		{"a hand buy after our filled order whose lookup lists only its own", func(t *testing.T, x *execEnv) (int64, []int64) {
			ap := x.openPosition(t, instNYSE, domain.Long)
			p := x.handPosition(5002, instNYSE, true, x.clock.Now().Add(time.Second))
			x.clock.Advance(time.Minute)
			if got := x.agentPositions(t); len(got) != 1 || got[0].PositionID != ap.PositionID {
				t.Fatalf("setup: %+v", got)
			}
			return p.ID, nil
		}},
		{"hand positions no order of ours may have opened", func(t *testing.T, x *execEnv) (int64, []int64) {
			o := x.storedOrder(t, openSpec(instNYSE), x.clock.Now().Add(-time.Hour), domain.OrderAbandoned)
			a := x.handPosition(5003, instNYSE, true, o.SentAt.Add(-10*time.Minute)) // before our send
			b := x.handPosition(5004, instNYSE, false, o.SentAt.Add(time.Minute))    // the other direction
			c := x.handPosition(5005, instLSE, true, o.SentAt.Add(time.Minute))      // another share
			return 0, []int64{a.ID, b.ID, c.ID}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x := newExecEnv(t)
			heldID, hand := tc.setup(t, x)
			before, closes := len(x.agentPositions(t)), x.b.Closes
			r, err := x.svc.Reconcile(x.ctx, x.a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(x.agentPositions(t)); n != before {
				t.Fatalf("adopted without proof: %+v", x.agentPositions(t))
			}
			hs := x.holds(t)
			if heldID == 0 {
				if len(hs) != 0 || !r.OK || x.countEvents(t, "position.unproven") != 0 {
					t.Fatalf("the holder's positions were held: %+v %+v", hs, r)
				}
			} else {
				if len(hs) != 1 || hs[0].PositionID != heldID || !hs[0].Open() || hs[0].Instrument != instNYSE || hs[0].Direction != domain.Long || hs[0].Reason == "" {
					t.Fatalf("holds = %+v", hs)
				}
				if r.OK || !strings.Contains(r.Reason, "ownership hold") {
					t.Fatalf("reconcile = %+v", r)
				}
				// A second pass holds nothing more and warns no more.
				if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || len(x.holds(t)) != 1 || x.countEvents(t, "position.unproven") != 1 {
					t.Fatalf("second pass: %v %+v %d", err, x.holds(t), x.countEvents(t, "position.unproven"))
				}
			}
			for _, id := range append(hand, heldID) {
				if slices.Contains(x.b.ClosedPositions, id) {
					t.Fatalf("position %d was closed", id)
				}
			}
			if x.b.Closes != closes {
				t.Fatalf("reconciliation sent %d closes", x.b.Closes-closes)
			}
		})
	}
}

// TestUnprovenPositionBlocksEntriesKeepsExits: while a hold is open no entry is placed (the
// executor and the agent's gate read the holds themselves, not only the reconciliation), but
// cactusTrade's proven positions are still closed by the supervisor and the kill switch; the
// held position never is. An unreadable hold store refuses entries too. A fill of ours whose
// position is held is not recorded as ours (a person decides).
func TestUnprovenPositionBlocksEntriesKeepsExits(t *testing.T) {
	x := supEnv(t, agentStart)
	ours := x.openPosition(t, instNYSE, domain.Long)
	_, unproven := x.lostOpen(t)
	if r, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || r.OK {
		t.Fatalf("reconcile = %+v %v", r, err)
	}
	// Even if the reconciliation were OK, the executor and the gate read the holds.
	x.svc.setReconciled(x.ctx, x.a, true, "")
	x.svc.d.Market = &fakes.Broker{}
	if err := x.svc.setAgentState(x.ctx, x.a.ID, domain.AgentRunning); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"an open hold", nil, domain.ErrConflict},
		{"an unreadable hold store", errors.New("disk read error"), domain.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x.store.HoldsErr = tc.err
			defer func() { x.store.HoldsErr = nil }()
			opens := x.b.Opens
			if _, err := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits); !errors.Is(err, tc.want) {
				t.Fatalf("entry = %v", err)
			}
			if x.b.Opens != opens {
				t.Fatal("an entry was sent")
			}
			if why := x.svc.agentGateKind(x.ctx, x.a, domain.AgentShares); !strings.Contains(why, "ownership hold") {
				t.Fatalf("gate = %q", why)
			}
		})
	}
	// Exits: the kill switch closes our position, never the held one.
	if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(x.b.ClosedPositions, ours.PositionID) || slices.Contains(x.b.ClosedPositions, unproven.ID) {
		t.Fatalf("closed %v: want %d, never %d", x.b.ClosedPositions, ours.PositionID, unproven.ID)
	}
	for range 3 {
		x.clock.Advance(SupervisorInterval)
		x.supervise(t)
	}
	if slices.Contains(x.b.ClosedPositions, unproven.ID) {
		t.Fatalf("the supervisor closed the held position: %v", x.b.ClosedPositions)
	}
}

// TestHeldFillNotRecorded: a fill of our own order whose position is under a hold (open, or
// resolved as the holder's) is not recorded as ours: the order ends, nothing is closed.
func TestHeldFillNotRecorded(t *testing.T) {
	for name, res := range map[string]domain.HoldResolution{"open": domain.HoldOpen, "holder": domain.HoldHolder} {
		t.Run(name, func(t *testing.T) {
			x := newExecEnv(t)
			// The simulated broker numbers the order 9001 and its position 9002.
			h := domain.OwnershipHold{AccountID: x.a.ID, PositionID: 9002, Instrument: instNYSE, Direction: domain.Long, Reason: "test", CreatedAt: x.clock.Now()}
			if err := x.store.OwnershipHolds().Add(x.ctx, h); err != nil {
				t.Fatal(err)
			}
			if res != domain.HoldOpen {
				h, _ = h.Resolve(res, "albie", x.clock.Now())
				if err := x.store.OwnershipHolds().Resolve(x.ctx, h); err != nil {
					t.Fatal(err)
				}
			} else {
				x.svc.setReconciled(x.ctx, x.a, true, "") // only the hold refuses
				// An open hold refuses the entry before anything is sent.
				if _, err := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits); !errors.Is(err, domain.ErrConflict) {
					t.Fatalf("entry with an open hold: %v", err)
				}
				return
			}
			o, err := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits)
			if err != nil || o.State != domain.OrderFilled || o.PositionID != 9002 {
				t.Fatalf("entry = %+v %v", o, err)
			}
			if aps := x.agentPositions(t); len(aps) != 0 || x.b.Closes != 0 {
				t.Fatalf("held fill recorded %+v or closed (%d)", aps, x.b.Closes)
			}
		})
	}
}

// TestHolderPositionNeverReopened: a position recorded closed that eToro still holds is ours
// again (a lost close answer) — unless it is under a hold that keeps cactusTrade's hands off it
// (open, or the holder's): then it is never reopened and so never closed.
func TestHolderPositionNeverReopened(t *testing.T) {
	tests := []struct {
		name     string
		hold     bool
		res      domain.HoldResolution
		reopened bool
	}{
		{"no hold: ours again", false, "", true},
		{"open hold", true, domain.HoldOpen, false},
		{"the holder's (permanent)", true, domain.HoldHolder, false},
		{"resolved as ours", true, domain.HoldOurs, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x := supEnv(t, agentStart)
			ap := x.openPosition(t, instNYSE, domain.Long)
			x.svc.markClosed(x.ctx, x.a, ap, "test: recorded closed, still open at eToro")
			if tc.hold {
				h := domain.OwnershipHold{AccountID: x.a.ID, PositionID: ap.PositionID, Instrument: instNYSE, Direction: domain.Long, Reason: "test", CreatedAt: x.clock.Now()}
				if err := x.store.OwnershipHolds().Add(x.ctx, h); err != nil {
					t.Fatal(err)
				}
				if tc.res != domain.HoldOpen {
					h, _ = h.Resolve(tc.res, "albie", x.clock.Now())
					if err := x.store.OwnershipHolds().Resolve(x.ctx, h); err != nil {
						t.Fatal(err)
					}
				}
			}
			x.clock.Advance(3 * time.Minute)
			if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil {
				t.Fatal(err)
			}
			got, err := x.store.AgentPositions().Get(x.ctx, x.a.ID, ap.PositionID)
			if err != nil || got.Open() != tc.reopened {
				t.Fatalf("position = %+v %v, want reopened %t", got, err, tc.reopened)
			}
			if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
				t.Fatal(err)
			}
			if closed := slices.Contains(x.b.ClosedPositions, ap.PositionID); closed != tc.reopened {
				t.Fatalf("closed %t, want %t", closed, tc.reopened)
			}
		})
	}
}
