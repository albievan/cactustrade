package domain

import (
	"cmp"
	"slices"
	"time"
)

// What if learning had been in apply mode (goal of 2026-12-06): the account's closed trades
// that learning turned into outcomes, each with what apply mode would have done to it from the
// track records the agent had when the trade was opened (the knowledge version current then),
// against what the trade actually made. It is an estimate of past results, not a forecast:
//   - a skipped trade makes 0 (it would not have been opened);
//   - a shrunk or enlarged trade makes its net × the factor (a trade's result scales with its
//     size; costs that do not scale are not modelled);
//   - a trade apply mode already sized makes what it made;
//   - event-day shrinks (D82) and the playbook cap on an enlargement are not known after the
//     fact, and the trades apply mode would have opened instead of a skipped one are unknown.

// WhatIfTrade is one closed trade for the what-if: its outcome, the track records of the
// knowledge version current when it was opened (nil = none yet, or a reset), and whether apply
// mode already sized it.
type WhatIfTrade struct {
	Outcome TradeOutcome
	Records []TrackRecord
	Applied bool
}

// What apply mode would have done to one trade.
const (
	WhatIfKeep    = "keep"
	WhatIfSkip    = "skip"
	WhatIfShrink  = "shrink"
	WhatIfEnlarge = "enlarge"
	WhatIfApplied = "applied" // apply mode sized it already: its result is the actual one
)

// WhatIfRow is one trade the what-if changes (a skip, shrink or enlargement).
type WhatIfRow struct {
	PositionID int64
	Symbol     string
	Direction  Direction
	ClosedAt   time.Time
	Action     string
	FactorBp   BasisPoints
	Actual     Cents
	WhatIf     Cents
}

// WhatIfApplyResult sums the what-if over an account's trades.
type WhatIfApplyResult struct {
	Trades int
	// Actual is the trades' net as made; WhatIf as apply mode would have made it.
	Actual, WhatIf Cents
	// Counts of trades by what apply mode would have done.
	Kept, Skipped, Shrunk, Enlarged, Applied int
	// From and To are the first and last close among the trades (zero when none).
	From, To time.Time
	// Rows lists the changed trades, newest close first, at most WhatIfMaxRows; Changed
	// counts them all.
	Rows    []WhatIfRow
	Changed int
}

// WhatIfMaxRows bounds the changed trades listed.
const WhatIfMaxRows = 50

// WhatIfApplyMode works out the what-if over trades. A trade counted twice (the same account
// and position id) is counted once.
func WhatIfApplyMode(trades []WhatIfTrade) WhatIfApplyResult {
	var out WhatIfApplyResult
	type pos struct {
		account string
		id      int64
	}
	seen := make(map[pos]bool, len(trades))
	for _, t := range trades {
		o := t.Outcome
		p := pos{o.AccountID, o.PositionID}
		if seen[p] {
			continue
		}
		seen[p] = true
		out.Trades++
		if out.From.IsZero() || o.ClosedAt.Before(out.From) {
			out.From = o.ClosedAt
		}
		if o.ClosedAt.After(out.To) {
			out.To = o.ClosedAt
		}
		out.Actual = Cents(satAddSigned(int64(out.Actual), int64(o.Net)))
		action, factor, net := whatIfTrade(t)
		out.WhatIf = Cents(satAddSigned(int64(out.WhatIf), int64(net)))
		switch action {
		case WhatIfApplied:
			out.Applied++
			continue
		case WhatIfKeep:
			out.Kept++
			continue
		case WhatIfSkip:
			out.Skipped++
		case WhatIfShrink:
			out.Shrunk++
		case WhatIfEnlarge:
			out.Enlarged++
		}
		out.Changed++
		out.Rows = append(out.Rows, WhatIfRow{
			PositionID: o.PositionID, Symbol: o.Symbol, Direction: o.Direction, ClosedAt: o.ClosedAt,
			Action: action, FactorBp: factor, Actual: o.Net, WhatIf: net,
		})
	}
	slices.SortFunc(out.Rows, func(a, b WhatIfRow) int {
		return cmp.Or(b.ClosedAt.Compare(a.ClosedAt), cmp.Compare(b.PositionID, a.PositionID))
	})
	if len(out.Rows) > WhatIfMaxRows {
		out.Rows = out.Rows[:WhatIfMaxRows]
	}
	return out
}

// whatIfTrade is what apply mode would have done to one trade: the action, its factor and the
// trade's net under it.
func whatIfTrade(t WhatIfTrade) (action string, factor BasisPoints, net Cents) {
	o := t.Outcome
	if t.Applied {
		return WhatIfApplied, FullSize, o.Net
	}
	a := LearnDecide(t.Records, o.Refs())
	switch {
	case a.Skip:
		return WhatIfSkip, 0, 0
	case a.FactorBp < FullSize:
		return WhatIfShrink, a.FactorBp, scaleNet(o.Net, a.FactorBp)
	case a.FactorBp > FullSize:
		return WhatIfEnlarge, a.FactorBp, scaleNet(o.Net, a.FactorBp)
	}
	return WhatIfKeep, FullSize, o.Net
}

// scaleNet is net × factorBp (factor clamped to 50–150 %), truncated towards zero.
func scaleNet(net Cents, factorBp BasisPoints) Cents {
	f := min(max(factorBp, LearnMinFactorBp), LearnMaxFactorBp)
	return Cents(mulDivTrunc(int64(net), int64(f), int64(FullSize)))
}

// VersionAt returns the version of vs (any order) current at t: the one with the latest
// CreatedAt not after t (ties: the higher Seq). ok is false when none was created by t.
func VersionAt(vs []KnowledgeVersion, t time.Time) (KnowledgeVersion, bool) {
	var best KnowledgeVersion
	ok := false
	for _, v := range vs {
		if v.CreatedAt.After(t) {
			continue
		}
		if !ok || v.CreatedAt.After(best.CreatedAt) || (v.CreatedAt.Equal(best.CreatedAt) && v.Seq > best.Seq) {
			best, ok = v, true
		}
	}
	return best, ok
}
