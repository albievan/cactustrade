package domain

import (
	"cmp"
	"slices"
	"time"
)

// What each order invested and the invested amounts per exchange (R88): a view only, nothing
// is decided on them.

// OrderInvested is the amount an order concerns as invested money. An entry that filled
// invested its Amount; a Trading 212 entry that filled in part invested its share of it
// (Amount × Filled / Quantity, rounded down). A close, a sell or a sell stop concerns the
// position its entry opened, so it reads that entry's invested amount (entries: the entries
// by position id, EntriesByPosition). ok is false when nothing was invested: an entry not
// filled, a cancel, or an order whose entry is not in entries.
func OrderInvested(o Order, entries map[int64]Order) (Cents, bool) {
	switch o.Kind {
	case OrderOpen:
		return entryInvested(o)
	case OrderClose, OrderStop:
		if e, ok := entries[o.PositionID]; ok && o.PositionID > 0 {
			return entryInvested(e)
		}
	}
	return 0, false
}

func entryInvested(o Order) (Cents, bool) {
	if o.Kind != OrderOpen || o.Amount <= 0 {
		return 0, false
	}
	switch o.State {
	case OrderFilled:
		return o.Amount, true
	case OrderPartial:
		if o.Quantity > 0 && o.Filled > 0 && o.Filled < o.Quantity {
			v := Cents(mulDiv(int64(o.Amount), int64(o.Filled), int64(o.Quantity)))
			return v, v > 0
		}
		return o.Amount, true
	}
	return 0, false
}

// EntriesByPosition maps the position id of every entry that filled (in full or in part)
// to the entry.
func EntriesByPosition(orders []Order) map[int64]Order {
	out := make(map[int64]Order)
	for _, o := range orders {
		if o.Kind == OrderOpen && o.PositionID > 0 && (o.State == OrderFilled || o.State == OrderPartial) {
			out[o.PositionID] = o
		}
	}
	return out
}

// ExchangeInvested is one exchange's invested amounts: Trades entries filled since the start
// of the risk day and what they invested (Traded), and the account's open positions on the
// exchange now and what was paid for them (Open). Market "" is an exchange not known.
type ExchangeInvested struct {
	Market    Market
	Trades    int
	Traded    Cents
	Positions int
	Open      Cents
}

// InvestedByExchange sums, per exchange, the entries among orders filled (in full or in
// part) at or after since, and the open positions; markets gives each instrument's exchange
// (a missing one is ""). Exchanges with neither are left out; the order is Markets', then
// CryptoMarkets' (the "Crypto" row, R96), then "". Sums saturate at the int64 range.
func InvestedByExchange(orders []Order, since time.Time, positions []Position, markets map[InstrumentID]Market) []ExchangeInvested {
	type sums struct {
		trades, positions int
		traded, open      wide
	}
	by := map[Market]*sums{}
	at := func(m Market) *sums {
		if by[m] == nil {
			by[m] = &sums{}
		}
		return by[m]
	}
	for _, o := range orders {
		v, ok := entryInvested(o)
		if !ok || o.CreatedAt.Before(since) {
			continue
		}
		s := at(markets[o.Instrument])
		s.trades++
		s.traded = s.traded.add(v)
	}
	for _, p := range positions {
		s := at(markets[p.Instrument])
		s.positions++
		s.open = s.open.add(p.Amount)
	}
	out := make([]ExchangeInvested, 0, len(by))
	for m, s := range by {
		out = append(out, ExchangeInvested{Market: m, Trades: s.trades, Traded: s.traded.clamp(), Positions: s.positions, Open: s.open.clamp()})
	}
	rank := func(m Market) int {
		if i := slices.Index(Markets, m); i >= 0 {
			return i
		}
		if i := slices.Index(CryptoMarkets, m); i >= 0 {
			return len(Markets) + i
		}
		return len(Markets) + len(CryptoMarkets)
	}
	slices.SortFunc(out, func(a, b ExchangeInvested) int {
		return cmp.Or(cmp.Compare(rank(a.Market), rank(b.Market)), cmp.Compare(a.Market, b.Market))
	})
	return out
}

// InvestedLookbackDays is how many risk days InvestedDay looks back for entries.
const InvestedLookbackDays = 7

// InvestedDay is the start of the risk day whose entries the invested-by-exchange figures
// show at now: today's when an entry filled today, else the latest risk day with a filled
// entry among orders (so the figures do not empty at the start of a new risk day before it
// trades), else today's.
func InvestedDay(orders []Order, now time.Time) time.Time {
	today := RiskDayStart(now)
	var latest time.Time
	for _, o := range orders {
		if _, ok := entryInvested(o); ok && o.CreatedAt.After(latest) {
			latest = o.CreatedAt
		}
	}
	if latest.IsZero() || !latest.Before(today) {
		return today
	}
	return RiskDayStart(latest)
}
