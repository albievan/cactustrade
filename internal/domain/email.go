package domain

import (
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// TLS modes of an outgoing mail server.
const (
	SMTPStartTLS = "starttls" // plain connection upgraded with STARTTLS (port 587)
	SMTPTLS      = "tls"      // TLS from the first byte (port 465)
	SMTPNone     = "none"     // no encryption: only a test server on this machine or network
)

// SMTPSettings is an outgoing mail server. The password is a separate write-only secret.
type SMTPSettings struct {
	Enabled  bool
	Host     string
	Port     int
	Username string
	From     string // "cactusTrade <trader@example.com>"
	TLS      string // SMTPStartTLS | SMTPTLS | SMTPNone
}

// SMTPPreset is a provider the e-mail page can fill in.
type SMTPPreset struct {
	ID    string
	Label string
	Host  string
	Port  int
	TLS   string
}

// SMTPPresets are offered on the e-mail page; Gmail is the default (with an app password).
var SMTPPresets = []SMTPPreset{
	{ID: "gmail", Label: "Gmail", Host: "smtp.gmail.com", Port: 587, TLS: SMTPStartTLS},
	{ID: "microsoft", Label: "Outlook / Microsoft 365", Host: "smtp.office365.com", Port: 587, TLS: SMTPStartTLS},
	{ID: "custom", Label: "Custom", Port: 587, TLS: SMTPStartTLS},
}

// DefaultSMTP is what the page shows before anything is saved: Gmail, switched off.
func DefaultSMTP() SMTPSettings {
	return SMTPSettings{Host: "smtp.gmail.com", Port: 587, TLS: SMTPStartTLS}
}

// IsLocalHost reports whether host is this machine (where a password may travel unencrypted,
// as Go's SMTP client allows).
func IsLocalHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// Normalize trims the settings and fills the defaults (TLS STARTTLS, From = user name).
func (s SMTPSettings) Normalize() SMTPSettings {
	s.Host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Host)), ".")
	s.Username = strings.TrimSpace(s.Username)
	s.From = strings.TrimSpace(s.From)
	if s.TLS == "" {
		s.TLS = SMTPStartTLS
	}
	if s.From == "" && strings.Contains(s.Username, "@") {
		s.From = s.Username
	}
	return s
}

// Validate checks normalised settings. Switched-off settings may be incomplete.
func (s SMTPSettings) Validate() error {
	switch {
	case s.TLS != SMTPStartTLS && s.TLS != SMTPTLS && s.TLS != SMTPNone:
		return Invalid("tls", "must be starttls, tls or none")
	case s.Port < 0 || s.Port > 65535:
		return Invalid("port", "must be a TCP port")
	case len(s.Host) > 255 || len(s.Username) > 254 || len(s.From) > 320:
		return Invalid("host", "value too long")
	case strings.ContainsAny(s.Username+s.From, "\r\n"):
		return Invalid("from", "no line breaks")
	case ForbiddenHost(s.Host):
		return Invalid("host", "must not be a link-local or cloud metadata address")
	}
	if !s.Enabled {
		return nil
	}
	switch {
	case s.Host == "" || strings.ContainsAny(s.Host, " /:@"):
		return Invalid("host", "is required: a host name such as smtp.gmail.com")
	case s.Port == 0:
		return Invalid("port", "is required (587 with STARTTLS, 465 with TLS)")
	case s.TLS == SMTPNone && s.Username != "" && !IsLocalHost(s.Host):
		return Invalid("tls", "a password is only sent encrypted: choose STARTTLS or TLS, or leave the user name empty")
	}
	if a, err := mail.ParseAddress(s.From); err != nil || a.Address == "" {
		return Invalid("from", "must be an e-mail address, optionally with a name: cactusTrade <you@example.com>")
	}
	return nil
}

// EmailSenderWarnings says when a provider is known to send as another address than From:
// Gmail sends as the signed-in account unless From is a verified "Send mail as" alias;
// Microsoft 365 may refuse unless the mailbox may send as From. Warnings only; never nil.
func EmailSenderWarnings(s SMTPSettings) []string {
	out := []string{}
	if s.Username == "" || s.From == "" {
		return out
	}
	a, err := mail.ParseAddress(s.From)
	if err != nil || strings.EqualFold(a.Address, s.Username) {
		return out
	}
	switch s.Host {
	case "smtp.gmail.com", "smtp.googlemail.com":
		out = append(out, "Gmail sends as "+s.Username+" unless "+a.Address+
			" is a verified \"Send mail as\" address of that account (Gmail → Settings → Accounts → Send mail as).")
	case "smtp.office365.com", "smtp-mail.outlook.com":
		out = append(out, "Microsoft 365 may refuse to send as "+a.Address+
			" unless it is the mailbox's own address or "+s.Username+" has Send As permission for it.")
	}
	return out
}

// MaxEmailLen is the longest e-mail address in bytes (RFC 5321's path limit less the
// brackets).
const MaxEmailLen = 254

// ValidateEmail checks one e-mail address ("" is allowed: no address).
func ValidateEmail(field, addr string) error {
	if addr == "" {
		return nil
	}
	a, err := mail.ParseAddress(addr)
	if err != nil || a.Address != addr || len(addr) > MaxEmailLen {
		return Invalid(field, "must be one plain e-mail address, such as you@example.com")
	}
	return nil
}

// Mail is one outgoing message: a plain-text body and, optionally, attachments.
type Mail struct {
	ID      string // also the Message-ID's left part
	To      string
	Subject string
	Body    string
	// HTML is an optional HTML version of Body (R67): sent as multipart/alternative, so a
	// client that shows no HTML reads Body. "" = plain text only.
	HTML string
	// Attachments are sent as a MIME multipart/mixed message (R30: statement PDFs). At most
	// MaxMailAttachmentBytes in total, each with a safe file name and an allowed type.
	Attachments []Attachment
}

// Attachment is one file attached to a mail.
type Attachment struct {
	Filename    string // letters, digits, '.', '-' and '_' only (SafeAttachmentName)
	ContentType string // one of AttachmentTypes
	Data        []byte
}

// Attachment limits: all of one mail's attachments together, and how many.
const (
	MaxMailAttachmentBytes = 10 << 20
	MaxMailAttachments     = 60
)

// AttachmentTypes are the content types a mail may carry, by the file extension they need.
var AttachmentTypes = map[string]string{"application/pdf": ".pdf"}

// SafeAttachmentName reports whether name is a file name that needs no quoting or encoding
// in a MIME header: 1–100 ASCII letters, digits, '.', '-' or '_', not starting with '.'.
func SafeAttachmentName(name string) bool {
	if name == "" || len(name) > 100 || name[0] == '.' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !safeNameByte(name[i]) {
			return false
		}
	}
	return true
}

// safeNameByte reports whether c is an ASCII letter or digit, '.', '-' or '_'.
func safeNameByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return c == '.' || c == '-' || c == '_'
}

// ValidateAttachments checks a mail's attachments: safe names that end in their type's
// extension, allowed types, no empty file, at most MaxMailAttachments files and
// MaxMailAttachmentBytes in total.
func ValidateAttachments(as []Attachment) error {
	if len(as) > MaxMailAttachments {
		return Invalid("attachments", "too many files")
	}
	total := 0
	for _, a := range as {
		ext, ok := AttachmentTypes[a.ContentType]
		switch {
		case !ok:
			return Invalid("attachments", "unsupported file type "+a.ContentType)
		case !SafeAttachmentName(a.Filename) || !strings.HasSuffix(strings.ToLower(a.Filename), ext):
			return Invalid("attachments", "unsafe file name")
		case len(a.Data) == 0:
			return Invalid("attachments", a.Filename+" is empty")
		}
		total += len(a.Data)
		if total > MaxMailAttachmentBytes {
			return Invalid("attachments", "more than 10 MiB in total")
		}
	}
	return nil
}

// OutboxMail is a message waiting in (or delivered from) the outbox.
type OutboxMail struct {
	Mail
	CreatedAt time.Time
	NextAt    time.Time // the next attempt
	Attempts  int
	SentAt    time.Time // zero until the server accepted it
	LastError string
	// Scrub marks a mail whose body carries a one-time link (reset, invitation): the outbox
	// replaces the body with ScrubbedBody once it is sent, and with ExpiredLinkBody once it
	// is given up or its link has expired unsent (OD47).
	Scrub bool
}

// Bodies a scrubbed mail keeps in the outbox instead of its link.
const (
	ScrubbedBody    = "[link removed after sending]"
	ExpiredLinkBody = "[link removed: not sent before it expired]"
	// ExpiredLinkError is the last error of a scrubbed mail given up because its link expired.
	ExpiredLinkError = "not sent: its link expired"
)

// MaxMailAttempts: a message is given up after this many failed attempts (about a day with
// the backoff of MailRetryDelay).
const MaxMailAttempts = 10

// MailRetryDelay is the wait after the n-th failed attempt (1 min, 2, 4 … capped at 4 h).
func MailRetryDelay(attempts int) time.Duration {
	d := time.Minute
	for i := 1; i < attempts && d < 4*time.Hour; i++ {
		d *= 2
	}
	return min(d, 4*time.Hour)
}

// NotifyCategory is a kind of event a user can ask to be e-mailed about.
type NotifyCategory string

// Notification categories.
const (
	NotifyTrades    NotifyCategory = "trades"    // orders, fills, closes (buy, sell, short)
	NotifyWatchlist NotifyCategory = "watchlist" // shares added to or removed from a watchlist
	NotifyAlerts    NotifyCategory = "alerts"    // warnings and errors: kill switch, limits, failures
)

// NotifyCategories lists the categories in display order.
var NotifyCategories = []NotifyCategory{NotifyTrades, NotifyWatchlist, NotifyAlerts}

// NotifyPrefs are a user's e-mail notification choices.
type NotifyPrefs map[NotifyCategory]bool

// DefaultNotifyPrefs: trades and alerts, not watchlist changes.
func DefaultNotifyPrefs() NotifyPrefs {
	return NotifyPrefs{NotifyTrades: true, NotifyAlerts: true}
}

// CategoryOf puts an event in a notification category ("" = never e-mailed).
func CategoryOf(e Event) NotifyCategory {
	switch {
	case e.Severity == SeverityWarning || e.Severity == SeverityDanger:
		return NotifyAlerts
	case strings.HasPrefix(e.Kind, "order.") || strings.HasPrefix(e.Kind, "position.") || strings.HasPrefix(e.Kind, "trade."):
		return NotifyTrades
	case strings.HasPrefix(e.Kind, "watchlist.") || strings.HasPrefix(e.Kind, "scanner.added"):
		return NotifyWatchlist
	}
	return ""
}

// TokenPurpose is what an e-mailed one-time link is for (OD47).
type TokenPurpose string

// Token purposes.
const (
	TokenReset  TokenPurpose = "reset"  // "Forgot password": 30 minutes
	TokenInvite TokenPurpose = "invite" // a new user's invitation: 72 hours
)

// Valid reports whether p is a known purpose.
func (p TokenPurpose) Valid() bool { return p == TokenReset || p == TokenInvite }

// PasswordReset is a one-time link sent by e-mail to set a password: a password reset or an
// invitation (Purpose). Only the token's SHA-256 is kept.
type PasswordReset struct {
	TokenHash string
	UserID    string
	Purpose   TokenPurpose // TokenReset (also the stored default) or TokenInvite
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time // zero until used (single use)
}

// Password-reset policy: a link lives 30 minutes; at most 3 links per user per hour.
const (
	PasswordResetTTL       = 30 * time.Minute
	PasswordResetPerHour   = 3
	PasswordResetMinLength = 32
)

// Invitation and username-reminder policy (OD44, OD47): an invitation link lives 72 hours and
// is sent at most 3 times per user per hour; at most 3 username reminders go to one address
// per hour.
const (
	InvitationTTL           = 72 * time.Hour
	InvitationsPerHour      = 3
	UsernameReminderPerHour = 3
)

// Subjects of the account e-mails. They hold no user data (nothing to inject into a header);
// UsernameReminderSubject is also how the outbox counts reminders per address.
const (
	ResetMailSubject        = "[cactusTrade] Reset your password"
	InvitationSubject       = "[cactusTrade] You are invited: choose your password"
	UsernameReminderSubject = "[cactusTrade] Your username"
	EmailChangedSubject     = "[cactusTrade] Your e-mail address was changed"
)

// mailSignature ends every account e-mail.
const mailSignature = "\n\n— cactusTrade (software, not financial advice)"

// NamedUser is one account listed in a username reminder.
type NamedUser struct {
	Username  string
	FirstName string
	LastName  string
	Pending   bool // invited, not activated yet
}

// Named is the user as listed in a username reminder.
func (u User) Named() NamedUser {
	return NamedUser{Username: u.Username, FirstName: u.FirstName, LastName: u.LastName, Pending: u.PendingActivation}
}

// greeting opens a mail: "Hello Alice,\n\n" when a first name is set, else "Hello,\n\n".
func greeting(u User) string {
	if u.FirstName != "" {
		return "Hello " + u.FirstName + ",\n\n"
	}
	return "Hello,\n\n"
}

// humanTTL is a link's lifetime in words: "30 minutes", "72 hours", "1 hour".
func humanTTL(d time.Duration) string {
	plural := func(n int64, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return strconv.FormatInt(n, 10) + " " + unit + "s"
	}
	if d >= time.Hour && d%time.Hour == 0 {
		return plural(int64(d/time.Hour), "hour")
	}
	return plural(int64(d/time.Minute), "minute")
}

// PasswordResetMail is the "Forgot password" mail: the link (with its token) once, never a
// password.
func PasswordResetMail(u User, link string, ttl time.Duration) (subject, body string) {
	return ResetMailSubject, greeting(u) +
		"Someone (hopefully you) asked to reset the cactusTrade password of " + u.Username + ".\n\n" +
		"Choose a new password here (the link works once, for " + humanTTL(ttl) + "):\n" + link + "\n\n" +
		"If it was not you, ignore this e-mail: your password stays as it is." + mailSignature
}

// InvitationMail invites a new user to choose their password: who invited them, their
// username, and the one-time link (OD41). No password is ever in it.
func InvitationMail(u User, invitedBy, link string, ttl time.Duration) (subject, body string) {
	return InvitationSubject, greeting(u) +
		invitedBy + " has created a cactusTrade account for you.\n\n" +
		"Your username: " + u.Username + "\n\n" +
		"Choose your password here to activate the account (the link works once, for " + humanTTL(ttl) + "):\n" +
		link + "\n\n" +
		"Until you do, the account cannot sign in. If you did not expect this, ignore this e-mail " +
		"or tell " + invitedBy + "." + mailSignature
}

// UsernameReminderMail lists every account on one address (OD43): the usernames, invited
// ones marked "not activated yet", and a link to the sign-in page. It carries no token.
func UsernameReminderMail(users []NamedUser, signInURL string) (subject, body string) {
	var b strings.Builder
	b.WriteString("Hello,\n\nSomeone (hopefully you) asked which cactusTrade usernames belong to this e-mail address.\n\n")
	if len(users) == 1 {
		b.WriteString("Your username:\n")
	} else {
		b.WriteString("Your usernames:\n")
	}
	for _, u := range users {
		b.WriteString("  - " + u.Username)
		if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
			b.WriteString(" (" + n + ")")
		}
		if u.Pending {
			b.WriteString(" — not activated yet: use the link in your invitation e-mail, or ask for a new one")
		}
		b.WriteString("\n")
	}
	b.WriteString("\nSign in here:\n" + signInURL + "\n\n" +
		"If it was not you, ignore this e-mail: nothing has changed." + mailSignature)
	return UsernameReminderSubject, b.String()
}

// EmailChangedMail tells the OLD address that an account's e-mail address changed (OD42):
// who changed it, when, and the new address masked ("" = the address was removed).
func EmailChangedMail(u User, by, maskedNew string, at time.Time) (subject, body string) {
	what := "was changed to " + maskedNew
	if maskedNew == "" {
		what = "was removed"
	}
	return EmailChangedSubject, greeting(u) +
		"The e-mail address of the cactusTrade account " + u.Username + " " + what +
		" by " + by + " on " + at.UTC().Format("Mon 2 Jan 2006 15:04 MST") + ".\n\n" +
		"Mail for this account no longer comes to this address, and any open password-reset or " +
		"invitation link has stopped working.\n\n" +
		"If you did not expect this, tell your cactusTrade administrator." + mailSignature
}
