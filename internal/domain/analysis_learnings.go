package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The analysis's Learnings (R86): what learning (R85) has learnt from cactusTrade's own closed
// trades, the strategies the period used, and what learning would change next period. It is
// written by cactusTrade from stored records (no AI), in neutral words: it reports, it does not
// predict, and it never claims a result. Nothing here is read by an order path; what changes an
// order is the agent's own read of the track records, and only in apply mode (D76).

// AnalysisKnowledge is one account's learning as the analysis reads it: its mode and its latest
// knowledge version with that version's track records.
type AnalysisKnowledge struct {
	Mode    LearnMode
	Has     bool // a knowledge version exists
	Version KnowledgeVersion
	Records []TrackRecord
	// Labels names instrument records (key → symbol); a missing key shows the key.
	Labels map[string]string
}

// AnalysisLearnChange is one track record that would change an entry on its own.
type AnalysisLearnChange struct {
	Account  string
	Mode     LearnMode
	Scope    RecordScope
	Label    string // the share's symbol for an instrument record, else the key
	N, Wins  int64
	Score    BasisPoints
	MeanRbp  int64
	Action   string // "skip", "shrink" or "enlarge"
	FactorBp BasisPoints
}

// AnalysisLearnings is the Learnings tile: three short sections and the records behind "Next".
type AnalysisLearnings struct {
	Learnt     []string
	Strategies []string
	Next       []string
	// Changes lists the records that would skip, shrink or enlarge an entry (at most
	// AnalysisMaxLearnChanges); ChangesTotal counts them all.
	Changes      []AnalysisLearnChange
	ChangesTotal int
	// Outcomes is how many closed trades the accounts' latest versions learnt from.
	Outcomes int64
	// Accounts per mode among the tradable accounts in the analysis.
	Observe, Apply, Off int
}

// AnalysisMaxLearnChanges bounds the changes listed.
const AnalysisMaxLearnChanges = 25

// analysisLearnTop is how many groups or records a sentence names at most.
const analysisLearnTop = 3

// Learning action names in a change.
const (
	LearnChangeSkip    = "skip"
	LearnChangeShrink  = "shrink"
	LearnChangeEnlarge = "enlarge"
)

// FormatR writes basis points of R as an R-multiple with two decimals: 4200 → "+0.42 R".
func FormatR(bp int64) string {
	sign := "+"
	if bp < 0 {
		sign, bp = "-", -bp
	}
	return fmt.Sprintf("%s%d.%02d R", sign, bp/10_000, bp%10_000/100)
}

// learnRecordLabel names a record in a sentence.
func learnRecordLabel(scope RecordScope, label string) string {
	switch scope {
	case ScopePlaybookRegime:
		pb, rg, _ := strings.Cut(label, "/")
		return fmt.Sprintf("playbook %s in a %s market", pb, strings.ReplaceAll(rg, "_", " "))
	case ScopeDirectionMarket:
		d, m, _ := strings.Cut(label, "/")
		return d + " trades on " + m
	}
	return label
}

type learnRec struct {
	TrackRecord
	account string
	mode    LearnMode
	label   string
	action  LearnAction
}

func (r learnRec) mean() int64 {
	if r.N == 0 {
		return 0
	}
	return r.SumRbp / r.N
}

// buildLearnings writes the Learnings of an analysis from its accounts (sorted by name) and the
// analysis's own figures.
func buildLearnings(an Analysis, accts []AnalysisAccountInput) AnalysisLearnings {
	var out AnalysisLearnings
	var recs []learnRec
	var observe, apply, off []string
	var last time.Time
	learnt := 0
	for _, a := range accts {
		if !a.Account.Tradable() {
			continue
		}
		k := a.Knowledge
		mode := k.Mode
		if !mode.Valid() {
			mode = DefaultLearnMode
		}
		switch mode {
		case LearnApply:
			apply = append(apply, a.Account.Name)
		case LearnOff:
			off = append(off, a.Account.Name)
		default:
			observe = append(observe, a.Account.Name)
		}
		if !k.Has {
			continue
		}
		if !k.Version.Reset && k.Version.Outcomes > 0 {
			learnt++
		}
		out.Outcomes += k.Version.Outcomes
		if k.Version.CreatedAt.After(last) {
			last = k.Version.CreatedAt
		}
		for _, r := range k.Records {
			label := r.Key
			if l, ok := k.Labels[r.Key]; ok && r.Scope == ScopeInstrument && l != "" {
				label = l
			}
			recs = append(recs, learnRec{TrackRecord: r, account: a.Account.Name, mode: mode, label: label, action: RecordAction(r)})
		}
	}
	out.Observe, out.Apply, out.Off = len(observe), len(apply), len(off)
	out.Learnt = learntText(an, recs, out.Outcomes, learnt, last)
	out.Strategies = strategiesText(an, accts, observe, apply, off)
	out.Changes, out.ChangesTotal = learnChanges(recs)
	out.Next = nextText(an, out, observe, apply, off)
	return out
}

// learntText: what the trades taught, from the period's groups and every outcome learnt.
func learntText(an Analysis, recs []learnRec, outcomes int64, accounts int, last time.Time) []string {
	var out []string
	if outcomes == 0 {
		out = append(out, "Nothing has been learnt yet: learning runs after the markets close, once an account has closed trades cactusTrade opened and logged.")
	} else {
		out = append(out, fmt.Sprintf("Learning has turned %s cactusTrade opened into outcomes on %s; the latest learning was on %s. "+
			"These track records cover every trade learnt so far, not only this period.",
			plural(int(min(outcomes, 1<<31)), "closed trade", "closed trades"), plural(accounts, "account", "accounts"), last.UTC().Format("2 Jan 2006 15:04 UTC")))
	}
	for _, d := range []AnalysisDimension{DimPlaybook, DimDirection, DimExchange} {
		if s := spreadText(an.Grouping(d), dimensionNoun(d)); s != "" {
			out = append(out, s)
		}
	}
	for _, scope := range []RecordScope{ScopePlaybookRegime, ScopeDirectionMarket, ScopeInstrument} {
		if s := recordSpreadText(recs, scope); s != "" {
			out = append(out, s)
		}
	}
	few := 0
	for _, r := range recs {
		if r.N < LearnMinSample {
			few++
		}
	}
	if few > 0 {
		out = append(out, fmt.Sprintf("%s fewer than %d trades, too few to change an entry yet.", plural(few, "track record has", "track records have"), LearnMinSample))
	}
	return out
}

// spreadText compares the period's groups of one dimension by average result per trade (at
// least two groups with trades).
func spreadText(gs []AnalysisGroup, noun string) string {
	var with []AnalysisGroup
	for _, g := range gs {
		if g.Stats.Count > 0 && g.HasAvg {
			with = append(with, g)
		}
	}
	if len(with) < 2 {
		return ""
	}
	slices.SortStableFunc(with, func(a, b AnalysisGroup) int { return cmp.Compare(b.AvgNet, a.AvgNet) })
	hi, lo := with[0], with[len(with)-1]
	if hi.AvgNet == lo.AvgNet {
		return ""
	}
	return fmt.Sprintf("In this period, by %s, %s had the highest average result per trade (%s over %s, win rate %s) and %s the lowest (%s over %s, win rate %s).",
		noun, hi.Label, usd(hi.AvgNet), plural(hi.Stats.Count, "trade", "trades"), FormatPercent(hi.Stats.WinRate),
		lo.Label, usd(lo.AvgNet), plural(lo.Stats.Count, "trade", "trades"), FormatPercent(lo.Stats.WinRate))
}

// recordSpreadText names the strongest and weakest records of one scope that have enough
// trades to act on (LearnMinSample), by score.
func recordSpreadText(recs []learnRec, scope RecordScope) string {
	var rs []learnRec
	for _, r := range recs {
		if r.Scope == scope && r.N >= LearnMinSample {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 {
		return ""
	}
	slices.SortStableFunc(rs, func(a, b learnRec) int {
		return cmp.Or(cmp.Compare(b.action.Score, a.action.Score), strings.Compare(a.account, b.account), strings.Compare(a.label, b.label))
	})
	desc := func(r learnRec) string {
		return fmt.Sprintf("%s on %s (%s per trade over %s, %s won)", learnRecordLabel(scope, r.label), r.account, FormatR(r.mean()),
			plural(int(min(r.N, 1<<31)), "trade", "trades"), FormatPercent(BasisPoints(r.Wins*10_000/r.N)))
	}
	what := map[RecordScope]string{
		ScopePlaybookRegime: "playbook and market regime", ScopeDirectionMarket: "direction and exchange", ScopeInstrument: "share",
	}[scope]
	if len(rs) == 1 {
		return fmt.Sprintf("Over every trade learnt, by %s: %s.", what, desc(rs[0]))
	}
	hi, lo := rs[0], rs[len(rs)-1]
	return fmt.Sprintf("Over every trade learnt, by %s, the highest-scoring record was %s and the lowest-scoring %s.", what, desc(hi), desc(lo))
}

// strategiesText: the playbooks, directions and regimes of the period's decisions, and the
// learning mode in force.
func strategiesText(an Analysis, accts []AnalysisAccountInput, observe, apply, off []string) []string {
	type pb struct {
		name               string
		candidates, orders int
	}
	pbs := map[string]*pb{}
	regimes := map[Regime]int{}
	long, short, considered, logged := 0, 0, 0, 0
	for _, a := range accts {
		for _, d := range a.Decisions {
			if d.AccountID != a.Account.ID || !an.Window.Contains(d.At) {
				continue
			}
			considered++
			name := d.Signal.Playbook
			if name == "" {
				name = NoPlaybookLabel
			}
			p := pbs[name]
			if p == nil {
				p = &pb{name: name}
				pbs[name] = p
			}
			p.candidates++
			if d.Outcome == DecisionOrdered {
				p.orders++
				if d.Signal.Direction == Short {
					short++
				} else {
					long++
				}
			}
			if rg := LoggedRegime(d.Signal.RegimeProbs); rg != "" {
				regimes[rg]++
				logged++
			}
		}
	}
	var out []string
	if considered == 0 {
		out = append(out, "No candidates were logged in the period, so no strategy ran.")
	} else {
		list := make([]*pb, 0, len(pbs))
		for _, p := range pbs {
			list = append(list, p)
		}
		slices.SortFunc(list, func(a, b *pb) int {
			return cmp.Or(cmp.Compare(b.orders, a.orders), cmp.Compare(b.candidates, a.candidates), strings.Compare(a.name, b.name))
		})
		parts := make([]string, 0, len(list))
		for _, p := range list {
			parts = append(parts, fmt.Sprintf("%s (%s, %s)", p.name, plural(p.candidates, "candidate", "candidates"), plural(p.orders, "order", "orders")))
		}
		out = append(out, fmt.Sprintf("cactusTrade considered %s from %s: %s.", plural(considered, "candidate", "candidates"),
			plural(len(list), "playbook", "playbooks"), strings.Join(parts, "; ")))
		out = append(out, fmt.Sprintf("Entries ordered: %d long (the share itself) and %d short (CFD with a stop above the entry); every position is closed before the session ends.", long, short))
		if logged > 0 {
			type rc struct {
				r Regime
				n int
			}
			var rs []rc
			for r, n := range regimes {
				rs = append(rs, rc{r, n})
			}
			slices.SortFunc(rs, func(a, b rc) int { return cmp.Or(cmp.Compare(b.n, a.n), strings.Compare(string(a.r), string(b.r))) })
			parts := make([]string, 0, len(rs))
			for _, x := range rs {
				parts = append(parts, fmt.Sprintf("%s %d", strings.ReplaceAll(string(x.r), "_", " "), x.n))
			}
			out = append(out, fmt.Sprintf("The market regime the model logged most often was %s (%d of %d candidates; %s).",
				strings.ReplaceAll(string(rs[0].r), "_", " "), rs[0].n, logged, strings.Join(parts, ", ")))
		}
	}
	if n := fomcIn(an.Window.From, an.Window.To); n > 0 {
		out = append(out, fmt.Sprintf("The period held %s; in apply mode learning sizes entries on such a day at %s.",
			plural(n, "FOMC decision day", "FOMC decision days"), FormatPercent(EventReleaseFactorBp)))
	}
	out = append(out, modeText(observe, apply, off))
	return out
}

func fomcIn(from, to time.Time) int {
	n := 0
	for _, d := range FOMCDecisionDays() {
		if !d.Before(from.Truncate(24*time.Hour)) && d.Before(to) {
			n++
		}
	}
	return n
}

func modeText(observe, apply, off []string) string {
	var parts []string
	if len(apply) > 0 {
		parts = append(parts, "apply on "+strings.Join(apply, ", ")+" (it may skip, shrink or enlarge entries)")
	}
	if len(observe) > 0 {
		parts = append(parts, "observe on "+strings.Join(observe, ", ")+" (it learns and shows what it would do, and changes no order)")
	}
	if len(off) > 0 {
		parts = append(parts, "off on "+strings.Join(off, ", "))
	}
	if len(parts) == 0 {
		return "No account in this analysis trades, so learning does not apply."
	}
	return "Learning is " + strings.Join(parts, "; ") + "."
}

// learnChanges are the records that would change an entry, skips first, then by how far they
// move the size, at most AnalysisMaxLearnChanges.
func learnChanges(recs []learnRec) ([]AnalysisLearnChange, int) {
	var out []AnalysisLearnChange
	for _, r := range recs {
		c := AnalysisLearnChange{
			Account: r.account, Mode: r.mode, Scope: r.Scope, Label: r.label, N: r.N, Wins: r.Wins,
			Score: r.action.Score, MeanRbp: r.mean(), FactorBp: r.action.FactorBp,
		}
		switch {
		case r.action.Skip:
			c.Action, c.FactorBp = LearnChangeSkip, 0
		case r.action.FactorBp < FullSize:
			c.Action = LearnChangeShrink
		case r.action.FactorBp > FullSize:
			c.Action = LearnChangeEnlarge
		default:
			continue
		}
		out = append(out, c)
	}
	rank := map[string]int{LearnChangeSkip: 0, LearnChangeShrink: 1, LearnChangeEnlarge: 2}
	slices.SortStableFunc(out, func(a, b AnalysisLearnChange) int {
		da, db := a.FactorBp-FullSize, b.FactorBp-FullSize
		if da < 0 {
			da = -da
		}
		if db < 0 {
			db = -db
		}
		return cmp.Or(cmp.Compare(rank[a.Action], rank[b.Action]), cmp.Compare(db, da), cmp.Compare(a.Score, b.Score),
			strings.Compare(a.Account, b.Account), strings.Compare(a.Label, b.Label))
	})
	n := len(out)
	if n > AnalysisMaxLearnChanges {
		out = out[:AnalysisMaxLearnChanges]
	}
	return out, n
}

// nextText: what learning will (apply) or would (observe) do differently next period.
func nextText(an Analysis, l AnalysisLearnings, observe, apply, off []string) []string {
	var out []string
	if l.ChangesTotal == 0 {
		out = append(out, fmt.Sprintf("No track record has enough trades and a clear enough result to change an entry (at least %d trades to skip or shrink, %d to enlarge), so entries next period are chosen and sized as in this one.",
			LearnMinSample, LearnMinSampleEnlarge))
	} else {
		count := map[string][]string{}
		for _, c := range l.Changes {
			name := learnRecordLabel(c.Scope, c.Label)
			if c.Action != LearnChangeSkip {
				name += " to " + FormatPercent(c.FactorBp)
			}
			if len(count[c.Action]) < analysisLearnTop {
				count[c.Action] = append(count[c.Action], name)
			}
		}
		lines := map[string]string{
			LearnChangeSkip:    "Skip new entries in %s (their records are below %s per trade).",
			LearnChangeShrink:  "Smaller entries for %s (their records are negative).",
			LearnChangeEnlarge: "Larger entries for %s (records of at least %d trades above %s per trade; never above the playbook's maximum position).",
		}
		for _, act := range []string{LearnChangeSkip, LearnChangeShrink, LearnChangeEnlarge} {
			names := count[act]
			if len(names) == 0 {
				continue
			}
			list := strings.Join(names, ", ")
			switch act {
			case LearnChangeSkip:
				out = append(out, fmt.Sprintf(lines[act], list, FormatR(int64(LearnSkipBelowBp))))
			case LearnChangeShrink:
				out = append(out, fmt.Sprintf(lines[act], list))
			default:
				out = append(out, fmt.Sprintf(lines[act], list, LearnMinSampleEnlarge, FormatR(int64(LearnEnlargeFromBp))))
			}
		}
		if l.ChangesTotal > l.countNamed() {
			out = append(out, fmt.Sprintf("%s in all; the table lists them.", plural(l.ChangesTotal, "record changes an entry", "records change an entry")))
		}
	}
	switch {
	case len(apply) > 0 && len(observe) == 0:
		out = append(out, "These changes apply to new entries on "+strings.Join(apply, ", ")+".")
	case len(apply) > 0:
		out = append(out, "These changes apply to new entries on "+strings.Join(apply, ", ")+"; on "+strings.Join(observe, ", ")+
			" (observe) they are only shown in the decision trace. An admin can switch learning to apply on the learning page.")
	case len(observe) > 0:
		out = append(out, "Learning is in observe, so these changes are only shown in the decision trace and no order changes. "+
			"An admin can switch an account to apply on the learning page.")
	case len(off) > 0:
		out = append(out, "Learning is off, so nothing changes.")
	}
	if day, ok := nextFOMC(an.GeneratedAt); ok {
		out = append(out, fmt.Sprintf("The next FOMC decision day is %s; in apply mode entries that day are sized at %s, and at %s for a share whose company filed an 8-K that day.",
			day.Format("Mon 2 Jan 2006"), FormatPercent(EventReleaseFactorBp), FormatPercent(EventFilingFactorBp)))
	}
	out = append(out, "Learning can only skip an entry or resize it between "+FormatPercent(LearnMinFactorBp)+" and "+FormatPercent(LearnMaxFactorBp)+
		"; the risk limits, the reviewer and the stops are unchanged. "+PastResultsNote)
	return out
}

// countNamed is how many changes the Next sentences name.
func (l AnalysisLearnings) countNamed() int {
	n := map[string]int{}
	for _, c := range l.Changes {
		if n[c.Action] < analysisLearnTop {
			n[c.Action]++
		}
	}
	return n[LearnChangeSkip] + n[LearnChangeShrink] + n[LearnChangeEnlarge]
}

// nextFOMC is the first FOMC decision day on or after now's date in the table.
func nextFOMC(now time.Time) (time.Time, bool) {
	if now.IsZero() {
		return time.Time{}, false
	}
	today := now.UTC().Truncate(24 * time.Hour)
	for _, d := range FOMCDecisionDays() {
		if !d.Before(today) {
			return d, true
		}
	}
	return time.Time{}, false
}
