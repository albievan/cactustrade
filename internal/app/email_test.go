package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// longRandom gives real-length tokens (the fake Random's are too short for reset links).
type longRandom struct{ fakes.Random }

func (r *longRandom) Token() string { return strings.Repeat("t", 40) + r.Random.Token() }

func withMail(t *testing.T) (*env, *fakes.Mailer) {
	t.Helper()
	e := newEnv(t)
	m := &fakes.Mailer{}
	e.svc.d.Mailer = m
	e.svc.d.Random = &longRandom{}
	return e, m
}

func gmail(enabled bool) domain.SMTPSettings {
	return domain.SMTPSettings{Enabled: enabled, Host: "smtp.gmail.com", Port: 587, Username: "me@gmail.com", TLS: "starttls"}
}

func TestEmailSetup(t *testing.T) {
	ctx := context.Background()
	e, m := withMail(t)
	viewer := e.user(t, "vera", domain.RoleViewer)
	st, err := e.svc.EmailSetup(ctx, e.admin)
	if err != nil || st.Settings.Host != "smtp.gmail.com" || st.Settings.Enabled || st.PasswordSet || st.Fallback != "" {
		t.Fatalf("default = %+v %v", st, err)
	}
	if _, err := e.svc.EmailSetup(ctx, viewer); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("viewer read the mail server")
	}
	if _, err := e.svc.SetEmailSetup(ctx, viewer, gmail(true), sp("pw")); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("viewer changed the mail server")
	}
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("user without password accepted")
	}
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("a\nb")); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("multi-line password accepted")
	}
	bad := gmail(true)
	bad.TLS = "none"
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, bad, sp("pw")); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("password over plain text accepted")
	}
	g := gmail(true)
	g.From = "Trader <alerts@example.com>"
	st, err = e.svc.SetEmailSetup(ctx, e.admin, g, sp("app-password"))
	if err != nil || !st.PasswordSet || len(st.Warnings) != 1 || st.Settings.From != g.From {
		t.Fatalf("saved = %+v %v", st, err)
	}
	// the stored password never goes to another account or server
	other := g
	other.Username = "else@gmail.com"
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, other, nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("stored password reused for another user")
	}
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, g, nil); err != nil {
		t.Fatalf("same server, password kept: %v", err)
	}
	for _, a := range e.store.AuditEntries() {
		if strings.Contains(a.Details, "app-password") {
			t.Fatal("password in the audit log")
		}
	}

	// test e-mail
	if err := e.svc.SendTestEmail(ctx, e.admin, "not an address"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("bad address accepted")
	}
	if err := e.svc.SendTestEmail(ctx, e.admin, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("empty address accepted")
	}
	if err := e.svc.SendTestEmail(ctx, e.admin, "me@example.com"); err != nil || m.Count() != 1 || m.Server.Host != "smtp.gmail.com" {
		t.Fatalf("test e-mail: %v (sent %d)", err, m.Count())
	}
	m.Err = errors.New("535 bad credentials")
	var me *MailError
	if err := e.svc.SendTestEmail(ctx, e.admin, "me@example.com"); !errors.As(err, &me) {
		t.Fatalf("refused test = %v", err)
	}
	m.Err = nil

	// switched off with no fallback: nothing to send through
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(false), sp("")); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SendTestEmail(ctx, e.admin, "me@example.com"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("test without a server")
	}
	// the deployment's fallback is used while the in-app server is off
	e.svc.d.MailFallback = func() (FallbackMail, bool) {
		return FallbackMail{Server: domain.SMTPSettings{Enabled: true, Host: "mailpit", Port: 1025, TLS: "none", From: "t <t@mailpit>"}}, true
	}
	if st, _ := e.svc.EmailSetup(ctx, e.admin); st.Fallback != "mailpit:1025 (none)" {
		t.Fatalf("fallback = %q", st.Fallback)
	}
	if err := e.svc.SendTestEmail(ctx, e.admin, "me@example.com"); err != nil || m.Server.Host != "mailpit" {
		t.Fatalf("fallback test: %v %+v", err, m.Server)
	}
	e.svc.d.Mailer = nil
	if err := e.svc.SendTestEmail(ctx, e.admin, "me@example.com"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("test without a mailer")
	}
	_ = e.store.Settings().Set(ctx, settingSMTP, "garbage", e.clock.T)
	if _, err := e.svc.EmailSetup(ctx, e.admin); err == nil {
		t.Fatal("garbage settings read")
	}
}

func TestNotificationsAndOutbox(t *testing.T) {
	ctx := context.Background()
	e, m := withMail(t)
	b := &fakes.Broker{
		Known:    map[domain.InstrumentID]domain.Instrument{1: {ID: 1, Symbol: "AAPL", Type: "Stocks", Market: domain.MarketNYSE}},
		Eligible: map[domain.InstrumentID]domain.Eligibility{1: {Instrument: 1, RealLong: true}},
	}
	e.svc.d.Broker, e.svc.d.Market = b, b
	acct, err := e.svc.CreateAccount(ctx, e.admin, "Main", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	vera := e.user(t, "vera", domain.RoleOperator)
	_ = e.svc.ShareAccount(ctx, e.admin, acct.ID, "vera", domain.AccessView)
	_ = e.user(t, "nobody", domain.RoleViewer) // no access to the account: never mailed

	// profiles
	if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "bad"}, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("bad e-mail accepted")
	}
	api := vera
	api.Via = ViaAPIKey
	if _, err := e.svc.SetMyProfile(ctx, api, Profile{}, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("API key changed a profile")
	}
	fresh := e.admin
	fresh.MustChangePassword = true
	if _, err := e.svc.SetMyProfile(ctx, fresh, Profile{}, ""); !errors.Is(err, domain.ErrPasswordChangeRequired) {
		t.Fatal("default password changed a profile")
	}
	if p, err := e.svc.MyProfile(ctx, vera); err != nil || p.Email != "" || !p.Notify[domain.NotifyTrades] || p.Notify[domain.NotifyWatchlist] {
		t.Fatalf("default profile = %+v %v", p, err)
	}
	if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.NotifyPrefs{domain.NotifyWatchlist: true, domain.NotifyAlerts: true}}, "admin password 1"); err != nil {
		t.Fatal(err)
	}
	if p, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com", Notify: domain.NotifyPrefs{domain.NotifyTrades: true}}, "vera password!"); err != nil || p.Email != "vera@example.com" {
		t.Fatalf("vera = %+v %v", p, err)
	}
	_ = e.store.Settings().Set(ctx, notifyKey("garbage-user"), "garbage", e.clock.T)
	if p := e.svc.notifyPrefs(ctx, "garbage-user"); !p[domain.NotifyTrades] {
		t.Fatal("garbage prefs not defaulted")
	}

	// R67: the first run only starts each user's window (no history is mailed)
	if n, err := e.svc.SendDigests(ctx); n != 0 || err != nil {
		t.Fatalf("first digest run = %d %v", n, err)
	}
	e.clock.T = e.clock.T.Add(time.Second)
	// a watchlist change: admin asked for it, vera did not
	if _, err := e.svc.AddToWatchlist(ctx, e.admin, 1); err != nil {
		t.Fatal(err)
	}
	// a trade event reaches vera only; a system-wide alert reaches administrators only
	e.svc.emitFor(ctx, acct.ID, "agent", "order.filled", domain.SeverityInfo, "Bought <AAPL>", "100 USD")
	e.svc.emit(ctx, "system", "killswitch", domain.SeverityDanger, "Kill switch on", "")
	e.svc.emit(ctx, "system", "system.restart", domain.SeverityInfo, "Restarted", "") // no category: never mailed
	// nothing goes out per event, and nothing before the interval (5 minutes by default)
	if out, _ := e.svc.Outbox(ctx, e.admin, 0); len(out) != 0 {
		t.Fatalf("mailed at once: %+v", out)
	}
	e.clock.T = e.clock.T.Add(4 * time.Minute)
	if n, _ := e.svc.SendDigests(ctx); n != 0 {
		t.Fatal("a summary before the interval")
	}
	e.clock.T = e.clock.T.Add(time.Minute)
	if n, err := e.svc.SendDigests(ctx); n != 2 || err != nil {
		t.Fatalf("digests = %d %v", n, err)
	}
	out, err := e.svc.Outbox(ctx, e.admin, 0)
	if err != nil || len(out) != 2 {
		t.Fatalf("outbox = %+v %v", out, err)
	}
	mail := map[string]domain.OutboxMail{}
	for _, o := range out {
		mail[o.To] = o
	}
	adm, ver := mail["admin@example.com"], mail["vera@example.com"]
	if !strings.Contains(adm.Subject, "2 updates, 1 alert") || !strings.Contains(adm.Body, "Kill switch on") || !strings.Contains(adm.Body, "AAPL") ||
		strings.Contains(adm.Body, "Bought") || strings.Contains(adm.Body, "Restarted") {
		t.Fatalf("admin's summary %q\n%s", adm.Subject, adm.Body)
	}
	if ver.Subject != "cactusTrade: Bought <AAPL>" || strings.Contains(ver.Body, "Kill switch") || !strings.Contains(ver.HTML, "Bought &lt;AAPL&gt;") ||
		strings.Contains(ver.HTML, "<AAPL>") || !strings.Contains(ver.HTML, "<!doctype html>") || !strings.Contains(ver.Body, "every 5 minutes") {
		t.Fatalf("vera's summary %q\n%s", ver.Subject, ver.HTML)
	}
	// nothing new: no mail; the window moves on
	e.clock.T = e.clock.T.Add(5 * time.Minute)
	if n, _ := e.svc.SendDigests(ctx); n != 0 {
		t.Fatal("an empty summary")
	}
	if _, err := e.svc.Outbox(ctx, vera, 0); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("operator read the outbox")
	}

	// delivery: no server yet → nothing sent, mail waits
	if n, err := e.svc.DeliverMail(ctx); n != 0 || err != nil {
		t.Fatalf("deliver without a server = %d %v", n, err)
	}
	_, _ = e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw"))
	m.Err = errors.New("421 try later")
	if n, _ := e.svc.DeliverMail(ctx); n != 0 {
		t.Fatal("sent while refused")
	}
	out, _ = e.svc.Outbox(ctx, e.admin, 0)
	if out[0].Attempts != 1 || out[0].LastError == "" || !out[0].NextAt.After(e.clock.T) {
		t.Fatalf("after a failure = %+v", out[0])
	}
	if n, _ := e.svc.DeliverMail(ctx); n != 0 || m.Count() != 0 {
		t.Fatal("retried before the backoff")
	}
	m.Err = nil
	e.clock.T = e.clock.T.Add(2 * time.Minute)
	if n, err := e.svc.DeliverMail(ctx); n != 2 || err != nil || m.Count() != 2 {
		t.Fatalf("deliver = %d %v (sent %d)", n, err, m.Count())
	}
	if n, _ := e.svc.DeliverMail(ctx); n != 0 || m.Count() != 2 {
		t.Fatal("accepted mail sent again")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	e.svc.enqueue(ctx, "x@example.com", "s", "b")
	if _, err := e.svc.DeliverMail(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled delivery = %v", err)
	}
	// purge after 30 days
	e.clock.T = e.clock.T.Add(31 * 24 * time.Hour)
	if n, err := e.svc.PurgeOldMail(ctx); err != nil || n != 3 {
		t.Fatalf("purge = %d %v", n, err)
	}
	e.svc.d.Mailer = nil
	if n, err := e.svc.DeliverMail(ctx); n != 0 || err != nil {
		t.Fatal("delivery without a mailer")
	}
}

// TestPasswordResetTestMailbox is PLAN 7.1.15 (F15): a test mailbox (Mailpit) as the only
// mail server means "password reset unavailable", in the public status and in the request,
// which says why; a real server in the app, or the deployment's opt-in, makes it available.
func TestPasswordResetTestMailbox(t *testing.T) {
	mailpit := domain.SMTPSettings{Enabled: true, Host: "mailpit", Port: 1025, TLS: "none", From: "t <t@mailpit>"}
	tests := []struct {
		name      string
		inApp     bool // a real server switched on in the app
		fallback  bool
		test      bool // the fallback is a test mailbox (no opt-in)
		available bool
		why       string
	}{
		{name: "Mailpit only", fallback: true, test: true, why: "test mailbox"},
		{name: "Mailpit with the deployment's opt-in", fallback: true, available: true},
		{name: "a real fallback server", fallback: true, available: true},
		{name: "Mailpit, but a real server in the app", inApp: true, fallback: true, test: true, available: true},
		{name: "no server at all", why: "must set up a mail server"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, m := withMail(t)
			e.svc.cfg.PublicURL = "https://trader.example"
			if tt.fallback {
				e.svc.d.MailFallback = func() (FallbackMail, bool) { return FallbackMail{Server: mailpit, TestMailbox: tt.test}, true }
			}
			if tt.inApp {
				if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw")); err != nil {
					t.Fatal(err)
				}
			}
			if got := e.svc.PasswordResetAvailable(ctx); got != tt.available {
				t.Fatalf("PasswordResetAvailable = %v, want %v", got, tt.available)
			}
			vera := e.user(t, "vera", domain.RoleOperator)
			if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com"}, "vera password!"); err != nil {
				t.Fatal(err)
			}
			err := e.svc.RequestPasswordReset(ctx, "vera", "1.2.3.4")
			e.settle(t)
			if tt.available {
				if err != nil {
					t.Fatalf("request: %v", err)
				}
				return
			}
			var me *domain.MissingError
			if !errors.Is(err, domain.ErrUnavailable) || !errors.As(err, &me) || me.What != domain.MissingEmailServer || !strings.Contains(me.Msg, tt.why) {
				t.Fatalf("request = %v", err)
			}
			if out, _ := e.svc.Outbox(ctx, e.admin, 0); len(out) != 0 || m.Count() != 0 {
				t.Fatal("a reset link was queued for a test mailbox")
			}
			if tt.test {
				if st, _ := e.svc.EmailSetup(ctx, e.admin); !strings.Contains(st.Fallback, "password reset by e-mail is off") {
					t.Fatalf("the admin is not told: %q", st.Fallback)
				}
			}
		})
	}
}

func TestPasswordReset(t *testing.T) {
	ctx := context.Background()
	e, m := withMail(t)
	vera := e.user(t, "vera", domain.RoleOperator)
	if e.svc.PasswordResetAvailable(ctx) {
		t.Fatal("available without a public address")
	}
	if err := e.svc.RequestPasswordReset(ctx, "vera", "1.2.3.4"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("reset without setup")
	}
	e.svc.cfg.PublicURL = "https://trader.example:8453/"
	if e.svc.PasswordResetAvailable(ctx) {
		t.Fatal("available without a mail server")
	}
	_, _ = e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw"))
	if !e.svc.PasswordResetAvailable(ctx) {
		t.Fatal("not available")
	}
	// unknown user and user without e-mail: same answer, nothing sent
	for _, u := range []string{"ghost", "vera"} {
		if err := e.svc.RequestPasswordReset(ctx, u, "1.2.3.4"); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		e.settle(t)
	}
	if out, _ := e.svc.Outbox(ctx, e.admin, 0); len(out) != 0 {
		t.Fatal("mail without an address")
	}
	_, _ = e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com"}, "vera password!")
	if err := e.svc.RequestPasswordReset(ctx, " Vera ", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	e.settle(t)
	if n, err := e.svc.DeliverMail(ctx); n != 1 || err != nil {
		t.Fatalf("deliver = %d %v", n, err)
	}
	body := m.Sent[0].Body
	i := strings.Index(body, "https://trader.example:8453/reset-password#token=")
	if i < 0 {
		t.Fatalf("no link in %q", body)
	}
	token := strings.Fields(body[i+len("https://trader.example:8453/reset-password#token="):])[0]

	if err := e.svc.ResetPassword(ctx, "short", "new password 123", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("short token accepted")
	}
	if err := e.svc.ResetPassword(ctx, strings.Repeat("x", 50), "new password 123", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("unknown token accepted")
	}
	if err := e.svc.ResetPassword(ctx, token, "short", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("weak password accepted")
	}
	if err := e.svc.ResetPassword(ctx, token, "new password 123", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Login(ctx, "vera", "new password 123", "1.2.3.4"); err != nil {
		t.Fatalf("login with the new password: %v", err)
	}
	if err := e.svc.ResetPassword(ctx, token, "another password 1", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("link used twice")
	}
	// expiry and the hourly cap
	for range domain.PasswordResetPerHour + 2 {
		_ = e.svc.RequestPasswordReset(ctx, "vera", "")
		e.settle(t)
	}
	if out, _ := e.store.Outbox().List(ctx, 50); len(out) != 1+domain.PasswordResetPerHour {
		t.Fatalf("hourly cap: %d mails", len(out))
	}
	_, _ = e.svc.DeliverMail(ctx)
	last := m.Sent[len(m.Sent)-1].Body
	i = strings.Index(last, "#token=")
	tok2 := strings.Fields(last[i+len("#token="):])[0]
	e.clock.T = e.clock.T.Add(domain.PasswordResetTTL + time.Second)
	if err := e.svc.ResetPassword(ctx, tok2, "another password 1", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("expired link accepted")
	}
	// disabled users get nothing
	u, _ := e.store.Users().GetByUsername(ctx, "vera")
	u.Disabled = true
	_ = e.store.Users().Update(ctx, u)
	e.clock.T = e.clock.T.Add(2 * time.Hour)
	before := len(m.Sent)
	_ = e.svc.RequestPasswordReset(ctx, "vera", "")
	e.settle(t)
	_, _ = e.svc.DeliverMail(ctx)
	if len(m.Sent) != before {
		t.Fatal("disabled user mailed")
	}
}

// TestLinkMailsScrubbed is R54.3 (OD47): a mail carrying a one-time link keeps it in the
// outbox only until it is sent; one never sent loses it once it is given up or older than the
// longest link lifetime, and is then never sent.
func TestLinkMailsScrubbed(t *testing.T) {
	const body = "your link: https://trader.example/#token=secret-token-value"
	tests := []struct {
		name       string
		scrub      bool
		serverOn   bool          // a mail server is set up (DeliverMail sends)
		wait       time.Duration // before PurgeOldMail
		giveUp     bool          // the mail was given up before the purge
		wantBody   string
		wantSent   bool
		wantGaveUp bool
	}{
		{name: "link mail sent", scrub: true, serverOn: true, wantBody: domain.ScrubbedBody, wantSent: true},
		{name: "ordinary mail sent", serverOn: true, wantBody: body, wantSent: true},
		{name: "link mail waiting, link alive", scrub: true, wait: domain.InvitationTTL - time.Second, wantBody: body},
		{name: "link mail waiting, link expired", scrub: true, wait: domain.InvitationTTL + time.Second, wantBody: domain.ExpiredLinkBody, wantGaveUp: true},
		{name: "link mail given up", scrub: true, giveUp: true, wantBody: domain.ExpiredLinkBody, wantGaveUp: true},
		{name: "ordinary mail waiting long", wait: domain.InvitationTTL + time.Second, wantBody: body},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, m := withMail(t)
			if tt.serverOn {
				if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw")); err != nil {
					t.Fatal(err)
				}
			}
			now := e.clock.T.UTC()
			if err := e.svc.d.Store.Outbox().Enqueue(ctx, domain.OutboxMail{
				Mail:      domain.Mail{ID: "m1", To: "vera@example.com", Subject: domain.InvitationSubject, Body: body},
				CreatedAt: now, NextAt: now, Scrub: tt.scrub,
			}); err != nil {
				t.Fatal(err)
			}
			if tt.giveUp {
				if err := e.svc.d.Store.Outbox().MarkFailed(ctx, "m1", domain.MaxMailAttempts, now, "refused"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.svc.DeliverMail(ctx); err != nil {
				t.Fatal(err)
			}
			if tt.wantSent && (m.Count() != 1 || m.Sent[0].Body != body) {
				t.Fatalf("sent = %+v, want the original body once", m.Sent)
			}
			e.clock.T = e.clock.T.Add(tt.wait)
			if _, err := e.svc.PurgeOldMail(ctx); err != nil {
				t.Fatal(err)
			}
			out, err := e.store.Outbox().List(ctx, 50)
			if err != nil || len(out) != 1 {
				t.Fatalf("outbox = %+v %v", out, err)
			}
			got := out[0]
			if got.Body != tt.wantBody || got.SentAt.IsZero() == tt.wantSent {
				t.Fatalf("after purge = %+v, want body %q sent=%v", got, tt.wantBody, tt.wantSent)
			}
			if gaveUp := !tt.wantSent && got.Attempts >= domain.MaxMailAttempts; gaveUp != tt.wantGaveUp {
				t.Fatalf("given up = %v, want %v (%+v)", gaveUp, tt.wantGaveUp, got)
			}
			// a blanked mail is never sent later, even once a server is set up
			if !tt.wantSent {
				_, _ = e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw"))
				_, _ = e.svc.DeliverMail(ctx)
				if tt.wantGaveUp && m.Count() != 0 {
					t.Fatalf("a mail without its link was sent: %+v", m.Sent)
				}
			}
		})
	}
}

// TestUsernameReminder is R54.5 (OD43, OD44): one mail per address listing every enabled
// username on it, the same answer whatever matches, at most domain.UsernameReminderPerHour.
func TestUsernameReminder(t *testing.T) {
	type person struct {
		name, email string
		disabled    bool
		pending     bool
	}
	tests := []struct {
		name      string
		people    []person
		ask       string
		wantErr   error
		wantNames []string // listed in the one mail (nil = no mail)
		wantOut   []string // never listed
	}{
		{name: "nobody", people: []person{{name: "vera", email: "vera@example.com"}}, ask: "ghost@example.com"},
		{name: "one", people: []person{{name: "vera", email: "vera@example.com"}}, ask: " VERA@example.com ", wantNames: []string{"vera"}},
		{
			name: "two on one address, a disabled one left out, a pending one marked",
			people: []person{
				{name: "vera", email: "Vera@Example.com"},
				{name: "vera.work", email: "vera@example.com"},
				{name: "vera.old", email: "vera@example.com", disabled: true},
				{name: "ivy", email: "vera@example.com", pending: true},
				{name: "otto", email: "otto@example.com"},
			},
			ask: "vera@example.com", wantNames: []string{"vera", "vera.work", "ivy"}, wantOut: []string{"vera.old", "otto"},
		},
		{name: "only a disabled user", people: []person{{name: "vera", email: "vera@example.com", disabled: true}}, ask: "vera@example.com"},
		{name: "malformed", ask: "vera at example", wantErr: domain.ErrInvalid},
		{name: "empty", ask: "  ", wantErr: domain.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withAccountMail(t)
			for _, p := range tt.people {
				u, err := e.svc.CreateUser(ctx, e.admin, NewUser{Username: p.name, FirstName: "First", LastName: "Last", Email: p.email, Password: map[bool]string{false: p.name + " password!"}[p.pending], Role: domain.RoleViewer})
				if err != nil {
					t.Fatal(err)
				}
				if p.disabled {
					if _, err := e.svc.UpdateUser(ctx, e.admin, u.ID, UserUpdate{Disabled: bp(true)}); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := e.svc.RequestUsernameReminder(ctx, tt.ask, "1.2.3.4")
			e.settle(t)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			mails := outboxTo(t, e, strings.TrimSpace(tt.ask), domain.UsernameReminderSubject)
			if tt.wantNames == nil {
				if len(mails) != 0 || len(auditFor(t, e, "auth.username_reminder_sent")) != 0 {
					t.Fatalf("mailed: %+v", mails)
				}
				return
			}
			if len(mails) != 1 || mails[0].Scrub || strings.Contains(mails[0].Body, "#token=") || !strings.Contains(mails[0].Body, "https://trader.example/\n") {
				t.Fatalf("reminders = %+v", mails)
			}
			for _, n := range tt.wantNames {
				if !strings.Contains(mails[0].Body, "  - "+n+" (First Last)") {
					t.Fatalf("%s not listed in %q", n, mails[0].Body)
				}
			}
			for _, n := range tt.wantOut {
				if strings.Contains(mails[0].Body, "- "+n+" ") {
					t.Fatalf("%s listed in %q", n, mails[0].Body)
				}
			}
			if strings.Contains(mails[0].Body, "ivy (First Last) — not activated yet") != slices.Contains(tt.wantNames, "ivy") {
				t.Fatalf("pending mark wrong in %q", mails[0].Body)
			}
			sent := auditFor(t, e, "auth.username_reminder_sent")
			if len(sent) != len(tt.wantNames) {
				t.Fatalf("audit = %+v", sent)
			}
			for _, a := range sent {
				if strings.Contains(a.Details, "@") || strings.Contains(a.Target, "@") || a.RemoteIP != "1.2.3.4" {
					t.Fatalf("audit holds the address: %+v", a)
				}
			}
			// the limit: the 2nd and 3rd go, the 4th within the hour is silently dropped
			for range domain.UsernameReminderPerHour {
				if err := e.svc.RequestUsernameReminder(ctx, tt.ask, "1.2.3.4"); err != nil {
					t.Fatal(err)
				}
				e.settle(t)
			}
			if n := len(outboxTo(t, e, strings.TrimSpace(tt.ask), domain.UsernameReminderSubject)); n != domain.UsernameReminderPerHour {
				t.Fatalf("%d reminders in an hour", n)
			}
			e.clock.T = e.clock.T.Add(time.Hour + time.Second)
			if err := e.svc.RequestUsernameReminder(ctx, tt.ask, ""); err != nil {
				t.Fatal(err)
			}
			e.settle(t)
			if n := len(outboxTo(t, e, strings.TrimSpace(tt.ask), domain.UsernameReminderSubject)); n != domain.UsernameReminderPerHour+1 {
				t.Fatalf("%d reminders after the hour", n)
			}
		})
	}
}

// TestUsernameReminderMailOff: the same set-up gate and answer as password reset.
func TestUsernameReminderMailOff(t *testing.T) {
	ctx := context.Background()
	e, _ := withMail(t)
	_ = e.user(t, "vera", domain.RoleViewer)
	err := e.svc.RequestUsernameReminder(ctx, "vera@example.com", "")
	var me *domain.MissingError
	if !errors.Is(err, domain.ErrUnavailable) || !errors.As(err, &me) || me.What != domain.MissingPublicURL || me.CanFix {
		t.Fatalf("no public address = %v", err)
	}
	e.svc.cfg.PublicURL = "https://trader.example"
	if err := e.svc.RequestUsernameReminder(ctx, "vera@example.com", ""); !errors.As(err, &me) || me.What != domain.MissingEmailServer {
		t.Fatalf("no server = %v", err)
	}
}

// TestActivation is R54.5 (OD47): an invitation link activates once and only an invited
// user; it expires after domain.InvitationTTL; a reset link activates an invited user too.
func TestActivation(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)

	ivy, tok := invite(t, e, "ivy", "ivy@example.com", domain.RoleViewer)
	if err := e.svc.ResetPassword(ctx, tok, "ivy password 123", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.store.Users().Get(ctx, ivy.ID); u.PendingActivation || u.PasswordHash == "" {
		t.Fatalf("after activation = %+v", u)
	}
	if a := auditFor(t, e, "auth.activated"); len(a) != 1 || a[0].Target != ivy.ID || len(auditFor(t, e, "auth.password_reset")) != 0 {
		t.Fatalf("audit = %+v", a)
	}
	if _, err := e.svc.Login(ctx, "ivy", "ivy password 123", ""); err != nil {
		t.Fatalf("login after activation: %v", err)
	}
	if err := e.svc.ResetPassword(ctx, tok, "another password 1", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invitation used twice: %v", err)
	}

	// an invitation link of a user who is already active (stored outside the app's flows)
	now := e.clock.T.UTC()
	stray := strings.Repeat("s", 48)
	if err := e.store.PasswordResets().Create(ctx, domain.PasswordReset{
		TokenHash: hashToken(stray), UserID: ivy.ID, Purpose: domain.TokenInvite, CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	err := e.svc.ResetPassword(ctx, stray, "taken over 12345", "")
	if ve, ok := errors.AsType[*domain.ValidationError](err); !ok || ve.Field != "token" || !strings.Contains(ve.Reason, "already used") {
		t.Fatalf("invitation for an active user = %v", err)
	}
	if _, err := e.svc.Login(ctx, "ivy", "ivy password 123", ""); err != nil {
		t.Fatal("the refused link changed the password")
	}

	// expiry: 72 h + 1 s
	otto, tok2 := invite(t, e, "otto", "otto@example.com", domain.RoleViewer)
	e.clock.T = e.clock.T.Add(domain.InvitationTTL + time.Second)
	if err := e.svc.ResetPassword(ctx, tok2, "otto password 123", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expired invitation: %v", err)
	}
	if u, _ := e.store.Users().Get(ctx, otto.ID); !u.PendingActivation {
		t.Fatal("an expired invitation activated the user")
	}

	// "Forgot password" activates an invited user as well
	if err := e.svc.RequestPasswordReset(ctx, "otto", ""); err != nil {
		t.Fatal(err)
	}
	e.settle(t)
	resets := outboxTo(t, e, "otto@example.com", domain.ResetMailSubject)
	if len(resets) != 1 || !resets[0].Scrub {
		t.Fatalf("reset mail = %+v", resets)
	}
	if err := e.svc.ResetPassword(ctx, linkToken(resets[0].Body, "/reset-password#token="), "otto password 123", ""); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.store.Users().Get(ctx, otto.ID); u.PendingActivation {
		t.Fatal("a reset did not activate the invited user")
	}
	if a := auditFor(t, e, "auth.password_reset"); len(a) != 1 || a[0].Target != otto.ID {
		t.Fatalf("audit = %+v", a)
	}
}

// TestLinksCancelledBySelfChanges is OD47: changing your own address or password cancels
// your open links; a changed address is told at the old one (OD42).
func TestLinksCancelledBySelfChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(e *env, vera Principal) error
		notice bool // the old address gets EmailChangedMail
	}{
		{"e-mail changed", func(e *env, vera Principal) error {
			_, err := e.svc.SetMyProfile(context.Background(), vera, Profile{Email: "vera@new.example"}, "vera password!")
			return err
		}, true},
		{"e-mail removed", func(e *env, vera Principal) error {
			_, err := e.svc.SetMyProfile(context.Background(), vera, Profile{}, "vera password!")
			return err
		}, true},
		{"password changed", func(e *env, vera Principal) error {
			return e.svc.ChangePassword(context.Background(), vera, "vera password!", "vera password 2!")
		}, false},
		{"notifications only", func(e *env, vera Principal) error {
			_, err := e.svc.SetMyProfile(context.Background(), vera, Profile{Email: "vera@example.com", Notify: domain.NotifyPrefs{domain.NotifyAlerts: true}}, "")
			return err
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withAccountMail(t)
			vera := e.user(t, "vera", domain.RoleOperator)
			if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com"}, "vera password!"); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.RequestPasswordReset(ctx, "vera", ""); err != nil {
				t.Fatal(err)
			}
			e.settle(t)
			tok := linkToken(outboxTo(t, e, "vera@example.com", domain.ResetMailSubject)[0].Body, "#token=")
			if err := tt.change(e, vera); err != nil {
				t.Fatal(err)
			}
			cancelled := tt.name != "notifications only"
			if _, err := e.store.PasswordResets().Get(ctx, hashToken(tok)); errors.Is(err, domain.ErrNotFound) != cancelled {
				t.Fatalf("link cancelled = %v, want %v", errors.Is(err, domain.ErrNotFound), cancelled)
			}
			notices := outboxTo(t, e, "vera@example.com", domain.EmailChangedSubject)
			if (len(notices) == 1) != tt.notice || len(notices) > 1 {
				t.Fatalf("notices = %+v", notices)
			}
			if tt.notice && (strings.Contains(notices[0].Body, "vera@new.example") || !strings.Contains(notices[0].Body, "by Test User on")) {
				t.Fatalf("notice = %q", notices[0].Body)
			}
		})
	}
}

// R67: the summary interval is the user's (1-1440 minutes, default 5), and a longer one
// gathers more events into one mail.
func TestDigestInterval(t *testing.T) {
	ctx := context.Background()
	e, _ := withMail(t)
	acct, err := e.svc.CreateAccount(ctx, e.admin, "Main", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.MyProfile(ctx, e.admin); p.IntervalMinutes != domain.DefaultNotifyInterval {
		t.Fatalf("default interval %d", p.IntervalMinutes)
	}
	for _, bad := range []int{-1, 1441} {
		if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.DefaultNotifyPrefs(), IntervalMinutes: bad}, "admin password 1"); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("interval %d accepted", bad)
		}
	}
	p, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.DefaultNotifyPrefs(), IntervalMinutes: 60}, "admin password 1")
	if err != nil || p.IntervalMinutes != 60 {
		t.Fatalf("profile %+v %v", p, err)
	}
	_, _ = e.svc.SendDigests(ctx)
	for i := range 3 {
		e.clock.T = e.clock.T.Add(10 * time.Minute)
		e.svc.emitFor(ctx, acct.ID, "agent", "order.filled", domain.SeverityInfo, "Fill "+string(rune('A'+i)), "")
		if n, _ := e.svc.SendDigests(ctx); n != 0 {
			t.Fatalf("a summary after %d minutes", (i+1)*10)
		}
	}
	e.clock.T = e.clock.T.Add(30 * time.Minute)
	if n, _ := e.svc.SendDigests(ctx); n != 1 {
		t.Fatal("no summary after an hour")
	}
	out, _ := e.svc.Outbox(ctx, e.admin, 0)
	if len(out) != 1 || !strings.Contains(out[0].Subject, "3 updates") || !strings.Contains(out[0].Body, "every 1 hour") ||
		strings.Index(out[0].Body, "Fill A") > strings.Index(out[0].Body, "Fill C") {
		t.Fatalf("summary %q\n%s", out[0].Subject, out[0].Body)
	}
	// a garbage stored interval falls back to the default
	_ = e.store.Settings().Set(ctx, notifyIntervalKey(e.admin.UserID), "soon", e.clock.T)
	if e.svc.notifyInterval(ctx, e.admin.UserID) != domain.DefaultNotifyInterval {
		t.Fatal("garbage interval used")
	}
}

// R67 option: a user who chose it gets alerts in their own e-mail at once (and not again in
// the summary); trades still wait for the summary; others get alerts in the summary.
func TestAlertsAtOnce(t *testing.T) {
	ctx := context.Background()
	e, _ := withMail(t)
	acct, err := e.svc.CreateAccount(ctx, e.admin, "Main", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	vera := e.user(t, "vera", domain.RoleOperator)
	_ = e.svc.ShareAccount(ctx, e.admin, acct.ID, "vera", domain.AccessView)
	p, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.DefaultNotifyPrefs(), AlertsAtOnce: true}, "admin password 1")
	if err != nil || !p.AlertsAtOnce {
		t.Fatalf("profile %+v %v", p, err)
	}
	if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com", Notify: domain.DefaultNotifyPrefs()}, "vera password!"); err != nil {
		t.Fatal(err)
	}
	_, _ = e.svc.SendDigests(ctx)
	e.clock.T = e.clock.T.Add(time.Second)
	e.svc.emitFor(ctx, acct.ID, "agent", "limit.daily", domain.SeverityWarning, "Daily loss limit reached", "entries stop")
	e.svc.emitFor(ctx, acct.ID, "agent", "order.filled", domain.SeverityInfo, "Bought AAPL", "")
	out, _ := e.svc.Outbox(ctx, e.admin, 0)
	if len(out) != 1 || out[0].To != "admin@example.com" || out[0].Subject != "cactusTrade: Daily loss limit reached" ||
		!strings.Contains(out[0].HTML, ">Alert<") || !strings.Contains(out[0].Body, "You get alerts at once") {
		t.Fatalf("at once %+v", out)
	}
	e.clock.T = e.clock.T.Add(5 * time.Minute)
	if n, _ := e.svc.SendDigests(ctx); n != 2 {
		t.Fatalf("summaries %d", n)
	}
	out, _ = e.svc.Outbox(ctx, e.admin, 0)
	got := map[string]string{}
	for _, m := range out {
		if !strings.Contains(m.Subject, "Daily loss limit reached") || m.To == "vera@example.com" {
			got[m.To] = m.Body
		}
	}
	if !strings.Contains(got["admin@example.com"], "Bought AAPL") || strings.Contains(got["admin@example.com"], "Daily loss") {
		t.Fatalf("admin's summary repeats the alert or lacks the trade:\n%s", got["admin@example.com"])
	}
	if !strings.Contains(got["vera@example.com"], "Daily loss limit reached") || !strings.Contains(got["vera@example.com"], "Bought AAPL") {
		t.Fatalf("vera's summary:\n%s", got["vera@example.com"])
	}
}

// R73 (owner 2026-12-02): trade updates are gathered for the user's interval (any number of
// minutes, e.g. 20) and sent as one e-mail; alerts go at once unless switched off; the outbox
// lists only mail still waiting, and the summaries being gathered say what is queued and when
// it goes.
func TestR73IntervalAlertsAndWaitingMail(t *testing.T) {
	ctx := context.Background()
	e, m := withMail(t)
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("app password")); err != nil {
		t.Fatal(err)
	}
	acct, err := e.svc.CreateAccount(ctx, e.admin, "Main", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.MyProfile(ctx, e.admin); !p.AlertsAtOnce {
		t.Fatal("alerts at once should be on by default")
	}
	p, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.DefaultNotifyPrefs(), IntervalMinutes: 20, AlertsAtOnce: true}, "admin password 1")
	if err != nil || p.IntervalMinutes != 20 {
		t.Fatalf("profile %+v %v", p, err)
	}
	_, _ = e.svc.SendDigests(ctx) // starts the window
	start := e.clock.T
	for i := range 3 {
		e.clock.T = e.clock.T.Add(5 * time.Minute)
		e.svc.emitFor(ctx, acct.ID, "agent", "order.filled", domain.SeverityInfo, "Fill "+string(rune('A'+i)), "")
	}
	ps, err := e.svc.PendingSummaries(ctx, e.admin)
	if err != nil || len(ps) != 1 || ps[0].Queued != 3 || ps[0].IntervalMinutes != 20 || !ps[0].NextAt.Equal(start.Add(20*time.Minute)) {
		t.Fatalf("pending %+v %v", ps, err)
	}
	// an alert goes at once, not with the summary
	e.svc.emitFor(ctx, acct.ID, "agent", "limit.daily", domain.SeverityWarning, "Daily loss limit reached", "")
	waiting, _ := e.svc.Outbox(ctx, e.admin, 0)
	if len(waiting) != 1 || !strings.Contains(waiting[0].Subject, "Daily loss limit reached") || waiting[0].NextAt.IsZero() {
		t.Fatalf("waiting %+v", waiting)
	}
	// alerts already mailed by their own mail are not mailed twice
	e.svc.emitFor(ctx, acct.ID, "admin", "real.disarmed", domain.SeverityDanger, "Real trading disarmed on Main", "")
	if waiting, _ = e.svc.Outbox(ctx, e.admin, 0); len(waiting) != 1 {
		t.Fatalf("a second alert mail %+v", waiting)
	}
	if n, _ := e.svc.SendDigests(ctx); n != 0 {
		t.Fatal("summary before the 20 minutes")
	}
	e.clock.T = start.Add(20 * time.Minute)
	if n, _ := e.svc.SendDigests(ctx); n != 1 {
		t.Fatal("no summary after 20 minutes")
	}
	waiting, _ = e.svc.Outbox(ctx, e.admin, 0)
	if len(waiting) != 2 || !strings.Contains(waiting[1].Subject, "3 updates") || strings.Contains(waiting[1].Body, "Daily loss") ||
		!strings.Contains(waiting[1].Body, "every 20 minutes") {
		t.Fatalf("summary %+v", waiting)
	}
	if _, err := e.svc.DeliverMail(ctx); err != nil {
		t.Fatal(err)
	}
	if waiting, _ = e.svc.Outbox(ctx, e.admin, 0); len(waiting) != 0 || m.Count() != 2 {
		t.Fatalf("sent mail still listed %+v (sent %d)", waiting, m.Count())
	}
	if ps, _ = e.svc.PendingSummaries(ctx, e.admin); len(ps) != 1 || ps[0].Queued != 0 || !ps[0].NextAt.Equal(e.clock.T.Add(20*time.Minute)) {
		t.Fatalf("pending after sending %+v", ps)
	}
	// switched off, alerts wait for the summary
	if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "admin@example.com", Notify: domain.DefaultNotifyPrefs(), IntervalMinutes: 20}, ""); err != nil {
		t.Fatal(err)
	}
	e.svc.emitFor(ctx, acct.ID, "agent", "limit.daily", domain.SeverityWarning, "Daily loss limit reached again", "")
	if waiting, _ = e.svc.Outbox(ctx, e.admin, 0); len(waiting) != 0 {
		t.Fatalf("alert mailed at once although switched off %+v", waiting)
	}
	vera := e.user(t, "vera", domain.RoleOperator)
	if _, err := e.svc.PendingSummaries(ctx, vera); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator saw the summaries: %v", err)
	}
}
