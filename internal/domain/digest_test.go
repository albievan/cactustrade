package domain

import (
	"strings"
	"testing"
	"time"
)

func TestDigestRender(t *testing.T) {
	at := time.Date(2026, 12, 1, 14, 3, 0, 0, time.UTC)
	ev := func(kind string, sev EventSeverity, title, detail string) Event {
		return Event{At: at, Kind: kind, Severity: sev, Title: title, Detail: detail, AccountID: "a1"}
	}
	d := Digest{
		Username: "albie", From: at.Add(-5 * time.Minute), To: at.Add(2 * time.Minute), Interval: 5, AppURL: "https://trade.example",
		Items: []DigestItem{
			{Event: ev("order.filled", SeverityInfo, `Bought <script>alert(1)</script>`, "10 shares"), AccountName: "Money Maker"},
			{Event: ev("killswitch", SeverityDanger, "Kill switch on", ""), AccountName: ""},
			{Event: ev("watchlist.added", SeverityInfo, "TSLA added", ""), AccountName: "Money Maker"},
		},
		More: 2,
	}
	subject, text, html, err := d.Render()
	if err != nil {
		t.Fatal(err)
	}
	if subject != "cactusTrade: 5 updates, 1 alert · 13:58–14:05 UTC" {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{
		"5 updates between 13:58–14:05 UTC", "Money Maker", "cactusTrade (all accounts)", "[Alert] Kill switch on",
		"       10 shares", "…and 2 more in the app.", "Open cactusTrade: https://trade.example", "every 5 minutes", "not financial advice",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(html, "<script>") || !strings.Contains(html, "Bought &lt;script&gt;") || !strings.Contains(html, `href="https://trade.example"`) ||
		!strings.Contains(html, ">Trades<") || !strings.Contains(html, ">Alerts<") || !strings.Contains(html, ">Watchlist<") {
		t.Errorf("html:\n%s", html)
	}
	// one event: its title is the subject; no link without a public address
	one := Digest{Username: "u", From: at, To: at, Items: d.Items[:1], Interval: 60}
	s1, t1, h1, _ := one.Render()
	if s1 != "cactusTrade: Bought <script>alert(1)</script>" || strings.Contains(h1, "Open cactusTrade") || !strings.Contains(t1, "every 1 hour") {
		t.Errorf("one: %q %s", s1, t1)
	}
	// no alert
	calm := Digest{Username: "u", From: at, To: at, Items: []DigestItem{d.Items[0], d.Items[2]}, Interval: 1}
	if s, _, _, _ := calm.Render(); s != "cactusTrade: 2 updates · 14:03–14:03 UTC" {
		t.Errorf("calm subject %q", s)
	}
	for m, want := range map[int]string{1: "1 minute", 5: "5 minutes", 60: "1 hour", 240: "4 hours", 1440: "1 day", 90: "90 minutes"} {
		if got := intervalText(m); got != want {
			t.Errorf("intervalText(%d) = %q", m, got)
		}
	}
	for _, m := range NotifyIntervals {
		if ValidateNotifyInterval(m) != nil {
			t.Errorf("offered interval %d is invalid", m)
		}
	}
	if ValidateNotifyInterval(0) == nil || ValidateNotifyInterval(1441) == nil {
		t.Error("out-of-range interval accepted")
	}
}
