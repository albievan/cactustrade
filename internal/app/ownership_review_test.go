package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// addHold stores a hold of an eToro position, resolved as res (HoldOpen: left open).
func (x *execEnv) addHold(t *testing.T, p domain.Position, res domain.HoldResolution) {
	t.Helper()
	h := domain.OwnershipHold{AccountID: x.a.ID, PositionID: p.ID, Instrument: p.Instrument, Direction: p.Direction(), Reason: "test", CreatedAt: x.clock.Now()}
	if err := x.store.OwnershipHolds().Add(x.ctx, h); err != nil {
		t.Fatal(err)
	}
	if res == domain.HoldOpen {
		return
	}
	done, err := h.Resolve(res, "albie", x.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := x.store.OwnershipHolds().Resolve(x.ctx, done); err != nil {
		t.Fatal(err)
	}
}

// TestCloseWaitsForReproof (review of 97.1–97.5, BLOCKER; the reviewer's probe): after a
// start, before the first reconciliation proved the account's agent positions again, a
// pre-R97 heuristic adoption (an agent position on the holder's hand position, tied to an
// abandoned order of ours) is never closed — not by the kill switch while the portfolio
// cannot be read; a position its own order's stored position id proves is closed at once
// (no broker read needed for the proof).
func TestCloseWaitsForReproof(t *testing.T) {
	x := supEnv(t, agentStart)
	mine := x.openPosition(t, instNYSE, domain.Long)
	abandoned := x.storedOrder(t, openSpec(instLSE), x.clock.Now().Add(-10*time.Minute), domain.OrderAbandoned)
	hand := x.b.HandOpen(instLSE, domain.Long, 40_00)
	legacy := domain.AgentPosition{AccountID: x.a.ID, PositionID: hand.ID, OpenRequestID: abandoned.RequestID, Instrument: instLSE, Direction: domain.Long, OpenedAt: x.clock.Now()}
	if err := x.store.AgentPositions().Add(x.ctx, legacy); err != nil {
		t.Fatal(err)
	}
	x.restart()
	x.b.PortfolioErr = errors.New("eToro portfolio down")
	if _, err := x.svc.Reconcile(x.ctx, x.a.ID); err == nil {
		t.Fatal("reconciled without a portfolio")
	}
	rep, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(x.b.ClosedPositions, hand.ID) {
		t.Fatalf("the holder's position %d was closed before the re-proof: %v", hand.ID, x.b.ClosedPositions)
	}
	if !slices.Contains(x.b.ClosedPositions, mine.PositionID) {
		t.Fatalf("our proved position was not closed: %v (%+v)", x.b.ClosedPositions, rep)
	}
	if !slices.ContainsFunc(rep.Errors, func(e string) bool { return strings.Contains(e, "not proved cactusTrade's yet") }) {
		t.Fatalf("errors = %v", rep.Errors)
	}
	// The portfolio is back: the re-proof releases the legacy adoption to a hold; never closed.
	x.b.PortfolioErr = nil
	_, _ = x.svc.Reconcile(x.ctx, x.a.ID)
	for range 3 {
		x.clock.Advance(SupervisorInterval)
		_, _ = x.svc.Supervise(x.ctx, x.a.ID)
	}
	if slices.Contains(x.b.ClosedPositions, hand.ID) || !slices.ContainsFunc(x.holds(t), func(h domain.OwnershipHold) bool { return h.PositionID == hand.ID && h.Open() }) {
		t.Fatalf("closes %v holds %+v", x.b.ClosedPositions, x.holds(t))
	}
	noViolations(t, x.b)
}

// TestCloseGuardUnreadableHolds (review, minor 1): an unreadable hold store refuses a close
// (after a second read), before any order row.
func TestCloseGuardUnreadableHolds(t *testing.T) {
	x := supEnv(t, agentStart)
	ap := x.openPosition(t, instNYSE, domain.Long)
	x.store.HoldsErr = errors.New("db down")
	if _, err := x.svc.closePosition(x.ctx, x.a, ap, "test", nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("close = %v", err)
	}
	x.store.HoldsErr = nil
	if x.b.Closes != 0 {
		t.Fatalf("closes %d", x.b.Closes)
	}
}

// TestHeldNonConformingBlocksEntries (review, MAJOR): a non-conforming position the holder
// opened keeps blocking entries (OD1) also after its hold was resolved "holder".
func TestHeldNonConformingBlocksEntries(t *testing.T) {
	x := supEnv(t, agentStart)
	p := domain.Position{ID: 7001, Instrument: instNYSE, Long: true, CFD: true, Leverage: 2, Amount: 25_00, OpenRate: 100_000_000, OpenedAt: x.clock.Now()}
	x.b.Positions = append(x.b.Positions, p)
	x.addHold(t, p, domain.HoldHolder)
	r, err := x.svc.Reconcile(x.ctx, x.a.ID)
	if err != nil || r.OK || !strings.Contains(r.Reason, "position 7001") {
		t.Fatalf("reconcile = %+v %v", r, err)
	}
	if x.b.Closes != 0 {
		t.Fatal("the holder's position was closed")
	}
}

// TestSuspectShortsClosedAtClose (D99, owner 2026-12-06): a short under an OPEN ownership hold
// is closed at its short close time (with a danger event), and by the kill switch; never a
// short resolved "holder", never a long under an open hold, never before the flatten time, and
// not by a force close. A crypto kill does not stop it (second review, BLOCKER 1), and a short
// whose session is not known is closed at once like any short (MINOR 1).
func TestSuspectShortsClosedAtClose(t *testing.T) {
	for _, path := range []string{"session", "kill", "force", "crypto-killed", "no-session"} {
		t.Run(path, func(t *testing.T) {
			x := supEnv(t, agentStart)
			inst := instNYSE
			if path == "no-session" {
				inst = 987_654 // an instrument no calendar knows
			}
			suspect := x.handPosition(8001, inst, false, x.clock.Now())
			holders := x.handPosition(8002, instNYSE, false, x.clock.Now())
			long := x.handPosition(8003, instNYSE, true, x.clock.Now())
			x.addHold(t, suspect, domain.HoldOpen)
			x.addHold(t, holders, domain.HoldHolder)
			x.addHold(t, long, domain.HoldOpen)
			if path == "crypto-killed" {
				if _, err := x.svc.KillCrypto(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
					t.Fatal(err)
				}
			}
			x.supervise(t)
			if x.b.Closes != 0 && path != "no-session" {
				t.Fatalf("closed before the flatten time: %v", x.b.ClosedPositions)
			}
			switch path {
			case "session", "crypto-killed":
				x.clock.Advance(time.Date(2026, 11, 23, 20, 55, 0, 0, time.UTC).Sub(x.clock.Now()))
				x.supervise(t)
			case "kill":
				if _, err := x.svc.Kill(x.ctx, x.admin, x.a.ID, "drill"); err != nil {
					t.Fatal(err)
				}
			case "force":
				if _, err := x.svc.ForceClose(x.ctx, x.admin, x.a.ID, adminPassword); err != nil {
					t.Fatal(err)
				}
			}
			want := []int64{suspect.ID}
			if path == "force" {
				want = nil
			}
			if !slices.Equal(x.b.ClosedPositions, want) {
				t.Fatalf("closed %v, want %v", x.b.ClosedPositions, want)
			}
			if got := x.countEvents(t, "position.suspect_short_closed"); got != len(want) {
				t.Fatalf("%d suspect-short events", got)
			}
			// More passes while the close is followed: no second close, and the position (never
			// cactusTrade's) is not recorded or announced as a closed position of its own.
			for range 3 {
				x.clock.Advance(time.Second)
				_, _ = x.svc.Supervise(x.ctx, x.a.ID)
			}
			if len(x.b.ClosedPositions) > len(want) && path != "force" {
				t.Fatalf("closed again: %v", x.b.ClosedPositions)
			}
			if n := x.countEvents(t, "position.closed"); n != 0 {
				t.Fatalf("%d position.closed events for a position that was never cactusTrade's", n)
			}
			noViolations(t, x.b)
		})
	}
}

// TestCloseGuardSuspectShortOnly (D99): the D99 mark lets a close through only for a short
// under an open hold.
func TestCloseGuardSuspectShortOnly(t *testing.T) {
	x := supEnv(t, agentStart)
	open := x.handPosition(8101, instNYSE, false, x.clock.Now())
	holder := x.handPosition(8102, instNYSE, false, x.clock.Now())
	unheld := x.handPosition(8103, instNYSE, false, x.clock.Now())
	x.addHold(t, open, domain.HoldOpen)
	x.addHold(t, holder, domain.HoldHolder)
	for _, c := range []struct {
		p    domain.Position
		d    domain.Direction
		want bool
	}{{open, domain.Short, true}, {open, domain.Long, false}, {holder, domain.Short, false}, {unheld, domain.Short, false}} {
		ap := domain.AgentPosition{AccountID: x.a.ID, PositionID: c.p.ID, Instrument: c.p.Instrument, Direction: c.d}
		err := x.svc.closeGuard(withSuspectShortClose(x.ctx, c.p.ID), x.a, ap)
		if (err == nil) != c.want {
			t.Errorf("position %d %s: %v", c.p.ID, c.d, err)
		}
		if err := x.svc.closeGuard(x.ctx, x.a, ap); c.p.ID != unheld.ID && err == nil {
			t.Errorf("position %d without the mark: closable", c.p.ID)
		}
	}
}

// TestAdoptResolvedAnnouncesOnce (review, minor 2): a position resolved "ours" is adopted and
// announced once; a second pass finds it adopted and says nothing.
func TestAdoptResolvedAnnouncesOnce(t *testing.T) {
	x := supEnv(t, agentStart)
	p := x.handPosition(8201, instNYSE, true, x.clock.Now())
	x.addHold(t, p, domain.HoldOurs)
	h, err := x.store.OwnershipHolds().Get(x.ctx, x.a.ID, p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if pr := x.svc.adoptResolved(x.ctx, x.a, p, h); pr != "" {
			t.Fatal(pr)
		}
	}
	if n := x.countEvents(t, "position.adopted"); n != 1 {
		t.Fatalf("%d adoption events", n)
	}
}
