package domain

import "time"

// AgentPosition is a position cactusTrade opened, recorded when the fill is seen. Only these
// are ever closed by cactusTrade (OD1); a position eToro reports that is not here is left
// alone.
type AgentPosition struct {
	AccountID     string
	PositionID    int64 // eToro's positionId
	OpenRequestID string
	Instrument    InstrumentID
	Direction     Direction
	// Asset is the position's asset class, stored before the open is sent (the zero value
	// reads as a share): the crypto agent closes only crypto, the share agent only shares.
	Asset    AssetClass
	OpenedAt time.Time
	// ClosedAt is zero while the position is open.
	ClosedAt time.Time
	// CloseRequestID is the close order sent for it ("" = none yet).
	CloseRequestID string
	// Ticker and Quantity: a Trading 212 position's instrument and the share quantity
	// cactusTrade bought (only that is ever sold, D44). "" and 0 on eToro. A Trading 212
	// position has no position id of its own: PositionID is the buy order's id.
	Ticker   string
	Quantity Micros
	// Sold is how much of Quantity cactusTrade's own stops and sales of this Trading 212
	// position have sold so far: the sum of their Order.Filled, read by the repository, never
	// written on the position (each fill is stored with its order in one write, so a crash
	// cannot lose it). 0 on eToro.
	Sold Micros
}

// Open reports whether the position is still open as far as cactusTrade knows.
func (p AgentPosition) Open() bool { return p.ClosedAt.IsZero() }

// Unsold is what cactusTrade bought of a Trading 212 position and has not sold yet (never
// below 0): the most any later stop or sale of it may sell (D44: only what cactusTrade bought
// is ever sold, never the owner's own shares in the same ticker).
func (p AgentPosition) Unsold() Micros { return max(p.Quantity-p.Sold, 0) }

// AccountRiskState is an account's persisted risk state. Reserved amounts in State are not
// stored: they come from the account's own orders (Reservations).
type AccountRiskState struct {
	AccountID  string
	State      RiskState
	KillReason string
	// KillDetail is the kill's explanation in plain English with the figures it saw (R102);
	// empty for a manual kill or one from before R102.
	KillDetail string
	KilledAt   time.Time // zero unless killed
	// HighWaterAt is when the high-water mark was last raised, HighWaterCash and
	// HighWaterPending what the account value held then in cash and in pending orders (the
	// open positions are the rest). Zero when unknown (R102). Facts for a drawdown kill.
	HighWaterAt      time.Time
	HighWaterCash    Cents
	HighWaterPending Cents
	UpdatedAt        time.Time
	// Version is the stored version this state was read at (0 = never stored). A write with
	// a stale version fails with ErrConflict, so a kill is never overwritten by an older read.
	Version int64
}

// HighSplit is what the account value at the high-water mark was made of (valid only when
// HighWaterAt is set).
func (s AccountRiskState) HighSplit(pendingCounted bool) EquitySplit {
	return SplitOf(s.State.HighWaterMark, s.HighWaterCash, s.HighWaterPending, pendingCounted)
}

// MarkHighWater records when the high-water mark was raised to equity and what it held.
func (s *AccountRiskState) MarkHighWater(at time.Time, split EquitySplit) {
	s.HighWaterAt, s.HighWaterCash, s.HighWaterPending = at.UTC(), split.Cash, split.Pending
}

// InstrumentBlock keeps the agent from entering an instrument on one account (e.g. after a
// fill that did not conform), until an operator lifts it.
type InstrumentBlock struct {
	AccountID  string
	Instrument InstrumentID
	Reason     string
	At         time.Time
}

// AgentLease is the single-writer lock of one account (D22): only the holder may send orders
// until ExpiresAt.
type AgentLease struct {
	AccountID string
	Holder    string
	ExpiresAt time.Time
}

// LeaseTTL is how long a lease lasts without renewal (D22).
const LeaseTTL = 30 * time.Second
