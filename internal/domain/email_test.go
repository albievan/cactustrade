package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSMTPSettings(t *testing.T) {
	ok := SMTPSettings{Enabled: true, Host: " SMTP.Gmail.com. ", Port: 587, Username: " me@gmail.com "}.Normalize()
	if ok.Host != "smtp.gmail.com" || ok.TLS != SMTPStartTLS || ok.From != "me@gmail.com" || ok.Validate() != nil {
		t.Fatalf("normalised = %+v (%v)", ok, ok.Validate())
	}
	if d := DefaultSMTP(); d.Enabled || d.Host != "smtp.gmail.com" || d.Validate() != nil {
		t.Fatalf("default = %+v", d)
	}
	cases := map[string]SMTPSettings{
		"tls":           {TLS: "ssl"},
		"port":          {TLS: SMTPTLS, Port: 70000},
		"long":          {TLS: SMTPTLS, Host: strings.Repeat("h", 300)},
		"newline":       {TLS: SMTPTLS, From: "a@b.c\r\nBcc: x@y.z"},
		"host":          {Enabled: true, TLS: SMTPTLS, Port: 465, From: "a@b.c"},
		"host with url": {Enabled: true, TLS: SMTPTLS, Host: "smtp://x", Port: 465, From: "a@b.c"},
		"no port":       {Enabled: true, TLS: SMTPTLS, Host: "x", From: "a@b.c"},
		"plain pw":      {Enabled: true, TLS: SMTPNone, Host: "mail.example", Port: 25, Username: "u", From: "a@b.c"},
		"from":          {Enabled: true, TLS: SMTPTLS, Host: "x", Port: 465, From: "not an address"},
	}
	for name, c := range cases {
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a password over plain text is fine to this machine; switched off may be incomplete
	if err := (SMTPSettings{Enabled: true, TLS: SMTPNone, Host: "localhost", Port: 1025, Username: "u", From: "a@b.c"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (SMTPSettings{TLS: SMTPStartTLS}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestEmailSenderWarnings(t *testing.T) {
	g := SMTPSettings{Host: "smtp.gmail.com", Username: "me@gmail.com", From: "Bot <bot@example.com>"}
	if w := EmailSenderWarnings(g); len(w) != 1 || !strings.Contains(w[0], "Gmail") {
		t.Fatalf("gmail = %v", w)
	}
	m := g
	m.Host = "smtp.office365.com"
	if w := EmailSenderWarnings(m); len(w) != 1 || !strings.Contains(w[0], "Microsoft") {
		t.Fatalf("microsoft = %v", w)
	}
	for _, s := range []SMTPSettings{
		{Host: "smtp.gmail.com", Username: "me@gmail.com", From: "Me <ME@gmail.com>"},
		{Host: "smtp.gmail.com", From: "x@y.z"},
		{Host: "smtp.gmail.com", Username: "u", From: "bad"},
		{Host: "mail.example", Username: "u@x.y", From: "a@b.c"},
	} {
		if w := EmailSenderWarnings(s); w == nil || len(w) != 0 {
			t.Errorf("%+v warned %v", s, w)
		}
	}
}

func TestValidateEmailAndRetry(t *testing.T) {
	for _, a := range []string{"", "a@b.co"} {
		if err := ValidateEmail("e", a); err != nil {
			t.Errorf("%q: %v", a, err)
		}
	}
	for _, a := range []string{"x", "Name <a@b.co>", "a@b.co, c@d.co", strings.Repeat("a", 250) + "@b.co"} {
		if err := ValidateEmail("e", a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", a)
		}
	}
	want := []time.Duration{time.Minute, time.Minute, 2 * time.Minute, 4 * time.Minute}
	for i, w := range want {
		if got := MailRetryDelay(i); got != w {
			t.Errorf("delay(%d) = %v, want %v", i, got, w)
		}
	}
	if MailRetryDelay(50) != 4*time.Hour {
		t.Error("delay not capped")
	}
}

func TestCategoryOf(t *testing.T) {
	cases := map[NotifyCategory]Event{
		NotifyAlerts:    {Kind: "order.rejected", Severity: SeverityDanger},
		NotifyTrades:    {Kind: "order.filled", Severity: SeverityInfo},
		NotifyWatchlist: {Kind: "scanner.added", Severity: SeverityInfo},
		"":              {Kind: "system.restart", Severity: SeverityInfo},
	}
	for want, e := range cases {
		if got := CategoryOf(e); got != want {
			t.Errorf("%s: %q, want %q", e.Kind, got, want)
		}
	}
	if CategoryOf(Event{Kind: "x", Severity: SeverityWarning}) != NotifyAlerts || CategoryOf(Event{Kind: "position.closed"}) != NotifyTrades ||
		CategoryOf(Event{Kind: "watchlist.added"}) != NotifyWatchlist || CategoryOf(Event{Kind: "trade.x"}) != NotifyTrades {
		t.Error("categories")
	}
	if d := DefaultNotifyPrefs(); !d[NotifyTrades] || d[NotifyWatchlist] || !d[NotifyAlerts] {
		t.Errorf("defaults = %v", d)
	}
}

func TestLLMProfile(t *testing.T) {
	p := LLMProfile{LLMConfig: LLMConfig{Provider: "openai", Model: " gpt "}}.Normalize()
	if p.Name != "OpenAI · gpt" || p.Model != "gpt" || p.Validate() != nil {
		t.Fatalf("normalised = %+v", p)
	}
	if n := (LLMProfile{LLMConfig: LLMConfig{Provider: "anthropic"}}).Normalize(); n.Name != "Anthropic (Claude)" {
		t.Fatalf("anthropic name = %q", n.Name)
	}
	if n := (LLMProfile{LLMConfig: LLMConfig{Provider: "nope"}}).Normalize(); n.Name != "" || n.Validate() == nil {
		t.Fatal("unknown provider")
	}
	for _, name := range []string{strings.Repeat("n", 81), "a\x01b"} {
		if err := (LLMProfile{Name: name, LLMConfig: p.LLMConfig}).Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", name)
		}
	}
	if LLMKeyName("abc") != "llm.abc.api_key" {
		t.Fatal("key name")
	}
}

func TestTokenPurpose(t *testing.T) {
	if !TokenReset.Valid() || !TokenInvite.Valid() || TokenPurpose("").Valid() || TokenPurpose("other").Valid() {
		t.Fatal("purpose validity")
	}
	if InvitationTTL != 72*time.Hour || InvitationsPerHour != 3 || UsernameReminderPerHour != 3 {
		t.Fatal("invitation policy")
	}
}

func TestHumanTTL(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Minute, "30 minutes"},
		{time.Minute, "1 minute"},
		{time.Hour, "1 hour"},
		{72 * time.Hour, "72 hours"},
		{90 * time.Minute, "90 minutes"},
	}
	for _, tt := range tests {
		if got := humanTTL(tt.d); got != tt.want {
			t.Errorf("humanTTL(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

// accountMailChecks are true of every account e-mail: a fixed subject without line breaks,
// no password, and the signature.
func accountMailChecks(t *testing.T, subject, body, wantSubject string) {
	t.Helper()
	if subject != wantSubject || strings.ContainsAny(subject, "\r\n") {
		t.Errorf("subject = %q, want %q", subject, wantSubject)
	}
	if strings.Contains(body, secretPassword) || strings.Contains(strings.ToLower(body), "your password is") {
		t.Errorf("body holds a password:\n%s", body)
	}
	if !strings.HasSuffix(body, "not financial advice)") {
		t.Errorf("body without signature:\n%s", body)
	}
}

const secretPassword = "correct horse battery staple"

func TestAccountMails(t *testing.T) {
	const link = "https://trader.example/x#token=abcdef0123456789"
	named := User{Username: "alice", FirstName: "Alice", LastName: "Smith", PasswordHash: secretPassword}
	unnamed := User{Username: "bob", PasswordHash: secretPassword}
	at := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)

	tests := []struct {
		name        string
		build       func() (string, string)
		wantSubject string
		want        []string // each must appear
		once        []string // each must appear exactly once
		not         []string // none may appear
	}{
		{
			name:        "reset named",
			build:       func() (string, string) { return PasswordResetMail(named, link, PasswordResetTTL) },
			wantSubject: ResetMailSubject,
			want:        []string{"Hello Alice,", "password of alice", "30 minutes"},
			once:        []string{link},
		},
		{
			name:        "reset unnamed",
			build:       func() (string, string) { return PasswordResetMail(unnamed, link, PasswordResetTTL) },
			wantSubject: ResetMailSubject,
			want:        []string{"Hello,", "password of bob"},
			once:        []string{link},
			not:         []string{"Hello ,"},
		},
		{
			name:        "invitation",
			build:       func() (string, string) { return InvitationMail(named, "admin", link, InvitationTTL) },
			wantSubject: InvitationSubject,
			want:        []string{"Hello Alice,", "admin has created", "Your username: alice", "72 hours", "tell admin"},
			once:        []string{link},
		},
		{
			name: "username reminder one",
			build: func() (string, string) {
				return UsernameReminderMail([]NamedUser{named.Named()}, "https://trader.example/")
			},
			wantSubject: UsernameReminderSubject,
			want:        []string{"Your username:\n", "  - alice (Alice Smith)\n", "https://trader.example/"},
			not:         []string{"not activated", "token="},
		},
		{
			name: "username reminder two, one pending",
			build: func() (string, string) {
				return UsernameReminderMail([]NamedUser{
					{Username: "bob"},
					{Username: "bob2", FirstName: "Bob", Pending: true},
				}, "https://trader.example/")
			},
			wantSubject: UsernameReminderSubject,
			want:        []string{"Your usernames:\n", "  - bob\n", "  - bob2 (Bob) — not activated yet"},
			once:        []string{"not activated yet", "https://trader.example/"},
			not:         []string{"token="},
		},
		{
			name:        "e-mail changed",
			build:       func() (string, string) { return EmailChangedMail(named, "admin", "n***@example.org", at) },
			wantSubject: EmailChangedSubject,
			want: []string{
				"Hello Alice,", "account alice was changed to n***@example.org", "by admin",
				"Sat 28 Nov 2026 09:30 UTC", "link has stopped working",
			},
		},
		{
			name:        "e-mail removed",
			build:       func() (string, string) { return EmailChangedMail(unnamed, "bob", "", at) },
			wantSubject: EmailChangedSubject,
			want:        []string{"Hello,", "account bob was removed by bob"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			subject, body := tt.build()
			accountMailChecks(t, subject, body, tt.wantSubject)
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("body lacks %q:\n%s", w, body)
				}
			}
			for _, w := range tt.once {
				if n := strings.Count(body, w); n != 1 {
					t.Errorf("%q appears %d times:\n%s", w, n, body)
				}
			}
			for _, w := range tt.not {
				if strings.Contains(body, w) {
					t.Errorf("body holds %q:\n%s", w, body)
				}
			}
		})
	}
	if n := named.Named(); n.Username != "alice" || n.FirstName != "Alice" || n.LastName != "Smith" || n.Pending {
		t.Fatalf("Named = %+v", n)
	}
	if n := (User{Username: "p", PendingActivation: true}).Named(); !n.Pending {
		t.Fatal("pending not carried")
	}
}
