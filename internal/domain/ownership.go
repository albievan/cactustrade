package domain

import (
	"fmt"
	"time"
	"unicode/utf8"
)

// Ownership holds (PLAN R97, owner's decision D96, 2026-12-05: "make sure that any trades not
// done by cactusTrader will not be touched or traded or closed"). cactusTrade treats a
// position as its own only when it can prove it (R97-a): on eToro by its own order's
// executions. A position that one of its orders could have opened but that it cannot prove
// is never adopted, closed or changed: it becomes an ownership hold. An open hold stops new
// entries (eToro: the whole account; Trading 212: the ticker) until a person resolves it;
// exits of the positions cactusTrade did prove keep working. Resolved "holder" is permanent:
// cactusTrade never touches that position again. Resolved "ours" makes it cactusTrade's.

// HoldResolution is how a person resolved an ownership hold ("" = not yet).
type HoldResolution string

// Hold resolutions.
const (
	// HoldOpen: not resolved yet; entries wait.
	HoldOpen HoldResolution = ""
	// HoldOurs: a person confirmed cactusTrade opened it: from then on it is managed (and
	// closed) like any position of cactusTrade's.
	HoldOurs HoldResolution = "ours"
	// HoldHolder: the account holder's own (D96): never touched by cactusTrade again
	// (permanent).
	HoldHolder HoldResolution = "holder"
)

// Valid reports whether r is a known resolution (open included).
func (r HoldResolution) Valid() bool { return r == HoldOpen || r == HoldOurs || r == HoldHolder }

// MaxHoldReason bounds a hold's reason (characters).
const MaxHoldReason = 500

// OwnershipHold is a position (eToro) or a ticker (Trading 212) whose ownership cactusTrade
// cannot prove. Its subject is (AccountID, PositionID, Ticker): an eToro hold names the
// position (Ticker ""), a Trading 212 hold the ticker (PositionID 0).
type OwnershipHold struct {
	AccountID string
	Platform  Platform
	// PositionID is eToro's position id (0 on Trading 212).
	PositionID int64
	// Ticker is the Trading 212 instrument ("" on eToro).
	Ticker string
	// Instrument, Direction, Amount and OpenedAt are the eToro position as it was seen
	// (shown to the person who resolves it); zero on Trading 212.
	Instrument InstrumentID
	Direction  Direction
	Amount     Cents
	OpenedAt   time.Time
	// Reason says why ownership cannot be proved (for people).
	Reason    string
	CreatedAt time.Time
	// Resolution, ResolvedBy (a username) and ResolvedAt: empty while open.
	Resolution HoldResolution
	ResolvedBy string
	ResolvedAt time.Time
}

// OnPlatform is the hold's platform ("" reads as eToro).
func (h OwnershipHold) OnPlatform() Platform {
	if h.Platform == "" {
		return PlatformEtoro
	}
	return h.Platform
}

// Open reports whether the hold still waits for a person (and so blocks entries).
func (h OwnershipHold) Open() bool { return h.Resolution == HoldOpen }

// Subject names the hold's position or ticker for people and logs, e.g. "position 123".
func (h OwnershipHold) Subject() string {
	if h.OnPlatform() == PlatformTrading212 {
		return "ticker " + h.Ticker
	}
	return fmt.Sprintf("position %d", h.PositionID)
}

// Validate checks a hold before it is stored.
func (h OwnershipHold) Validate() error {
	switch {
	case h.AccountID == "":
		return Invalid("accountId", "required")
	case h.CreatedAt.IsZero():
		return Invalid("createdAt", "required")
	case h.Reason == "" || utf8.RuneCountInString(h.Reason) > MaxHoldReason:
		return Invalid("reason", fmt.Sprintf("1–%d characters", MaxHoldReason))
	case !h.Resolution.Valid():
		return Invalid("resolution", "open, ours or holder")
	case h.Open() && (h.ResolvedBy != "" || !h.ResolvedAt.IsZero()):
		return Invalid("resolvedBy", "an open hold is not resolved by anyone")
	case !h.Open() && (h.ResolvedBy == "" || h.ResolvedAt.IsZero()):
		return Invalid("resolvedBy", "a resolved hold names who resolved it and when")
	}
	switch h.OnPlatform() {
	case PlatformEtoro:
		switch {
		case h.PositionID <= 0 || h.Instrument <= 0:
			return Invalid("positionId", "an eToro hold names the position and its instrument")
		case h.Ticker != "":
			return Invalid("ticker", "an eToro hold has no ticker")
		case !h.Direction.Valid():
			return Invalid("direction", "long or short")
		}
	case PlatformTrading212:
		switch {
		case h.Ticker == "" || len(h.Ticker) > 64:
			return Invalid("ticker", "a Trading 212 hold names its ticker (1–64 characters)")
		case h.PositionID != 0 || h.Instrument != 0:
			return Invalid("positionId", "a Trading 212 hold names a ticker, not a position")
		}
	default:
		return Invalid("platform", "eToro or Trading 212")
	}
	return nil
}

// Resolve returns the hold resolved as res by the person by at. Only an open hold can be
// resolved (ErrConflict otherwise: "holder" is permanent, and "ours" has made the position
// cactusTrade's); res must be HoldOurs or HoldHolder.
func (h OwnershipHold) Resolve(res HoldResolution, by string, at time.Time) (OwnershipHold, error) {
	switch {
	case res != HoldOurs && res != HoldHolder:
		return h, Invalid("resolution", "ours or holder")
	case by == "" || at.IsZero():
		return h, Invalid("resolvedBy", "required")
	case !h.Open():
		return h, fmt.Errorf("%s is already resolved (%s): %w", h.Subject(), h.Resolution, ErrConflict)
	}
	h.Resolution, h.ResolvedBy, h.ResolvedAt = res, by, at
	return h, nil
}

// OpenHolds counts the holds that are still open.
func OpenHolds(hs []OwnershipHold) int {
	n := 0
	for _, h := range hs {
		if h.Open() {
			n++
		}
	}
	return n
}
