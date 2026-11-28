package domain

import (
	"slices"
	"strings"
	"testing"
)

// The guide may never claim more than the account rules allow (R53).
func TestPlatformGuideMatchesTheAccountRules(t *testing.T) {
	g := PlatformGuide()
	got := make([]Platform, 0, len(g))
	for _, p := range g {
		got = append(got, p.Platform)
		demo := Account{Platform: p.Platform, Mode: ModeDemo}
		real := Account{Platform: p.Platform, Mode: ModeReal}
		switch p.Use {
		case UseTrades:
			if !demo.Tradable() || !real.Tradable() {
				t.Errorf("%s: guide says it trades, the account rules do not", p.Platform)
			}
		case UsePractice:
			if !demo.T212Trading() || real.Agentable() {
				t.Errorf("%s: guide says practice only, the account rules differ", p.Platform)
			}
		case UseView:
			if demo.Agentable() || real.Agentable() {
				t.Errorf("%s: guide says view-only, but the agent can trade it", p.Platform)
			}
		default:
			t.Errorf("%s: unknown use %q", p.Platform, p.Use)
		}
		if p.Account == "" || p.Key == "" || !strings.HasPrefix(p.Docs, "https://") {
			t.Errorf("%s: account, key and docs are required: %+v", p.Platform, p)
		}
	}
	if !slices.Equal(got, Platforms) {
		t.Errorf("guide platforms %v, want %v", got, Platforms)
	}
}

func TestExchangeGuide(t *testing.T) {
	uses := map[Platform]ExchangeUse{}
	for _, p := range PlatformGuide() {
		uses[p.Platform] = p.Use
	}
	var markets []Market
	for _, e := range ExchangeGuide() {
		if e.Code == "" || e.Name == "" || e.Country == "" || e.Currency == "" {
			t.Errorf("%+v: code, name, country and currency are required", e)
		}
		if e.Market != "" {
			markets = append(markets, e.Market)
			if !e.Tradable() {
				t.Errorf("%s: a calendar market must be tradable through a platform", e.Code)
			}
		} else if e.Tradable() {
			t.Errorf("%s: no calendar, so the agent cannot trade it", e.Code)
		}
		seen := map[Platform]bool{}
		for _, p := range e.Platforms {
			if seen[p.Platform] {
				t.Errorf("%s: %s listed twice", e.Code, p.Platform)
			}
			seen[p.Platform] = true
			// An exchange use never exceeds what the platform does at all.
			rank := map[ExchangeUse]int{UseView: 0, UsePractice: 1, UseTrades: 2}
			if rank[p.Use] > rank[uses[p.Platform]] {
				t.Errorf("%s via %s: %s exceeds the platform's %s", e.Code, p.Platform, p.Use, uses[p.Platform])
			}
		}
	}
	if !slices.Equal(markets, Markets) {
		t.Errorf("guide markets %v, want %v (in order)", markets, Markets)
	}
	jse := ExchangeGuide()[len(ExchangeGuide())-1]
	if jse.Code != "JSE" || jse.Tradable() || jse.Note == "" {
		t.Errorf("JSE must be listed, untraded and explained: %+v", jse)
	}
}

func TestJSEBrokers(t *testing.T) {
	bs := JSEBrokers()
	if len(bs) == 0 {
		t.Fatal("no JSE brokers")
	}
	for _, b := range bs {
		if b.Exchange != "JSE" || b.Name == "" || b.Shares == "" || b.API == "" || b.Who == "" || b.Fit == "" {
			t.Errorf("incomplete: %+v", b)
		}
		if !strings.HasPrefix(b.URL, "https://") || len(b.Checked) != len("2026-11-28") {
			t.Errorf("%s: a source URL and the date checked are required", b.Name)
		}
	}
}
