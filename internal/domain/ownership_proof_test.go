package domain

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// Proof-only adoption (R97 97.2, D96). These replace the review-B2 heuristic
// (AdoptUnrecorded), which adopted a position because one of our orders "could explain" it by
// instrument, direction, time and amount: a hand-opened position could be taken for ours.

var (
	proofSent  = t0.Add(-time.Hour)
	proofAfter = proofSent.Add(2 * time.Second)
)

func proofOrder(id string, st OrderState, d Direction, inst InstrumentID, pos int64) Order {
	return Order{RequestID: id, Kind: OrderOpen, State: st, Direction: d, Instrument: inst, Amount: 100, PositionID: pos, SentAt: proofSent, Sends: 1}
}

func proofPos(id int64, inst InstrumentID, long bool, opened time.Time) Position {
	return Position{ID: id, Instrument: inst, Long: long, Amount: 100, OpenedAt: opened}
}

// TestProvenAdoptionsNeedLink: a position is adopted only when its own order's executions
// link it: the position id the order stored from its lookup, or eToro's lookup of that very
// order listing it, with the order's instrument and direction. Time, amount or instrument
// alone never adopt; a held position never; a position two orders claim never.
func TestProvenAdoptionsNeedLink(t *testing.T) {
	tests := []struct {
		name   string
		orders []Order
		pos    []Position
		execs  map[string][]int64
		held   map[int64]bool
		want   map[int64]string // position → order
	}{
		{"stored position id (a fill whose recording failed)", []Order{proofOrder("a", OrderFilled, Short, 1, 11)}, []Position{proofPos(11, 1, false, proofAfter)}, nil, nil, map[int64]string{11: "a"}},
		{"listed by the order's own lookup", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, map[string][]int64{"a": {11}}, nil, map[int64]string{11: "a"}},
		{
			"a second execution of a filled order",
			[]Order{proofOrder("a", OrderCancelled, Long, 1, 11)},
			[]Position{proofPos(11, 1, true, proofAfter), proofPos(12, 1, true, proofAfter)},
			map[string][]int64{"a": {11, 12}},
			nil,
			map[int64]string{11: "a", 12: "a"},
		},
		{"same instrument, direction and time, no link: never (the old heuristic adopted it)", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil},
		{"another order's execution", []Order{proofOrder("a", OrderFilled, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, map[string][]int64{"b": {11}}, nil, nil},
		{"stored id of another position", []Order{proofOrder("a", OrderFilled, Long, 1, 12)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil},
		{"linked but another instrument", []Order{proofOrder("a", OrderFilled, Long, 1, 11)}, []Position{proofPos(11, 2, true, proofAfter)}, nil, nil, nil},
		{"linked but another direction", []Order{proofOrder("a", OrderFilled, Long, 1, 11)}, []Position{proofPos(11, 1, false, proofAfter)}, nil, nil, nil},
		{"linked but held (open or resolved hold)", []Order{proofOrder("a", OrderFilled, Long, 1, 11)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, map[int64]bool{11: true}, nil},
		{"a close order never proves an open", []Order{{RequestID: "c", Kind: OrderClose, State: OrderFilled, Direction: Long, Instrument: 1, PositionID: 11}}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil},
		{"claimed by two orders: never", []Order{proofOrder("a", OrderFilled, Long, 1, 11), proofOrder("b", OrderFilled, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, map[string][]int64{"b": {11}}, nil, nil},
		{"proof needs no time window", []Order{{RequestID: "old", Kind: OrderOpen, State: OrderFilled, Direction: Long, Instrument: 1, PositionID: 11, SentAt: t0.Add(-72 * time.Hour)}}, []Position{proofPos(11, 1, true, t0.Add(-72*time.Hour))}, nil, nil, map[int64]string{11: "old"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ProvenAdoptions(tc.orders, tc.pos, tc.execs, tc.held)
			if len(got) != len(tc.want) {
				t.Fatalf("adopted %+v, want %v", got, tc.want)
			}
			for _, a := range got {
				if tc.want[a.Position.ID] != a.Order.RequestID {
					t.Fatalf("adopted %+v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestUnprovenSuspects: an unrecorded position one of our final opens may have opened (same
// instrument and direction, opened after the send less a minute's skew, within 24 h; filled,
// cancelled or abandoned) but none proves is a suspect; one no order of ours may have opened is
// the holder's (no suspect); one an order still in flight (or whose lookup failed) may yet
// prove waits; held and proven ones are not suspects.
func TestUnprovenSuspects(t *testing.T) {
	tests := []struct {
		name     string
		orders   []Order
		pos      []Position
		proven   []Adoption
		held     map[int64]bool
		deferred map[string]bool
		want     map[int64][]string
	}{
		{"abandoned order eToro may hold (U2)", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"filled order, another position in the instrument", []Order{proofOrder("a", OrderFilled, Short, 1, 12)}, []Position{proofPos(11, 1, false, proofAfter)}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"cancelled order", []Order{proofOrder("a", OrderCancelled, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"more than the order's amount is still a suspect", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{{ID: 11, Instrument: 1, Long: true, Amount: 10_000, OpenedAt: proofAfter}}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"unknown open time is a suspect", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, time.Time{})}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"opened within the clock skew before the send", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofSent.Add(-30*time.Second))}, nil, nil, nil, map[int64][]string{11: {"a"}}},
		{"opened well before the send: the holder's", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofSent.Add(-2*time.Minute))}, nil, nil, nil, nil},
		{"other instrument: the holder's", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 2, true, proofAfter)}, nil, nil, nil, nil},
		{"other direction: the holder's", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, false, proofAfter)}, nil, nil, nil, nil},
		{
			"sent over 24 h ago: the holder's",
			[]Order{{RequestID: "a", Kind: OrderOpen, State: OrderAbandoned, Direction: Long, Instrument: 1, SentAt: t0.Add(-25 * time.Hour)}},
			[]Position{proofPos(11, 1, true, t0.Add(-24*time.Hour))},
			nil, nil, nil, nil,
		},
		{"never sent", []Order{{RequestID: "a", Kind: OrderOpen, State: OrderAbandoned, Direction: Long, Instrument: 1}}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, nil},
		{"rejected, or a close: never", []Order{
			proofOrder("r", OrderRejected, Long, 1, 0),
			{RequestID: "c", Kind: OrderClose, State: OrderFilled, Direction: Long, Instrument: 1, SentAt: proofSent},
		}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, nil},
		{"an order in flight may still prove it: wait", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0), proofOrder("p", OrderPending, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, nil},
		{"a failed proof lookup: wait", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, map[string]bool{"a": true}, nil},
		{"held already", []Order{proofOrder("a", OrderAbandoned, Long, 1, 0)}, []Position{proofPos(11, 1, true, proofAfter)}, nil, map[int64]bool{11: true}, nil, nil},
		{"proven", []Order{proofOrder("a", OrderFilled, Long, 1, 11)}, []Position{proofPos(11, 1, true, proofAfter)}, []Adoption{{Position: proofPos(11, 1, true, proofAfter), Order: proofOrder("a", OrderFilled, Long, 1, 11)}}, nil, nil, nil},
		{"every order that may have opened it, latest first", []Order{
			proofOrder("old", OrderAbandoned, Long, 1, 0),
			{RequestID: "new", Kind: OrderOpen, State: OrderFilled, Direction: Long, Instrument: 1, SentAt: proofAfter.Add(-time.Second), Sends: 1},
		}, []Position{proofPos(11, 1, true, proofAfter)}, nil, nil, nil, map[int64][]string{11: {"new", "old"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := UnprovenSuspects(tc.orders, tc.pos, tc.proven, tc.held, tc.deferred, t0)
			if len(got) != len(tc.want) {
				t.Fatalf("suspects %+v, want %v", got, tc.want)
			}
			for _, s := range got {
				if !slices.Equal(tc.want[s.Position.ID], s.Orders) {
					t.Fatalf("suspects %+v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestProofLookups: the final opens worth a proof lookup are those that may have opened an
// unrecorded, unheld position their stored id does not already prove, latest send first.
func TestProofLookups(t *testing.T) {
	newer := proofOrder("new", OrderAbandoned, Long, 1, 0)
	newer.SentAt = proofSent.Add(time.Second)
	orders := []Order{
		proofOrder("a", OrderAbandoned, Long, 1, 0),
		newer,
		proofOrder("stored", OrderFilled, Short, 2, 21), // proves 21 by its stored id: no lookup for it
		proofOrder("pending", OrderPending, Long, 1, 0), // in flight: its own lookups decide
		proofOrder("other", OrderFilled, Long, 3, 0),    // nothing unrecorded in instrument 3
		proofOrder("held", OrderCancelled, Short, 4, 0), // its only candidate is held
	}
	pos := []Position{proofPos(11, 1, true, proofAfter), proofPos(21, 2, false, proofAfter), proofPos(41, 4, false, proofAfter)}
	got := ProofLookups(orders, pos, map[int64]bool{41: true}, t0)
	var ids []string
	for _, o := range got {
		ids = append(ids, o.RequestID)
	}
	if !slices.Equal(ids, []string{"new", "a"}) {
		t.Fatalf("lookups = %v", ids)
	}
}

// TestAdoptionNeverWithoutProof (property, R97-a): for random orders, unrecorded positions,
// lookup answers and holds, every adoption is linked by its own order (stored id or that
// order's lookup), with the order's instrument and direction, never of a held position, at
// most once per position; no position is both adopted and a suspect; every suspect is
// unrecorded, unheld, unproven and may have been opened by one of the orders it names; and no
// position no order may have opened is ever a suspect or adopted without a link.
func TestAdoptionNeverWithoutProof(t *testing.T) {
	r := rand.New(rand.NewPCG(97, 2))
	states := OrderStates
	for range 3000 {
		var orders []Order
		for i := range r.IntN(5) {
			o := Order{
				RequestID: string(rune('a' + i)), Kind: OrderOpen, State: states[r.IntN(len(states))],
				Direction: []Direction{Long, Short}[r.IntN(2)], Instrument: InstrumentID(1 + r.IntN(3)),
			}
			if r.IntN(5) > 0 {
				o.SentAt = t0.Add(-time.Duration(r.IntN(30)) * time.Hour)
			}
			if r.IntN(3) == 0 {
				o.PositionID = int64(10 + r.IntN(6))
			}
			if r.IntN(8) == 0 {
				o.Kind = OrderClose
			}
			orders = append(orders, o)
		}
		var pos []Position
		for id := range r.IntN(6) {
			pos = append(pos, Position{
				ID: int64(10 + id), Instrument: InstrumentID(1 + r.IntN(3)), Long: r.IntN(2) == 0,
				OpenedAt: t0.Add(-time.Duration(r.IntN(30*60)) * time.Minute),
			})
		}
		execs := map[string][]int64{}
		for _, o := range orders {
			for range r.IntN(3) {
				execs[o.RequestID] = append(execs[o.RequestID], int64(10+r.IntN(6)))
			}
		}
		held, deferred := map[int64]bool{}, map[string]bool{}
		for _, p := range pos {
			held[p.ID] = r.IntN(5) == 0
		}
		for _, o := range orders {
			deferred[o.RequestID] = r.IntN(6) == 0
		}
		adopted := ProvenAdoptions(orders, pos, execs, held)
		suspects := UnprovenSuspects(orders, pos, adopted, held, deferred, t0)
		seen := map[int64]bool{}
		for _, a := range adopted {
			o, p := a.Order, a.Position
			linked := (o.PositionID > 0 && o.PositionID == p.ID) || slices.Contains(execs[o.RequestID], p.ID)
			if !linked || o.Kind != OrderOpen || o.Instrument != p.Instrument || o.Direction != p.Direction() || held[p.ID] || seen[p.ID] {
				t.Fatalf("adoption without proof: %+v\norders %+v\nexecs %v held %v", a, orders, execs, held)
			}
			seen[p.ID] = true
		}
		for _, s := range suspects {
			p := s.Position
			if seen[p.ID] || held[p.ID] || len(s.Orders) == 0 {
				t.Fatalf("bad suspect %+v (adopted %v held %v)", s, seen, held)
			}
			for _, id := range s.Orders {
				i := slices.IndexFunc(orders, func(o Order) bool { return o.RequestID == id })
				if i < 0 || !mayHaveOpened(orders[i], p, t0) || !orders[i].State.Final() || deferred[id] {
					t.Fatalf("suspect %+v names order %s that may not have opened it\norders %+v", s, id, orders)
				}
			}
		}
	}
}
