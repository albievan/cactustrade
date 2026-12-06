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

// restart forgets that the account's positions were proved again (a new process).
func (x *execEnv) restart() {
	x.svc.rt.mu.Lock()
	delete(x.svc.rt.reproved, x.a.ID)
	x.svc.rt.mu.Unlock()
}

// TestLegacyAdoptionsProvedAgain (97.4): after a start, the first reconciliation proves every
// open agent position again. Those an earlier version adopted by its heuristic and that no
// execution of their own order proves are released to an open hold (recorded closed locally,
// nothing sent, one warning) and never closed afterwards; positions proved by the stored id,
// by their order's lookup or by a person stay cactusTrade's and are still closed by the kill
// switch. A failed lookup decides nothing (the next pass tries again).
func TestLegacyAdoptionsProvedAgain(t *testing.T) {
	x := supEnv(t, agentStart)
	stored := x.openPosition(t, instNYSE, domain.Long) // proved by its order's stored position id
	// A lost answer eToro filled, adopted by the old heuristic: its lookup by request id now
	// lists it (proved by lookup).
	x.b.OpenScript = []fakes.SimOutcome{fakes.SimLostAnswer}
	x.b.LookupLag = 3 * time.Minute
	lost, _ := x.svc.placeEntry(x.ctx, x.a, x.entry(domain.Long), domain.DefaultRiskLimits)
	pf := x.b.Actual().Positions
	byLookup := pf[len(pf)-1]
	// The holder's hand buy that the old heuristic adopted for an abandoned order of ours.
	abandoned := x.storedOrder(t, openSpec(instLSE), x.clock.Now().Add(-10*time.Minute), domain.OrderAbandoned)
	hand := x.handPosition(6001, instLSE, true, x.clock.Now().Add(-5*time.Minute))
	// A position a person resolved as cactusTrade's (no order of its own).
	person := x.handPosition(6002, instASX, true, x.clock.Now().Add(-5*time.Minute))
	for _, ap := range []domain.AgentPosition{
		{AccountID: x.a.ID, PositionID: byLookup.ID, OpenRequestID: lost.RequestID, Instrument: instNYSE, Direction: domain.Long, OpenedAt: x.clock.Now()},
		{AccountID: x.a.ID, PositionID: hand.ID, OpenRequestID: abandoned.RequestID, Instrument: instLSE, Direction: domain.Long, OpenedAt: x.clock.Now()},
		{AccountID: x.a.ID, PositionID: person.ID, Instrument: instASX, Direction: domain.Long, OpenedAt: x.clock.Now()},
	} {
		if err := x.store.AgentPositions().Add(x.ctx, ap); err != nil {
			t.Fatal(err)
		}
	}
	ph := domain.OwnershipHold{AccountID: x.a.ID, PositionID: person.ID, Instrument: instASX, Direction: domain.Long, Reason: "test", CreatedAt: x.clock.Now()}
	ph2, _ := ph.Resolve(domain.HoldOurs, "albie", x.clock.Now())
	if err := x.store.OwnershipHolds().Add(x.ctx, ph); err != nil {
		t.Fatal(err)
	}
	if err := x.store.OwnershipHolds().Resolve(x.ctx, ph2); err != nil {
		t.Fatal(err)
	}
	x.clock.Advance(4 * time.Minute) // the lost order's lookup answers now

	// A failed lookup first: nothing is decided, and the re-proof runs again next time.
	x.restart()
	x.b.ReadErr = errors.New("eToro is down")
	if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err == nil {
		t.Fatal("reconcile without eToro")
	}
	x.b.ReadErr = nil
	if len(x.holds(t)) != 1 || len(x.agentPositions(t)) != 4 {
		t.Fatalf("decided without eToro: holds %+v positions %+v", x.holds(t), x.agentPositions(t))
	}

	r, err := x.svc.Reconcile(x.ctx, x.a.ID)
	if err != nil || r.OK || !strings.Contains(r.Reason, "ownership hold") {
		t.Fatalf("reconcile = %+v %v", r, err)
	}
	var open []int64
	for _, ap := range x.agentPositions(t) {
		open = append(open, ap.PositionID)
	}
	slices.Sort(open)
	want := []int64{stored.PositionID, byLookup.ID, person.ID}
	slices.Sort(want)
	if !slices.Equal(open, want) {
		t.Fatalf("open agent positions %v, want %v", open, want)
	}
	if h, err := x.store.OwnershipHolds().Get(x.ctx, x.a.ID, hand.ID, ""); err != nil || !h.Open() || h.Instrument != instLSE {
		t.Fatalf("hold of the hand position = %+v %v", h, err)
	}
	if n := x.countEvents(t, "position.unproven"); n != 1 {
		t.Fatalf("%d position.unproven events", n)
	}
	// Proved once per process: a second pass changes nothing and warns no more.
	if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || len(x.agentPositions(t)) != 3 || x.countEvents(t, "position.unproven") != 1 {
		t.Fatalf("second pass: %v %+v", err, x.agentPositions(t))
	}
	// The kill switch closes what cactusTrade proved, never the released position.
	if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
		t.Fatal(err)
	}
	for _, id := range want {
		if !slices.Contains(x.b.ClosedPositions, id) {
			t.Fatalf("position %d of cactusTrade's was not closed: %v", id, x.b.ClosedPositions)
		}
	}
	if slices.Contains(x.b.ClosedPositions, hand.ID) {
		t.Fatalf("the holder's position was closed: %v", x.b.ClosedPositions)
	}
	// And a direct close of a held position is refused before anything is stored or sent.
	ap, _ := x.store.AgentPositions().Get(x.ctx, x.a.ID, hand.ID)
	closes := x.b.Closes
	if _, err := x.svc.closePosition(x.ctx, x.a, ap, "test", nil); !errors.Is(err, domain.ErrConflict) || x.b.Closes != closes {
		t.Fatalf("close of a held position: %v (%d sent)", err, x.b.Closes-closes)
	}
	x.store.HoldsErr = errors.New("disk read error")
	if _, err := x.svc.closePosition(x.ctx, x.a, ap, "test", nil); !errors.Is(err, domain.ErrUnavailable) || x.b.Closes != closes {
		t.Fatalf("close with unreadable holds: %v", err)
	}
	x.store.HoldsErr = nil
}

// TestReopenNeedsProof (97.4): a position recorded closed that eToro still holds is reopened
// only when proved; an unproved one is held instead and never closed.
func TestReopenNeedsProof(t *testing.T) {
	x := supEnv(t, agentStart)
	abandoned := x.storedOrder(t, openSpec(instNYSE), x.clock.Now().Add(-10*time.Minute), domain.OrderAbandoned)
	hand := x.handPosition(7001, instNYSE, true, x.clock.Now().Add(-5*time.Minute))
	ap := domain.AgentPosition{AccountID: x.a.ID, PositionID: hand.ID, OpenRequestID: abandoned.RequestID, Instrument: instNYSE, Direction: domain.Long, OpenedAt: x.clock.Now(), ClosedAt: x.clock.Now()}
	if err := x.store.AgentPositions().Add(x.ctx, ap); err != nil {
		t.Fatal(err)
	}
	if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := x.store.AgentPositions().Get(x.ctx, x.a.ID, hand.ID); got.Open() {
		t.Fatal("reopened without proof")
	}
	if h, err := x.store.OwnershipHolds().Get(x.ctx, x.a.ID, hand.ID, ""); err != nil || !h.Open() {
		t.Fatalf("hold = %+v %v", h, err)
	}
	if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil || slices.Contains(x.b.ClosedPositions, hand.ID) {
		t.Fatalf("kill: %v closed %v", err, x.b.ClosedPositions)
	}
}

// TestResolveOwnershipMatrix (97.5): who may resolve a hold (the account's owner, or an admin
// with trade access; in a web session only), what input is refused, and what each resolution
// does: "holder" — the position stays the holder's for good (never adopted, never closed) and
// entries resume; "ours" — the reconciliation that follows adopts it and from then on it is
// closed like any position of cactusTrade's. A hold is resolved once.
func TestResolveOwnershipMatrix(t *testing.T) {
	type who func(t *testing.T, x *execEnv) Principal
	owner := func(_ *testing.T, x *execEnv) Principal { return x.admin }
	shared := func(role domain.Role, access domain.AccountAccess) who {
		return func(t *testing.T, x *execEnv) Principal {
			p := x.user(t, "u"+string(role)+string(access), role)
			if err := x.svc.ShareAccount(x.ctx, x.admin, x.a.ID, p.Username, access); err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	apiKey := func(_ *testing.T, x *execEnv) Principal { p := x.admin; p.Via = ViaAPIKey; return p }
	tests := []struct {
		name   string
		who    who
		pos    int64 // 0 = the held position
		res    domain.HoldResolution
		want   error
		closed bool // the held position is closed by the kill afterwards
	}{
		{"owner: the holder's", owner, 0, domain.HoldHolder, nil, false},
		{"owner: ours", owner, 0, domain.HoldOurs, nil, true},
		{"admin with trade access", shared(domain.RoleAdmin, domain.AccessTrade), 0, domain.HoldHolder, nil, false},
		{"admin with view access", shared(domain.RoleAdmin, domain.AccessView), 0, domain.HoldHolder, domain.ErrForbidden, false},
		{"operator with trade access", shared(domain.RoleOperator, domain.AccessTrade), 0, domain.HoldOurs, domain.ErrForbidden, false},
		{"viewer", shared(domain.RoleViewer, domain.AccessView), 0, domain.HoldHolder, domain.ErrForbidden, false},
		{"the owner with an API key", apiKey, 0, domain.HoldHolder, domain.ErrForbidden, false},
		{"no such hold", owner, 424242, domain.HoldHolder, domain.ErrNotFound, false},
		{"back to open", owner, 0, domain.HoldOpen, domain.ErrInvalid, false},
		{"unknown resolution", owner, 0, "later", domain.ErrInvalid, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x := supEnv(t, agentStart)
			_, held := x.lostOpen(t)
			if r, err := x.svc.Reconcile(x.ctx, x.a.ID); err != nil || r.OK {
				t.Fatalf("setup reconcile = %+v %v", r, err)
			}
			p := tc.who(t, x)
			pos := tc.pos
			if pos == 0 {
				pos = held.ID
			}
			got, err := x.svc.ResolveOwnershipHold(x.ctx, p, x.a.ID, pos, "", tc.res)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				if hs, _ := x.store.OwnershipHolds().ListOpen(x.ctx, x.a.ID); len(hs) != 1 {
					t.Fatalf("a refused resolve changed the hold: %+v", hs)
				}
				return
			}
			if err != nil || got.Resolution != tc.res || got.ResolvedBy != p.Username || got.Symbol != "AAPL" {
				t.Fatalf("= %+v %v", got, err)
			}
			if !x.audited("ownership.resolve") || x.countEvents(t, "ownership.resolved") != 1 {
				t.Fatal("not audited or announced")
			}
			// Reconciled at once: entries may resume.
			if r := x.svc.Reconciled(x.a.ID); !r.OK {
				t.Fatalf("reconciliation after the resolve = %+v", r)
			}
			_, aerr := x.store.AgentPositions().Get(x.ctx, x.a.ID, held.ID)
			if (aerr == nil) != (tc.res == domain.HoldOurs) {
				t.Fatalf("agent position: %v, resolution %s", aerr, tc.res)
			}
			// Resolved once.
			if _, err := x.svc.ResolveOwnershipHold(x.ctx, p, x.a.ID, held.ID, "", domain.HoldOurs); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("second resolve: %v", err)
			}
			if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
				t.Fatal(err)
			}
			if closed := slices.Contains(x.b.ClosedPositions, held.ID); closed != tc.closed {
				t.Fatalf("closed %t, want %t", closed, tc.closed)
			}
			v, err := x.svc.OwnershipHolds(x.ctx, p, x.a.ID)
			if err != nil || len(v.Holds) != 1 || v.Open != 0 || !v.CanResolve {
				t.Fatalf("list = %+v %v", v, err)
			}
		})
	}
}

// TestOwnershipHoldsView: anyone with view access lists the holds; only those who may resolve
// see canResolve; a hold of another platform than the account's cannot be resolved.
func TestOwnershipHoldsView(t *testing.T) {
	x := newExecEnv(t)
	h := domain.OwnershipHold{AccountID: x.a.ID, Platform: domain.PlatformTrading212, Ticker: "AAPL_US_EQ", Reason: "test", CreatedAt: x.clock.Now()}
	if err := x.store.OwnershipHolds().Add(x.ctx, h); err != nil {
		t.Fatal(err)
	}
	viewer := x.user(t, "watcher", domain.RoleViewer)
	if err := x.svc.ShareAccount(x.ctx, x.admin, x.a.ID, viewer.Username, domain.AccessView); err != nil {
		t.Fatal(err)
	}
	v, err := x.svc.OwnershipHolds(x.ctx, viewer, x.a.ID)
	if err != nil || len(v.Holds) != 1 || v.Open != 1 || v.CanResolve || v.ResolveBlocked == "" {
		t.Fatalf("viewer = %+v %v", v, err)
	}
	if v, err := x.svc.OwnershipHolds(x.ctx, x.admin, ""); err != nil || !v.CanResolve || v.AccountID != x.a.ID {
		t.Fatalf("owner = %+v %v", v, err)
	}
	if _, err := x.svc.ResolveOwnershipHold(x.ctx, x.admin, x.a.ID, 0, "AAPL_US_EQ", domain.HoldHolder); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a Trading 212 hold on an eToro account: %v", err)
	}
	stranger := x.user(t, "stranger", domain.RoleAdmin)
	if _, err := x.svc.OwnershipHolds(x.ctx, stranger, x.a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	x.store.HoldsErr = errors.New("disk read error")
	if _, err := x.svc.OwnershipHolds(x.ctx, x.admin, x.a.ID); err == nil {
		t.Fatal("unreadable holds listed")
	}
}
