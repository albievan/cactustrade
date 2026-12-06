package domain

import "time"

// The shares-vs-crypto split of the dashboard (R98): a view only, nothing is decided on it.

// AssetUnknown labels the split row of positions, orders or closed trades whose asset class
// is not one cactusTrade knows (a stored value it cannot read). It is never a class an order
// or a position is given; it only keeps such figures apart instead of counting them as shares.
const AssetUnknown AssetClass = "unknown"

// AssetSplit is one asset class's figures on an account: its agent's state (Agent; "" for
// the unknown row), the open positions now (Positions), what was paid for them (Invested),
// their unrealised P&L as the platform reports it (Unrealised; a position without a P&L adds
// 0 and is counted in PnLUnknown) and what they are worth (Value = Invested + Unrealised); the
// entries filled (in full or in part) since the start of the risk day (Trades) and what they
// invested (Traded). Since is the start of the risk day Trades, Traded and Refused count from.
// Refused is the entries the platform refused since then and RefusedReason the reason it gave
// for the latest of them (owner, 2026-12-06: crypto showed only zeros while eToro refused every
// crypto order). Sums saturate at the int64 range.
type AssetSplit struct {
	Asset      AssetClass
	Agent      AgentState
	Positions  int
	Invested   Cents
	Value      Cents
	Unrealised Cents
	PnLUnknown int
	Trades     int
	Traded     Cents
	Since      time.Time
	Refused    int
	// RefusedReason is the platform's reason for the latest refused entry ("" = none given).
	RefusedReason string
}

// AssetSplitInput is what InvestedByAsset sums. Positions carry their asset class (Asset);
// orders theirs (Order.Asset). Since is the start of the risk day the entries are counted
// from for shares; Today is the start of the current risk day, which crypto counts from, as
// its session runs every day (D88; zero = Since). Shares and Crypto are the two agents' states; WithCrypto is false on a platform
// without crypto (Trading 212), which has no crypto row.
type AssetSplitInput struct {
	Orders     []Order
	Since      time.Time
	Today      time.Time
	Positions  []Position
	Shares     AgentState
	Crypto     AgentState
	WithCrypto bool
}

// splitClass is the row an asset class is counted under: the zero value is a share, a value
// not known is AssetUnknown. Without a crypto row crypto is counted as unknown, so nothing is
// ever hidden or counted as a share.
func splitClass(a AssetClass, withCrypto bool) AssetClass {
	switch {
	case !a.Known():
		return AssetUnknown
	case a.Crypto() && !withCrypto:
		return AssetUnknown
	}
	return a.Norm()
}

// InvestedByAsset splits an account's open positions and the entries filled since in.Since
// by asset class (R98). The rows are shares, then crypto (only
// WithCrypto), then unknown (only when something is counted under it); shares and crypto are
// always there, so the dashboard can show each agent's state with nothing traded. The rows'
// sums are the account's totals: every position and entry is in exactly one row.
func InvestedByAsset(in AssetSplitInput) []AssetSplit {
	type sums struct {
		positions, pnlUnknown, trades, refused int
		invested, unrealised, traded           wide
		used                                   bool
		lastRefused                            time.Time
		refusedReason                          string
	}
	order := []AssetClass{AssetShare}
	if in.WithCrypto {
		order = append(order, AssetCrypto)
	}
	order = append(order, AssetUnknown)
	by := make(map[AssetClass]*sums, len(order))
	for _, a := range order {
		by[a] = &sums{}
	}
	for _, p := range in.Positions {
		s := by[splitClass(p.Asset, in.WithCrypto)]
		s.used = true
		s.positions++
		s.invested = s.invested.add(p.Amount)
		if p.PnLUnknown {
			s.pnlUnknown++
			continue
		}
		s.unrealised = s.unrealised.add(p.UnrealisedPnL)
	}
	since := func(a AssetClass) time.Time {
		if a == AssetCrypto && !in.Today.IsZero() {
			return in.Today
		}
		return in.Since
	}
	for _, o := range in.Orders {
		a := splitClass(o.Asset, in.WithCrypto)
		if o.CreatedAt.Before(since(a)) {
			continue
		}
		s := by[a]
		if o.Kind == OrderOpen && o.State == OrderRejected {
			s.used = true
			s.refused++
			if !o.UpdatedAt.Before(s.lastRefused) {
				s.lastRefused, s.refusedReason = o.UpdatedAt, o.Reason
			}
			continue
		}
		v, ok := entryInvested(o)
		if !ok {
			continue
		}
		s.used = true
		s.trades++
		s.traded = s.traded.add(v)
	}
	out := make([]AssetSplit, 0, len(order))
	for _, a := range order {
		s := by[a]
		if a == AssetUnknown && !s.used {
			continue
		}
		row := AssetSplit{
			Asset: a, Positions: s.positions, Invested: s.invested.clamp(), Unrealised: s.unrealised.clamp(),
			Value: s.invested.addWide(s.unrealised).clamp(), PnLUnknown: s.pnlUnknown,
			Trades: s.trades, Traded: s.traded.clamp(),
			Since: since(a), Refused: s.refused, RefusedReason: s.refusedReason,
		}
		switch a {
		case AssetShare:
			row.Agent = in.Shares
		case AssetCrypto:
			row.Agent = in.Crypto
		}
		out = append(out, row)
	}
	return out
}
