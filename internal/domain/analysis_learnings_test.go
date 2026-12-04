package domain

import (
	"strings"
	"testing"
	"time"
)

func learningsText(l AnalysisLearnings) string {
	return "## Learnt\n" + strings.Join(l.Learnt, "\n") + "\n## Strategies\n" + strings.Join(l.Strategies, "\n") + "\n## Next\n" + strings.Join(l.Next, "\n")
}

// learnFixture is the analysis fixture with knowledge: Demo main applies, Second observes.
func learnFixture() AnalysisInput {
	in := analysisFixture()
	v := KnowledgeVersion{ID: "k1", AccountID: "a1", Seq: 3, CreatedAt: utc(2026, 11, 23, 21, 40), Outcomes: 70}
	for i := range in.Accounts {
		a := &in.Accounts[i]
		switch a.Account.ID {
		case "a1":
			a.Knowledge = AnalysisKnowledge{
				Mode: LearnApply, Has: true, Version: v, Labels: map[string]string{"2": "BARC.L", "1": "AAPL"},
				Records: []TrackRecord{
					{Scope: ScopeInstrument, Key: "2", N: 12, Wins: 2, SumRbp: -12 * 8_000},                         // score −3 000: skip
					{Scope: ScopePlaybookRegime, Key: "mean_reversion/choppy", N: 15, Wins: 5, SumRbp: -15 * 3_000}, // score −1 285: shrink
					{Scope: ScopeDirectionMarket, Key: "long/NYSE", N: 40, Wins: 26, SumRbp: 40 * 6_000},            // score 4 000: enlarge
					{Scope: ScopeInstrument, Key: "1", N: 3, Wins: 2, SumRbp: 9_000},                                // too few
				},
			}
		case "a2":
			a.Knowledge = AnalysisKnowledge{Mode: LearnObserve}
		}
		for j := range a.Decisions {
			a.Decisions[j].Signal.RegimeProbs = map[Regime]float64{RegimeChoppy: 0.7, RegimeTrending: 0.3}
		}
	}
	return in
}

func TestAnalysisLearnings(t *testing.T) {
	an := BuildAnalysis(learnFixture())
	l := an.Learnings
	if l.Outcomes != 70 || l.Apply != 1 || l.Observe != 1 || l.Off != 0 || l.ChangesTotal != 3 || len(l.Changes) != 3 {
		t.Fatalf("learnings %+v", l)
	}
	if c := l.Changes; c[0].Action != LearnChangeSkip || c[0].Label != "BARC.L" || c[0].FactorBp != 0 ||
		c[1].Action != LearnChangeShrink || c[1].FactorBp != 7_430 ||
		c[2].Action != LearnChangeEnlarge || c[2].FactorBp != 11_000 || c[2].Account != "Demo main" || c[2].Mode != LearnApply || c[2].MeanRbp != 6_000 {
		t.Fatalf("changes %+v", c)
	}
	text := learningsText(l)
	for _, want := range []string{
		"Learning has turned 70 closed trades cactusTrade opened into outcomes on 1 account; the latest learning was on 23 Nov 2026 21:40 UTC.",
		"In this period, by playbook, trend_breakout had the highest average result per trade ($42.50 over 2 trades, win rate 100.00 %) and mean_reversion the lowest",
		"by direction and exchange: long trades on NYSE on Demo main (+0.60 R per trade over 40 trades, 65.00 % won)",
		"by playbook and market regime: playbook mean_reversion in a choppy market on Demo main (-0.30 R per trade over 15 trades, 33.33 % won)",
		"1 track record has fewer than 10 trades",
		"cactusTrade considered 4 candidates from 2 playbooks: mean_reversion (2 candidates, 1 order); trend_breakout (2 candidates, 1 order).",
		"Entries ordered: 2 long",
		"The market regime the model logged most often was choppy (4 of 4 candidates; choppy 4).",
		"Learning is apply on Demo main (it may skip, shrink or enlarge entries); observe on Second",
		"Skip new entries in BARC.L (their records are below -0.25 R per trade).",
		"Smaller entries for playbook mean_reversion in a choppy market to 74.30 %",
		"Larger entries for long trades on NYSE to 110.00 % (records of at least 30 trades above +0.25 R per trade; never above the playbook's maximum position).",
		"These changes apply to new entries on Demo main; on Second (observe) they are only shown in the decision trace.",
		"The next FOMC decision day is ",
		"the risk limits, the reviewer and the stops are unchanged.",
		PastResultsNote,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("learnings lack %q\n%s", want, text)
		}
	}
	if m := bannedNarrative.FindString(text); m != "" {
		t.Errorf("learnings wording %q\n%s", m, text)
	}
}

func TestAnalysisLearningsNothingYet(t *testing.T) {
	w, _ := AnalysisWindowFor(AnalysisPresetMonth, "", "", utc(2026, 11, 24, 15, 0))
	an := BuildAnalysis(AnalysisInput{Window: w, GeneratedAt: utc(2026, 11, 24, 15, 0), Accounts: []AnalysisAccountInput{
		{Account: Account{ID: "a", Name: "Only", Mode: ModeDemo}},
	}})
	l := an.Learnings
	text := learningsText(l)
	for _, want := range []string{
		"Nothing has been learnt yet",
		"No candidates were logged in the period, so no strategy ran.",
		"Learning is observe on Only", // no mode stored = the default
		"No track record has enough trades and a clear enough result to change an entry (at least 10 trades to skip or shrink, 30 to enlarge)",
		"Learning is in observe, so these changes are only shown in the decision trace and no order changes.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("learnings lack %q\n%s", want, text)
		}
	}
	if l.ChangesTotal != 0 || l.Changes != nil || l.Observe != 1 {
		t.Errorf("learnings %+v", l)
	}
	if m := bannedNarrative.FindString(text); m != "" {
		t.Errorf("learnings wording %q", m)
	}
}

func TestAnalysisLearningsOffAndViewOnly(t *testing.T) {
	w, _ := AnalysisWindowFor(AnalysisPresetMonth, "", "", utc(2026, 11, 24, 15, 0))
	an := BuildAnalysis(AnalysisInput{Window: w, Accounts: []AnalysisAccountInput{
		{Account: Account{ID: "a", Name: "Off", Mode: ModeDemo}, Knowledge: AnalysisKnowledge{Mode: LearnOff}},
		{Account: Account{ID: "v", Name: "ISA", Mode: ModeReal, Platform: PlatformTrading212}},
	}})
	text := learningsText(an.Learnings)
	if an.Learnings.Off != 1 || an.Learnings.Observe != 0 || !strings.Contains(text, "Learning is off on Off.") ||
		!strings.Contains(text, "Learning is off, so nothing changes.") || strings.Contains(text, "FOMC decision day is") {
		t.Errorf("learnings %+v\n%s", an.Learnings, text)
	}
	none := BuildAnalysis(AnalysisInput{Window: w, Accounts: []AnalysisAccountInput{
		{Account: Account{ID: "v", Name: "ISA", Mode: ModeReal, Platform: PlatformTrading212}},
	}})
	if !strings.Contains(learningsText(none.Learnings), "No account in this analysis trades") {
		t.Errorf("view-only %v", none.Learnings.Strategies)
	}
}

func TestAnalysisLearningsChangesCapped(t *testing.T) {
	w, _ := AnalysisWindowFor(AnalysisPresetMonth, "", "", utc(2026, 11, 24, 15, 0))
	var recs []TrackRecord
	for i := range 30 {
		recs = append(recs, TrackRecord{Scope: ScopeInstrument, Key: string(rune('A'+i%26)) + string(rune('a'+i)), N: 20, SumRbp: int64(-20 * (4_000 + i))})
	}
	an := BuildAnalysis(AnalysisInput{Window: w, Accounts: []AnalysisAccountInput{
		{Account: Account{ID: "a", Name: "A", Mode: ModeDemo}, Knowledge: AnalysisKnowledge{
			Mode: LearnApply, Has: true, Records: recs,
			Version: KnowledgeVersion{ID: "k", CreatedAt: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Outcomes: 600},
		}},
	}})
	l := an.Learnings
	if l.ChangesTotal != 30 || len(l.Changes) != AnalysisMaxLearnChanges || l.Changes[0].Score > l.Changes[1].Score {
		t.Fatalf("changes %d of %d", len(l.Changes), l.ChangesTotal)
	}
	if !strings.Contains(learningsText(l), "30 records change an entry in all; the table lists them.") {
		t.Errorf("next %v", l.Next)
	}
}

func TestFormatR(t *testing.T) {
	for bp, want := range map[int64]string{0: "+0.00 R", 4_200: "+0.42 R", -2_500: "-0.25 R", 12_345: "+1.23 R", -100_000: "-10.00 R"} {
		if got := FormatR(bp); got != want {
			t.Errorf("FormatR(%d) = %q, want %q", bp, got, want)
		}
	}
}
