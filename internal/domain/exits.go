package domain

import (
	"fmt"
	"time"
)

// ExitReason says why a position must be closed now.
type ExitReason string

// Exit reasons, most serious first (a position gets the first that applies).
const (
	ExitNonConforming ExitReason = "non_conforming"  // not real/long/x1 or cfd/short/x1
	ExitNoStop        ExitReason = "no_stop"         // no stop-loss on eToro
	ExitStopWrongSide ExitReason = "stop_wrong_side" // a stop that cannot limit the loss
	ExitNoSession     ExitReason = "no_session"      // unknown market or calendar error
	ExitFlatten       ExitReason = "flatten"         // the session ends soon or is not on
	// ExitKilled: the kill switch is on; every position cactusTrade opened is closed. Set by
	// the supervisor, not by ExitsDue.
	ExitKilled ExitReason = "kill_switch"
	// ExitForceClosed: an admin force-closed the account (R24); every position cactusTrade
	// opened is closed, without the kill switch.
	ExitForceClosed ExitReason = "force_close"
	// ExitRecovered: a long held past a close at a loss (D84) is back to no loss while its
	// market trades.
	ExitRecovered ExitReason = "recovered"
)

// MarketSession is a calendar answer for one instrument's market at the moment of the check.
// The zero value (Known false) stands for an unknown market or a calendar error, and makes
// the position due (fail closed).
type MarketSession struct {
	Known   bool
	Trading bool
	Open    time.Time
	Close   time.Time
}

// Exit is one position that must be closed now, and why.
type Exit struct {
	PositionID int64
	Instrument InstrumentID
	Reason     ExitReason
	Detail     string
}

// minFlatten is the shortest flatten time RiskLimits.Validate accepts; ExitsDue never uses
// less, even with limits that would not validate.
const minFlatten = 5 * time.Minute

// ExitsDue returns the eToro positions that must be closed now. The caller passes only the
// positions cactusTrade opened (OD1: others are never closed by it) and, per instrument, the
// session of that instrument's own market. A position is due when it does not conform, has
// no stop or a stop on the wrong side of its open rate, or has no known session. A short is
// also due when its session is not trading, has not opened yet, or ends within
// FlattenBeforeClose: no short is held overnight.
//
// A long (a real share at leverage 1 with a sound stop) is closed by the session rule only
// when no money is lost (owner's decision D84, 2026-12-05): within FlattenBeforeClose of
// the close it is due when its unrealised P&L is ≥ 0, and otherwise held, with its stop, past
// the close. While its market is shut (closed, not open yet, a holiday) a long is never
// due: no close is sent that the market cannot fill. A long held from an earlier session is
// due as soon as it is back to no loss (P&L ≥ 0) while its market trades (ExitRecovered).
// The kill switch, a force close and the checks above still close every long.
//
// holdLosingLongs is the account's lever (D85): false closes every long like a short (at the
// flatten time whatever its P&L, and while its market is shut), the rule before D84.
func ExitsDue(positions []Position, sessions map[InstrumentID]MarketSession, now time.Time, l RiskLimits, holdLosingLongs bool) []Exit {
	if l.FlattenBeforeClose < minFlatten {
		l.FlattenBeforeClose = DefaultRiskLimits.FlattenBeforeClose
	}
	var out []Exit
	for _, p := range positions {
		if r, why := exitReason(p, sessions[p.Instrument], now, l, holdLosingLongs); r != "" {
			out = append(out, Exit{PositionID: p.ID, Instrument: p.Instrument, Reason: r, Detail: why})
		}
	}
	return out
}

func exitReason(p Position, s MarketSession, now time.Time, l RiskLimits, holdLosingLongs bool) (ExitReason, string) {
	switch {
	case !p.Conforms():
		return ExitNonConforming, fmt.Sprintf("position %d is not a real share long or a CFD short at leverage 1", p.ID)
	case p.StopLossRate <= 0:
		return ExitNoStop, fmt.Sprintf("position %d has no stop-loss", p.ID)
	case p.Long && p.StopLossRate >= p.OpenRate, !p.Long && p.StopLossRate <= p.OpenRate:
		return ExitStopWrongSide, fmt.Sprintf("position %d: stop %s on the wrong side of the open rate %s", p.ID, p.StopLossRate, p.OpenRate)
	case !s.Known:
		return ExitNoSession, fmt.Sprintf("no market session known for instrument %d", p.Instrument)
	case p.Long && holdLosingLongs:
		return longExit(p, s, now, l)
	case !s.Trading || now.Before(s.Open) || FlattenDue(now, s.Close, s.Trading, l):
		return ExitFlatten, fmt.Sprintf("the session ends at %s (flatten %s before)", s.Close.UTC().Format(time.RFC3339), l.FlattenBeforeClose)
	}
	return "", ""
}

// LongSessionExit is the session rule for a long held under D84 on a known session: due at
// the flatten time at no loss, or as recovered when carried and back to no loss in session;
// never at a loss, with an unknown P&L, or while its market is shut. Trading 212 calls it
// directly (its stop is an order, checked apart); eToro through ExitsDue.
func LongSessionExit(p Position, s MarketSession, now time.Time, l RiskLimits) (ExitReason, string) {
	if l.FlattenBeforeClose < minFlatten {
		l.FlattenBeforeClose = DefaultRiskLimits.FlattenBeforeClose
	}
	return longExit(p, s, now, l)
}

// longExit is the session rule for a sound long (D84): see ExitsDue.
func longExit(p Position, s MarketSession, now time.Time, l RiskLimits) (ExitReason, string) {
	inSession := s.Trading && !now.Before(s.Open) && now.Before(s.Close)
	switch {
	case !inSession, p.PnLUnknown, p.UnrealisedPnL < 0:
		return "", "" // held (LongsHeld says why); an unknown P&L is never read as no loss
	case FlattenDue(now, s.Close, s.Trading, l):
		return ExitFlatten, fmt.Sprintf("the session ends at %s (flatten %s before); the long is at no loss (P&L $%s)", s.Close.UTC().Format(time.RFC3339), l.FlattenBeforeClose, p.UnrealisedPnL)
	case Carried(p, s):
		return ExitRecovered, fmt.Sprintf("open since an earlier session, now at no loss as read (P&L $%s)", p.UnrealisedPnL)
	}
	return "", ""
}

// Carried reports whether p was opened before its market's current session opened (held
// past a close, D84).
func Carried(p Position, s MarketSession) bool {
	return !p.OpenedAt.IsZero() && p.OpenedAt.Before(s.Open)
}

// LongHeld is a long the session rule would have closed before D84 that is kept open: at a
// loss at or after its flatten time, or while its market is shut. Why says so for people.
type LongHeld struct {
	PositionID int64
	Instrument InstrumentID
	Why        string
	Asset      AssetClass // the position's asset class (the activity log's crypto filter, R114)
}

// LongsHeld returns the positions ExitsDue keeps open under D84 that the session rule
// would have closed (for the activity log; nothing is decided on it). None when the account's
// lever closes longs at a loss (holdLosingLongs false, D85).
func LongsHeld(positions []Position, sessions map[InstrumentID]MarketSession, now time.Time, l RiskLimits, holdLosingLongs bool) []LongHeld {
	if !holdLosingLongs {
		return nil
	}
	if l.FlattenBeforeClose < minFlatten {
		l.FlattenBeforeClose = DefaultRiskLimits.FlattenBeforeClose
	}
	var out []LongHeld
	for _, p := range positions {
		s := sessions[p.Instrument]
		if !p.Long || !s.Known {
			continue
		}
		if r, _ := exitReason(p, s, now, l, true); r != "" {
			continue
		}
		if why, ok := HeldWhy(p, s, now, l); ok {
			out = append(out, LongHeld{p.ID, p.Instrument, why, p.Asset})
		}
	}
	return out
}

// HeldWhy says why LongSessionExit keeps a long open that the session rule would have closed
// before D84 (at or after its flatten time, or while its market is shut); ok is false when it
// is not such a case. The stop is named when the position carries one (eToro).
func HeldWhy(p Position, s MarketSession, now time.Time, l RiskLimits) (string, bool) {
	if l.FlattenBeforeClose < minFlatten {
		l.FlattenBeforeClose = DefaultRiskLimits.FlattenBeforeClose
	}
	if !p.Long || !s.Known {
		return "", false
	}
	if r, _ := longExit(p, s, now, l); r != "" {
		return "", false
	}
	stop := "its stop"
	if p.StopLossRate > 0 {
		stop = "its stop at " + p.StopLossRate.String()
	}
	inSession := s.Trading && !now.Before(s.Open) && now.Before(s.Close)
	switch {
	case inSession && FlattenDue(now, s.Close, s.Trading, l) && p.PnLUnknown:
		return fmt.Sprintf("no P&L reported at the flatten time: kept open with %s until a read shows it at no loss", stop), true
	case inSession && FlattenDue(now, s.Close, s.Trading, l):
		return fmt.Sprintf("at a loss (P&L %s) at the flatten time: kept open past the close with %s, and closed once it is back to no loss", p.UnrealisedPnL, stop), true
	case !inSession:
		return fmt.Sprintf("its market is shut: kept open with %s until the market trades again", stop), true
	}
	return "", false
}

// SessionExitsDue is ExitsDue for when the portfolio cannot be read: only the locally
// recorded positions are known, without their stops, settlement or P&L, so only the session
// rule applies (no known session, not trading, not open yet, or within FlattenBeforeClose of
// the close). The stop and shape checks wait for the next successful portfolio read; a
// transient read failure therefore never closes a position that is not due by the clock.
// With holdLongs (eToro, D84) a long is left to the next read, which knows its P&L: only an
// unknown session closes it; Trading 212 passes false (its rule is unchanged).
func SessionExitsDue(positions []AgentPosition, sessions map[InstrumentID]MarketSession, now time.Time, l RiskLimits, holdLongs bool) []Exit {
	if l.FlattenBeforeClose < minFlatten {
		l.FlattenBeforeClose = DefaultRiskLimits.FlattenBeforeClose
	}
	var out []Exit
	for _, p := range positions {
		if !p.Open() {
			continue
		}
		s := sessions[p.Instrument]
		switch {
		case !s.Known:
			out = append(out, Exit{PositionID: p.PositionID, Instrument: p.Instrument, Reason: ExitNoSession, Detail: fmt.Sprintf("no market session known for instrument %d", p.Instrument)})
		case holdLongs && p.Direction == Long:
			// D84: the P&L is not known; the next portfolio read decides.
		case !s.Trading || now.Before(s.Open) || FlattenDue(now, s.Close, s.Trading, l):
			out = append(out, Exit{PositionID: p.PositionID, Instrument: p.Instrument, Reason: ExitFlatten, Detail: fmt.Sprintf("the session ends at %s (flatten %s before)", s.Close.UTC().Format(time.RFC3339), l.FlattenBeforeClose)})
		}
	}
	return out
}

// HeldPastClose reports whether a long is open past a close of its market (D84): its market
// is shut now (after the close, before the open, a holiday, or not known), or it was opened
// before the current session opened. A short is never held (it is flattened); the caller
// passes only cactusTrade's own positions.
func HeldPastClose(p Position, s MarketSession, now time.Time) bool {
	if !p.Long {
		return false
	}
	inSession := s.Known && s.Trading && !now.Before(s.Open) && now.Before(s.Close)
	return !inSession || Carried(p, s)
}
