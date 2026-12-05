package domain

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"
)

// Learning after the close (PLAN R85, decisions D76–D83). After the markets an account trades
// have closed, cactusTrade turns each of its own closed trades into a TradeOutcome (the trade
// joined with the decision that opened it), folds the outcomes into track records per scope
// and stores them as a knowledge version. At decision time a record can rank a candidate,
// skip it or scale its size by a factor from 50 % to 150 % — only in apply mode (D76), and
// only before the reviewer and AssessEntry, which are unchanged (D77): learning can never pass
// a §2 limit. A track record describes past trades only; it says nothing about future results.
// Everything here is integer arithmetic: R-multiples and scores are basis points of R.

// Learning parameters (D79: constants shown in the UI, never settings).
const (
	// LearnPriorK is the prior strength: a record's score is its R sum over N + K trades
	// (prior 0), so a short record stays close to 0.
	LearnPriorK = 20
	// LearnMinSample is the fewest closed trades before a record may skip or shrink.
	LearnMinSample = 10
	// LearnMinSampleEnlarge is the fewest closed trades before a record may enlarge (D77).
	LearnMinSampleEnlarge = 30
	// LearnSkipBelowBp: a record with at least LearnMinSample trades and a score below this
	// (−0.25 R) skips the candidate.
	LearnSkipBelowBp BasisPoints = -2_500
	// LearnEnlargeFromBp: the least score that may enlarge (+0.25 R, with
	// LearnMinSampleEnlarge).
	LearnEnlargeFromBp BasisPoints = 2_500
	// LearnEnlargeFullBp: the score at which an enlargement reaches LearnMaxFactorBp (1 R).
	LearnEnlargeFullBp BasisPoints = 10_000
	// LearnMinFactorBp and LearnMaxFactorBp bound every size factor (50 % to 150 %, D77).
	LearnMinFactorBp BasisPoints = 5_000
	LearnMaxFactorBp BasisPoints = 15_000
	// LearnShrinkPerBp is how much the factor drops per basis point of negative score: a
	// score of LearnSkipBelowBp (the last one not skipped) shrinks to LearnMinFactorBp.
	LearnShrinkPerBp BasisPoints = (FullSize - LearnMinFactorBp) / -LearnSkipBelowBp
	// LearnEnlargeRampBp is the score above LearnEnlargeFromBp at which an enlargement
	// reaches LearnMaxFactorBp; it grows linearly in between.
	LearnEnlargeRampBp BasisPoints = LearnEnlargeFullBp - LearnEnlargeFromBp
)

// Event-day factors (D82): shrink only, never below LearnMinFactorBp, never above FullSize.
const (
	// EventReleaseFactorBp applies on a day with a market-wide release (FOMC, CPI, jobs).
	EventReleaseFactorBp BasisPoints = 7_500
	// EventFilingFactorBp applies when the share's company filed an 8-K today.
	EventFilingFactorBp BasisPoints = 5_000
)

// Bounds of a stored R-multiple. A tiny risk to the stop would give a huge multiple that
// swamps a record; gains are capped low (+10 R) and losses far lower (−100 R), so the cap
// can never make a record look better than its losses.
const (
	OutcomeMaxRbp BasisPoints = 100_000
	OutcomeMinRbp BasisPoints = -1_000_000
	// OutcomeMaxSlippageBp bounds the stored slippage either way (±100 %).
	OutcomeMaxSlippageBp BasisPoints = 10_000
)

// LearnMode is how an account uses what it learnt (D76).
type LearnMode string

// Learning modes. Observe (the default) learns and shows what learning would have done in
// the decision trace without changing an order; apply lets it rank, skip and scale.
const (
	LearnOff     LearnMode = "off"
	LearnObserve LearnMode = "observe"
	LearnApply   LearnMode = "apply"
)

// DefaultLearnMode is the mode of an account nobody has set (D76: observe first).
const DefaultLearnMode = LearnObserve

// Valid reports whether m is off, observe or apply.
func (m LearnMode) Valid() bool { return m == LearnOff || m == LearnObserve || m == LearnApply }

// Applies reports whether learning may change an order (apply mode only).
func (m LearnMode) Applies() bool { return m == LearnApply }

// Learns reports whether the account learns after the close (observe and apply).
func (m LearnMode) Learns() bool { return m == LearnObserve || m == LearnApply }

// ParseLearnMode reads a mode; "" is the default.
func ParseLearnMode(s string) (LearnMode, error) {
	if s == "" {
		return DefaultLearnMode, nil
	}
	if m := LearnMode(s); m.Valid() {
		return m, nil
	}
	return "", Invalid("mode", "off, observe or apply")
}

// KnowledgeSettings is an account's learning setting (D76). An account with none stored has
// DefaultLearnMode.
type KnowledgeSettings struct {
	AccountID string
	Mode      LearnMode
	UpdatedAt time.Time
	UpdatedBy string // the user's id ("" = never set)
}

// Validate checks settings before they are stored.
func (s KnowledgeSettings) Validate() error {
	switch {
	case s.AccountID == "":
		return Invalid("accountId", "is required")
	case !s.Mode.Valid():
		return Invalid("mode", "off, observe or apply")
	case s.UpdatedAt.IsZero():
		return Invalid("updatedAt", "is required")
	}
	return nil
}

// OutcomeSkip says why a closed trade gives no outcome ("" = it gives one).
type OutcomeSkip string

// Reasons a closed trade is not learnt from.
const (
	SkipNotOurs          OutcomeSkip = "not_ours"          // cactusTrade did not open it
	SkipNoDecision       OutcomeSkip = "no_decision"       // no logged decision for its request id
	SkipDecisionMismatch OutcomeSkip = "decision_mismatch" // the decision is for another account, request, share or direction
	SkipNoOpenRate       OutcomeSkip = "no_open_rate"      // eToro reported no open rate
	SkipNoStop           OutcomeSkip = "no_stop"           // the decision logged no stop
	SkipStopWrongSide    OutcomeSkip = "stop_wrong_side"   // the stop is not below a long's (above a short's) open rate
	SkipNoInvestment     OutcomeSkip = "no_investment"     // eToro reported no amount invested
	SkipZeroRisk         OutcomeSkip = "zero_risk"         // the risk to the stop rounds to 0 cents
	SkipNoCloseTime      OutcomeSkip = "no_close_time"     // the trade has no close time
	SkipInvalidDirection OutcomeSkip = "invalid_direction" // the decision's direction is neither long nor short
	SkipNoPositionID     OutcomeSkip = "no_position_id"    // the trade has no position id
	SkipCrypto           OutcomeSkip = "crypto"            // a crypto trade: learning is off for crypto (R96)
)

// TradeOutcome is one of cactusTrade's closed trades joined with the decision that opened it:
// what was planned (entry, stop, playbook, regime, verdict) and what happened (open and close
// rates, hold, net). Money in minor units of the account currency (USD cents on eToro, e.g.
// pence on a GBP Trading 212 practice account, T212TradeFrom), rates in the instrument's quote
// currency (micros); the R-multiple is currency-free.
type TradeOutcome struct {
	AccountID     string
	PositionID    int64
	OpenRequestID string
	DecisionID    string
	Instrument    InstrumentID
	Symbol        string
	Market        Market // "" when unknown
	Direction     Direction
	Playbook      string
	Regime        Regime // the most probable regime the decision logged ("" = none)
	Verdict       VerdictKind
	// Entry and Stop are the decision's logged entry and stop; Open and Close the broker's rates.
	Entry, Stop, Open, Close Micros
	OpenedAt, ClosedAt       time.Time
	HoldSeconds              int64
	// Net is the broker's net profit (eToro's; on Trading 212 the sales' proceeds − the buy's
	// cost, T212TradeFrom), Invested the amount invested, Risk the loss at the stop:
	// Invested × |Open − Stop| / Open (rounded down, > 0).
	Net, Invested, Risk Cents
	// Rbp is the R-multiple Net ÷ Risk in basis points (10 000 = 1 R), truncated towards
	// zero and bounded by OutcomeMinRbp and OutcomeMaxRbp.
	Rbp BasisPoints
	// SlippageBp is how far the open rate was from the logged entry, against the trade
	// (positive = worse: a long opened higher, a short lower); 0 when no entry was logged.
	SlippageBp BasisPoints
	LearnedAt  time.Time
}

// Validate checks an outcome before it is stored.
func (o TradeOutcome) Validate() error {
	switch {
	case o.AccountID == "":
		return Invalid("accountId", "is required")
	case o.PositionID <= 0:
		return Invalid("positionId", "must be positive")
	case !o.Direction.Valid():
		return Invalid("direction", "long or short")
	case o.ClosedAt.IsZero():
		return Invalid("closedAt", "is required")
	case o.Risk <= 0:
		return Invalid("risk", "must be positive")
	case o.Rbp < OutcomeMinRbp || o.Rbp > OutcomeMaxRbp:
		return Invalid("rBp", "out of range")
	}
	return nil
}

// Win reports whether the trade made money (a net profit above 0).
func (o TradeOutcome) Win() bool { return o.Net > 0 }

// LoggedRegime is the most probable regime of a decision's probabilities (ties: the first
// name in order; "" when none is above 0). The probabilities are only compared, never used
// in money arithmetic.
func LoggedRegime(probs map[Regime]float64) Regime {
	keys := make([]Regime, 0, len(probs))
	for k, v := range probs {
		if v > 0 && !math.IsInf(v, 0) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var best Regime
	for _, k := range keys {
		if best == "" || probs[k] > probs[best] {
			best = k
		}
	}
	return best
}

// OutcomeFrom joins a closed trade with the decision that opened it (d.ID "" = none found,
// joined on the trade's open request id = the decision's order request id) and the market
// of its instrument. It returns the outcome, or why the trade is not learnt from.
func OutcomeFrom(t Trade, d Decision, m Market) (TradeOutcome, OutcomeSkip) {
	switch {
	case t.PositionID <= 0:
		return TradeOutcome{}, SkipNoPositionID
	case !t.Ours || t.OpenRequestID == "":
		return TradeOutcome{}, SkipNotOurs
	case t.ClosedAt.IsZero():
		return TradeOutcome{}, SkipNoCloseTime
	case d.ID == "":
		return TradeOutcome{}, SkipNoDecision
	case !d.Signal.Direction.Valid():
		return TradeOutcome{}, SkipInvalidDirection
	case d.AccountID != t.AccountID || d.OrderRequestID != t.OpenRequestID ||
		d.Signal.Instrument != t.Instrument || d.Signal.Direction != t.Direction():
		return TradeOutcome{}, SkipDecisionMismatch
	case t.OpenRate <= 0:
		return TradeOutcome{}, SkipNoOpenRate
	case d.Signal.StopLoss <= 0:
		return TradeOutcome{}, SkipNoStop
	case t.Long && d.Signal.StopLoss >= t.OpenRate, !t.Long && d.Signal.StopLoss <= t.OpenRate:
		return TradeOutcome{}, SkipStopWrongSide
	case t.Investment <= 0:
		return TradeOutcome{}, SkipNoInvestment
	}
	dist := int64(t.OpenRate - d.Signal.StopLoss)
	if dist < 0 {
		dist = -dist
	}
	// Invested × |open − stop| / open is the loss at the stop in the account currency for
	// an unleveraged position (Units × |open − stop| converted), whatever the quote currency.
	risk := Cents(mulDivTrunc(int64(t.Investment), dist, int64(t.OpenRate)))
	if risk <= 0 {
		return TradeOutcome{}, SkipZeroRisk
	}
	rbp := BasisPoints(mulDivTrunc(int64(t.NetProfit), int64(FullSize), int64(risk)))
	o := TradeOutcome{
		AccountID: t.AccountID, PositionID: t.PositionID, OpenRequestID: t.OpenRequestID, DecisionID: d.ID,
		Instrument: t.Instrument, Symbol: d.Signal.Symbol, Market: m, Direction: t.Direction(),
		Playbook: d.Signal.Playbook, Regime: LoggedRegime(d.Signal.RegimeProbs), Verdict: d.Verdict.Kind,
		Entry: d.Signal.Entry, Stop: d.Signal.StopLoss, Open: t.OpenRate, Close: t.CloseRate,
		OpenedAt: t.OpenedAt, ClosedAt: t.ClosedAt,
		Net: t.NetProfit, Invested: t.Investment, Risk: risk,
		Rbp: min(max(rbp, OutcomeMinRbp), OutcomeMaxRbp),
	}
	if !t.OpenedAt.IsZero() && t.ClosedAt.After(t.OpenedAt) {
		o.HoldSeconds = int64(t.ClosedAt.Sub(t.OpenedAt) / time.Second)
	}
	if e := int64(d.Signal.Entry); e > 0 {
		diff := int64(t.OpenRate) - e
		if !t.Long {
			diff = -diff
		}
		s := BasisPoints(mulDivTrunc(diff, int64(FullSize), e))
		o.SlippageBp = min(max(s, -OutcomeMaxSlippageBp), OutcomeMaxSlippageBp)
	}
	return o, ""
}

// RecordScope is what a track record groups trades by (D79).
type RecordScope string

// Record scopes.
const (
	ScopeInstrument      RecordScope = "instrument"       // key: the instrument id
	ScopePlaybookRegime  RecordScope = "playbook_regime"  // key: playbook/regime
	ScopeDirectionMarket RecordScope = "direction_market" // key: direction/market
)

// RecordScopes lists every scope in order.
var RecordScopes = []RecordScope{ScopeInstrument, ScopePlaybookRegime, ScopeDirectionMarket}

// Valid reports whether s is a known scope.
func (s RecordScope) Valid() bool { return slices.Contains(RecordScopes, s) }

// RecordRef names one track record: a scope and a key within it.
type RecordRef struct {
	Scope RecordScope
	Key   string
}

// LearnRefs names the records a candidate (or an outcome) belongs to: one per scope, a scope
// left out when a part of its key is unknown (no playbook or regime, no market).
func LearnRefs(inst InstrumentID, playbook string, regime Regime, d Direction, m Market) []RecordRef {
	var out []RecordRef
	if inst > 0 {
		out = append(out, RecordRef{ScopeInstrument, strconv.FormatInt(int64(inst), 10)})
	}
	if playbook != "" && regime != "" {
		out = append(out, RecordRef{ScopePlaybookRegime, playbook + "/" + string(regime)})
	}
	if d.Valid() && m != "" {
		out = append(out, RecordRef{ScopeDirectionMarket, string(d) + "/" + string(m)})
	}
	return out
}

// Refs names the records the outcome counts in.
func (o TradeOutcome) Refs() []RecordRef {
	return LearnRefs(o.Instrument, o.Playbook, o.Regime, o.Direction, o.Market)
}

// MaxRecordKey bounds a record's key (the database column).
const MaxRecordKey = 128

// TrackRecord sums the outcomes of one scope and key: N closed trades, Wins of them with a
// net profit, the sum of their R-multiples (bp) and of their net (cents). Sums saturate.
type TrackRecord struct {
	Scope  RecordScope
	Key    string
	N      int64
	Wins   int64
	SumRbp int64
	SumNet Cents
}

// Ref names the record.
func (r TrackRecord) Ref() RecordRef { return RecordRef{r.Scope, r.Key} }

// Validate checks a record before it is stored.
func (r TrackRecord) Validate() error {
	switch {
	case !r.Scope.Valid():
		return Invalid("scope", "unknown scope "+string(r.Scope))
	case r.Key == "" || len(r.Key) > MaxRecordKey:
		return Invalid("key", "1 to 128 bytes")
	case r.N < 0 || r.Wins < 0 || r.Wins > r.N:
		return Invalid("n", "0 ≤ wins ≤ n")
	}
	return nil
}

// Score is the record's shrunk mean R-multiple in basis points: SumRbp / (N + K) with prior
// 0 (D79), truncated towards zero. A record with no trades (or a nonsensical negative count)
// scores 0.
func (r TrackRecord) Score() BasisPoints {
	if r.N <= 0 {
		return 0
	}
	return BasisPoints(r.SumRbp / (r.N + LearnPriorK))
}

// satAddSigned adds two int64 values, saturating at the int64 range.
func satAddSigned(a, b int64) int64 {
	switch {
	case b > 0 && a > math.MaxInt64-b:
		return math.MaxInt64
	case b < 0 && a < math.MinInt64-b:
		return math.MinInt64
	}
	return a + b
}

// Add counts one outcome into the record.
func (r TrackRecord) Add(o TradeOutcome) TrackRecord {
	r.N = satAddSigned(r.N, 1)
	if o.Win() {
		r.Wins = satAddSigned(r.Wins, 1)
	}
	r.SumRbp = satAddSigned(r.SumRbp, int64(o.Rbp))
	r.SumNet = Cents(satAddSigned(int64(r.SumNet), int64(o.Net)))
	return r
}

// Fold adds outcomes to the records prev (nil = start afresh) and returns every record,
// sorted by scope and key. An outcome is counted once per account and position id, however
// often it appears; prev is not changed.
func Fold(prev []TrackRecord, outcomes []TradeOutcome) []TrackRecord {
	recs := make(map[RecordRef]TrackRecord, len(prev))
	for _, r := range prev {
		recs[r.Ref()] = r
	}
	type pos struct {
		account string
		id      int64
	}
	seen := make(map[pos]bool, len(outcomes))
	for _, o := range outcomes {
		p := pos{o.AccountID, o.PositionID}
		if seen[p] {
			continue
		}
		seen[p] = true
		for _, ref := range o.Refs() {
			if len(ref.Key) > MaxRecordKey {
				continue
			}
			r := recs[ref]
			r.Scope, r.Key = ref.Scope, ref.Key
			recs[ref] = r.Add(o)
		}
	}
	out := make([]TrackRecord, 0, len(recs))
	for _, r := range recs {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b TrackRecord) int { return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Key, b.Key)) })
	return out
}

// LearnAction is what a track record (or several) would do to a candidate: skip it, or scale
// its size by FactorBp (always within LearnMinFactorBp..LearnMaxFactorBp; FullSize = no
// change). Score ranks candidates (higher first). In observe mode it is only shown.
type LearnAction struct {
	Skip     bool
	FactorBp BasisPoints
	Score    BasisPoints
	// Sample is the record's trade count (for several records: the largest).
	Sample int64
}

// NeutralAction changes nothing.
var NeutralAction = LearnAction{FactorBp: FullSize}

// RecordAction is what one record would do (D77, D79):
//   - fewer than LearnMinSample trades: nothing (factor 100 %);
//   - a score below LearnSkipBelowBp: skip (the factor is then LearnMinFactorBp, so a caller
//     that ignored the skip would still shrink);
//   - a score from LearnSkipBelowBp to below 0: shrink linearly to LearnMinFactorBp;
//   - at least LearnMinSampleEnlarge trades and a score ≥ LearnEnlargeFromBp: enlarge
//     linearly, reaching LearnMaxFactorBp LearnEnlargeRampBp above the threshold;
//   - otherwise nothing.
func RecordAction(r TrackRecord) LearnAction {
	a := LearnAction{FactorBp: FullSize, Score: r.Score(), Sample: max(r.N, 0)}
	switch {
	case r.N < LearnMinSample:
	case a.Score < LearnSkipBelowBp:
		a.Skip, a.FactorBp = true, LearnMinFactorBp
	case a.Score < 0:
		a.FactorBp = max(FullSize+a.Score*LearnShrinkPerBp, LearnMinFactorBp)
	case r.N >= LearnMinSampleEnlarge && a.Score >= LearnEnlargeFromBp:
		over := min(a.Score-LearnEnlargeFromBp, LearnEnlargeRampBp)
		a.FactorBp = min(FullSize+BasisPoints(mulDivTrunc(int64(over), int64(LearnMaxFactorBp-FullSize), int64(LearnEnlargeRampBp))), LearnMaxFactorBp)
	}
	return a
}

// CombineActions joins the actions of a candidate's records, conservatively: it skips when
// any skips; when any shrinks the factor is the smallest; it enlarges only when none
// shrinks, and then by the smallest enlargement. Score is the lowest score of the records
// with at least LearnMinSample trades (0 when none has). No actions = NeutralAction.
func CombineActions(as []LearnAction) LearnAction {
	out := NeutralAction
	shrink, enlarge := FullSize, BasisPoints(0)
	scored := false
	for _, a := range as {
		f := min(max(a.FactorBp, LearnMinFactorBp), LearnMaxFactorBp)
		out.Skip = out.Skip || a.Skip
		out.Sample = max(out.Sample, a.Sample)
		switch {
		case f < FullSize:
			shrink = min(shrink, f)
		case f > FullSize && (enlarge == 0 || f < enlarge):
			enlarge = f
		}
		if a.Sample >= LearnMinSample && (!scored || a.Score < out.Score) {
			out.Score, scored = a.Score, true
		}
	}
	switch {
	case out.Skip:
		out.FactorBp = min(shrink, LearnMinFactorBp)
	case shrink < FullSize:
		out.FactorBp = shrink
	case enlarge > 0:
		out.FactorBp = enlarge
	}
	return out
}

// LearnDecide is what the records would do to a candidate with the given refs: each ref's
// record (none stored = no trades) through RecordAction, combined.
func LearnDecide(records []TrackRecord, refs []RecordRef) LearnAction {
	as := make([]LearnAction, 0, len(refs))
	for _, ref := range refs {
		r := TrackRecord{Scope: ref.Scope, Key: ref.Key}
		for _, x := range records {
			if x.Ref() == ref {
				r = x
				break
			}
		}
		as = append(as, RecordAction(r))
	}
	return CombineActions(as)
}

// EventDayFactor is the shrink of an event day (D82): a market-wide release today
// (EventReleaseFactorBp), an 8-K filed today for the share (EventFilingFactorBp), the smaller
// of both, or FullSize on a day with neither.
func EventDayFactor(marketRelease, filingToday bool) BasisPoints {
	f := FullSize
	if marketRelease {
		f = min(f, EventReleaseFactorBp)
	}
	if filingToday {
		f = min(f, EventFilingFactorBp)
	}
	return max(f, LearnMinFactorBp)
}

// WithEventDay applies an event day's factor to an action: on an event day the factor is at
// most the event's (an enlargement is cancelled, D82); a factor of FullSize or more changes
// nothing (an event never enlarges).
func WithEventDay(a LearnAction, eventFactor BasisPoints) LearnAction {
	if eventFactor >= FullSize {
		return a
	}
	a.FactorBp = max(min(a.FactorBp, eventFactor), LearnMinFactorBp)
	return a
}

// ApplyFactor scales size by factorBp, the factor first clamped to LearnMinFactorBp..
// LearnMaxFactorBp, rounded down. A size of 0 or less gives 0. The result never exceeds
// size × LearnMaxFactorBp / FullSize; the caller still takes the minimum with every other
// limit (D77: the reviewer and AssessEntry run after it, unchanged).
func ApplyFactor(size Cents, factorBp BasisPoints) Cents {
	if size <= 0 {
		return 0
	}
	f := min(max(factorBp, LearnMinFactorBp), LearnMaxFactorBp)
	return Cents(mulDivTrunc(int64(size), int64(f), int64(FullSize)))
}

// PlaybookCap is the largest size the strategy's playbooks may suggest: maxPosition (the
// aggressiveness level's MaxPosition, basis points) of the sizing equity, rounded down.
func PlaybookCap(sizing Cents, maxPosition BasisPoints) Cents {
	if sizing <= 0 || maxPosition <= 0 {
		return 0
	}
	return Cents(mulDivTrunc(int64(sizing), int64(maxPosition), int64(FullSize)))
}

// CapEnlargement bounds a factored size (ApplyFactor of size) by the playbook's own position
// cap (review of 85.1–85.8): AssessEntry checks the account's limits, not the playbook's, so
// an enlargement may not take a size above capAt. A shrink (factored ≤ size) is returned
// as is; an enlargement never goes below size, even when size is above capAt already.
func CapEnlargement(size, factored, capAt Cents) Cents {
	if factored <= size {
		return factored
	}
	return max(size, min(factored, capAt))
}

// KnowledgeVersion is one stored result of learning (or of a reset, D83: an empty version,
// the history kept for the audit). Seq numbers an account's versions from 1.
type KnowledgeVersion struct {
	ID        string
	AccountID string
	Seq       int64
	CreatedAt time.Time
	// Outcomes is how many outcomes were folded into its records.
	Outcomes int64
	Reset    bool
	By       string // the user's id, "" = the scheduled learning
	Note     string
}

// MaxKnowledgeNote bounds a version's note.
const MaxKnowledgeNote = 500

// Validate checks a version before it is stored (Seq is given by the store).
func (v KnowledgeVersion) Validate() error {
	switch {
	case v.ID == "" || len(v.ID) > 64:
		return Invalid("id", "1 to 64 bytes")
	case v.AccountID == "":
		return Invalid("accountId", "is required")
	case v.CreatedAt.IsZero():
		return Invalid("createdAt", "is required")
	case v.Outcomes < 0:
		return Invalid("outcomes", "must not be negative")
	}
	return nil
}
