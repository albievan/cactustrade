package domain

import (
	"bytes"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"
)

// E-mail summaries (R67, owner 2026-12-01: "only send emails every 5 minutes as one email
// summary as html and make it look professional. User can set the email interval"). The
// events a user asked to be e-mailed about are gathered and sent as one mail per interval,
// with a plain-text part and an HTML part.

// The e-mail interval a user can choose, in minutes.
const (
	DefaultNotifyInterval = 5
	MinNotifyInterval     = 1
	MaxNotifyInterval     = 1440 // a day
	// MaxDigestItems bounds the events listed in one summary; the rest are counted.
	MaxDigestItems = 50
)

// NotifyIntervals are the choices offered in the web app (any value in range is accepted).
var NotifyIntervals = []int{1, 5, 15, 30, 60, 240, 1440}

// ValidateNotifyInterval checks an e-mail interval in minutes.
func ValidateNotifyInterval(minutes int) error {
	if minutes < MinNotifyInterval || minutes > MaxNotifyInterval {
		return Invalid("notifyIntervalMinutes", "1 to 1440 minutes")
	}
	return nil
}

// DigestItem is one event in a summary, with the name of its account ("" = the whole system).
type DigestItem struct {
	Event       Event
	AccountName string
}

// Digest is one summary mail for one user.
type Digest struct {
	Username string
	From, To time.Time // the window covered (UTC)
	Items    []DigestItem
	// More is how many events were left out beyond MaxDigestItems.
	More int
	// AppURL is the server's public address ("" = no link).
	AppURL   string
	Interval int // minutes
	// AlertsNow marks a single alert sent at once (the user's choice), not a summary.
	AlertsNow bool
}

// digestSection is the events of one account, as the template shows them.
type digestSection struct {
	Account string
	Rows    []digestRow
}

type digestRow struct {
	Time, Title, Detail, Label, Color, Soft string
}

type digestCount struct {
	Label string
	N     int
	Color string
}

// severity colours: text and soft background (the web app's palette).
func severityStyle(s EventSeverity) (label, color, soft string) {
	switch s {
	case SeverityDanger:
		return "Alert", "#b42318", "#fdecea"
	case SeverityWarning:
		return "Warning", "#b7791f", "#fdf3e1"
	}
	return "Info", "#2f7d4f", "#e6f2ea"
}

// Render returns the subject, the plain text and the HTML of the summary. Every value from
// an event is escaped (html/template).
func (d Digest) Render() (subject, text, html string, err error) {
	window := d.From.UTC().Format("15:04") + "–" + d.To.UTC().Format("15:04 UTC")
	day := d.To.UTC().Format("Mon 2 Jan 2006")
	counts := map[NotifyCategory]int{}
	alerts := 0
	for _, it := range d.Items {
		counts[CategoryOf(it.Event)]++
		if it.Event.Severity == SeverityDanger || it.Event.Severity == SeverityWarning {
			alerts++
		}
	}
	n := len(d.Items) + d.More
	switch {
	case n == 1:
		subject = "cactusTrade: " + d.Items[0].Event.Title
	case alerts > 0:
		subject = fmt.Sprintf("cactusTrade: %d updates, %d alert%s · %s", n, alerts, sfx(alerts), window)
	default:
		subject = fmt.Sprintf("cactusTrade: %d updates · %s", n, window)
	}
	subject = Truncate(subject, 200)

	// sections in the order accounts first appear (events are oldest first)
	var sections []digestSection
	index := map[string]int{}
	for _, it := range d.Items {
		name := it.AccountName
		if name == "" {
			name = "cactusTrade (all accounts)"
		}
		i, ok := index[name]
		if !ok {
			i = len(sections)
			index[name] = i
			sections = append(sections, digestSection{Account: name})
		}
		label, color, soft := severityStyle(it.Event.Severity)
		sections[i].Rows = append(sections[i].Rows, digestRow{
			Time: it.Event.At.UTC().Format("15:04"), Title: it.Event.Title, Detail: it.Event.Detail, Label: label, Color: color, Soft: soft,
		})
	}

	var t strings.Builder
	fmt.Fprintf(&t, "cactusTrade summary for %s, %s\n", d.Username, day)
	fmt.Fprintf(&t, "%d update%s between %s.\n", n, sfx(n), window)
	for _, sec := range sections {
		fmt.Fprintf(&t, "\n%s\n%s\n", sec.Account, strings.Repeat("-", min(len(sec.Account), 60)))
		for _, r := range sec.Rows {
			fmt.Fprintf(&t, "%s  [%s] %s\n", r.Time, r.Label, r.Title)
			if r.Detail != "" {
				fmt.Fprintf(&t, "       %s\n", r.Detail)
			}
		}
	}
	if d.More > 0 {
		fmt.Fprintf(&t, "\n…and %d more in the app.\n", d.More)
	}
	if d.AppURL != "" {
		fmt.Fprintf(&t, "\nOpen cactusTrade: %s\n", d.AppURL)
	}
	fmt.Fprintf(&t, "\n%s Change it, or which updates you get, under Your account in cactusTrade.\n"+
		"cactusTrade is software, not financial advice — trading can lose money.\n", d.why())

	var tiles []digestCount
	for _, c := range []struct {
		cat   NotifyCategory
		label string
		color string
	}{{NotifyTrades, "Trades", "#2f7d4f"}, {NotifyAlerts, "Alerts", "#b42318"}, {NotifyWatchlist, "Watchlist", "#2f5d46"}} {
		if counts[c.cat] > 0 {
			tiles = append(tiles, digestCount{Label: c.label, N: counts[c.cat], Color: c.color})
		}
	}
	var b bytes.Buffer
	err = digestTemplate.Execute(&b, map[string]any{
		"User": d.Username, "Day": day, "AlertsNow": d.AlertsNow, "Window": window, "N": n, "Plural": sfx(n), "Tiles": tiles,
		"Sections": sections, "More": d.More, "AppURL": d.AppURL, "Why": d.why(), "Heading": d.heading(n),
	})
	if err != nil {
		return "", "", "", fmt.Errorf("domain.Digest: %w", err)
	}
	return subject, t.String(), b.String(), nil
}

// why says in the footer why the user gets this mail.
func (d Digest) why() string {
	if d.AlertsNow {
		return "You get alerts at once, as you chose; other updates come in a summary every " + intervalText(d.Interval) + " at most."
	}
	return "You get one summary every " + intervalText(d.Interval) + " at most."
}

// heading is the summary's headline.
func (d Digest) heading(n int) string {
	if d.AlertsNow {
		return "Alert"
	}
	return strconv.Itoa(n) + " update" + sfx(n)
}

// sfx is "s" unless n is 1.
func sfx(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// intervalText says an interval for people: "5 minutes", "1 hour", "1 day".
func intervalText(minutes int) string {
	switch {
	case minutes >= 1440 && minutes%1440 == 0:
		d := minutes / 1440
		return strconv.Itoa(d) + " day" + sfx(d)
	case minutes >= 60 && minutes%60 == 0:
		h := minutes / 60
		return strconv.Itoa(h) + " hour" + sfx(h)
	}
	return strconv.Itoa(minutes) + " minute" + sfx(minutes)
}

// digestTemplate is the HTML summary: a 600 px table layout with inline styles, which mail
// clients render alike (no external CSS, images or scripts).
var digestTemplate = template.Must(template.New("digest").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light"><title>cactusTrade summary</title></head>
<body style="margin:0;padding:0;background:#f4efe6;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#1f2a24;">
<div style="display:none;max-height:0;overflow:hidden;">{{.N}} update{{.Plural}} between {{.Window}}</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4efe6;">
<tr><td align="center" style="padding:24px 8px;">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" style="width:100%;max-width:600px;background:#ffffff;border-radius:12px;overflow:hidden;border:1px solid #e3dccd;">
<tr><td style="background:#2f7d4f;padding:20px 28px;">
<span style="font-size:22px;font-weight:800;color:#ffffff;letter-spacing:-0.3px;">cactus<span style="color:#c9f0d6;">trade</span></span>
<div style="font-size:13px;color:#d8efe0;margin-top:4px;">{{if .AlertsNow}}Alert{{else}}Your summary{{end}} · {{.Day}}</div>
</td></tr>
<tr><td style="padding:24px 28px 8px;">
<div style="font-size:18px;font-weight:700;">{{.Heading}}</div>
<div style="font-size:14px;color:#5b665f;margin-top:2px;">between {{.Window}}, for {{.User}}</div>
</td></tr>
{{if .Tiles}}<tr><td style="padding:12px 28px 4px;">
{{range .Tiles}}<div style="display:inline-block;vertical-align:top;border:1px solid #e3dccd;border-radius:10px;padding:10px 14px;margin:0 6px 8px 0;min-width:64px;">
<div style="font-size:22px;font-weight:800;color:{{.Color}};">{{.N}}</div><div style="font-size:11px;color:#5b665f;text-transform:uppercase;letter-spacing:0.08em;">{{.Label}}</div>
</div>{{end}}
</td></tr>{{end}}
{{range .Sections}}<tr><td style="padding:16px 28px 0;">
<div style="font-size:12px;font-weight:700;color:#2f5d46;text-transform:uppercase;letter-spacing:0.12em;border-bottom:1px solid #e3dccd;padding-bottom:6px;">{{.Account}}</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0">
{{range .Rows}}<tr>
<td valign="top" style="padding:10px 10px 10px 0;width:44px;font-size:13px;color:#5b665f;font-variant-numeric:tabular-nums;">{{.Time}}</td>
<td valign="top" style="padding:10px 0;border-bottom:1px solid #f0ebe1;">
<span style="display:inline-block;font-size:11px;font-weight:700;color:{{.Color}};background:{{.Soft}};border-radius:999px;padding:2px 8px;margin-right:6px;">{{.Label}}</span>
<span style="font-size:14px;font-weight:600;">{{.Title}}</span>
{{if .Detail}}<div style="font-size:13px;color:#5b665f;margin-top:4px;line-height:1.45;">{{.Detail}}</div>{{end}}
</td></tr>{{end}}
</table></td></tr>{{end}}
{{if .More}}<tr><td style="padding:12px 28px 0;font-size:13px;color:#5b665f;">…and {{.More}} more in the app.</td></tr>{{end}}
{{if .AppURL}}<tr><td style="padding:24px 28px 4px;">
<a href="{{.AppURL}}" style="display:inline-block;background:#2f7d4f;color:#ffffff;text-decoration:none;font-weight:700;font-size:14px;padding:11px 22px;border-radius:8px;">Open cactusTrade</a>
</td></tr>{{end}}
<tr><td style="padding:24px 28px 26px;font-size:12px;color:#7a847d;line-height:1.5;border-top:1px solid #f0ebe1;">
{{.Why}} Change it, or which updates you get, under <strong>Your account</strong> in cactusTrade.<br>
cactusTrade is software, not financial advice — trading can lose money.
</td></tr>
</table></td></tr></table></body></html>
`))
