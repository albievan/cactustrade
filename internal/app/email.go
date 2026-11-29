package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// E-mail, the cactusInv way (owner's request 2026-11-23): an outgoing mail server set in the
// app (Gmail by default, with an app password), a fallback server from the deployment, an
// outbox with retries, notifications per user, and password reset by e-mail.

const (
	settingSMTP      = "email.smtp"
	credSMTPPassword = domain.CredentialName("email.smtp_password")
	mailRetention    = 30 * 24 * time.Hour
	mailBatch        = 20
)

func notifyKey(userID string) string { return "user." + userID + ".notify" }

type smtpJSON struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	From     string `json:"from"`
	TLS      string `json:"tls"`
}

// EmailSetup is the e-mail page (never the password).
type EmailSetup struct {
	Settings    domain.SMTPSettings
	PasswordSet bool
	Warnings    []string
	// Fallback describes the deployment's server ("" = none); used while the in-app
	// server is switched off.
	Fallback string
}

func (s *Service) smtpSettings(ctx context.Context) (domain.SMTPSettings, bool, error) {
	v, err := s.d.Store.Settings().Get(ctx, settingSMTP)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.DefaultSMTP(), false, nil
	}
	if err != nil {
		return domain.SMTPSettings{}, false, err
	}
	var j smtpJSON
	if err := json.Unmarshal([]byte(v), &j); err != nil {
		return domain.SMTPSettings{}, false, fmt.Errorf("stored e-mail settings are unreadable: %w", err)
	}
	return domain.SMTPSettings{Enabled: j.Enabled, Host: j.Host, Port: j.Port, Username: j.Username, From: j.From, TLS: j.TLS}, true, nil
}

func (s *Service) smtpPassword(ctx context.Context) (string, error) {
	pw, err := s.d.Secrets.Get(ctx, credSMTPPassword)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	return pw, err
}

// FallbackMail is the deployment's mail server (CACTUSTRADE_SMTP_*).
type FallbackMail struct {
	Server   domain.SMTPSettings
	Password string
	// TestMailbox marks a catch-all test mailbox (the bundled Mailpit): mail goes through it,
	// but it never reaches the user, so password reset by e-mail is off while it is the only
	// server (PLAN 7.1.15). cmd leaves it false when the deployment explicitly opts in.
	TestMailbox bool
}

func fallbackText(fb FallbackMail) string {
	t := fmt.Sprintf("%s:%d (%s)", fb.Server.Host, fb.Server.Port, fb.Server.TLS)
	if fb.TestMailbox {
		t += ", a test mailbox: password reset by e-mail is off"
	}
	return t
}

// fallback returns the deployment's mail server, if any.
func (s *Service) fallback() (FallbackMail, bool) {
	if s.d.MailFallback == nil {
		return FallbackMail{}, false
	}
	return s.d.MailFallback()
}

// EmailSetup returns the mail server configuration (admin).
func (s *Service) EmailSetup(ctx context.Context, p Principal) (EmailSetup, error) {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return EmailSetup{}, err
	}
	st, _, err := s.smtpSettings(ctx)
	if err != nil {
		return EmailSetup{}, fmt.Errorf("app.EmailSetup: %w", err)
	}
	pw, err := s.smtpPassword(ctx)
	if err != nil {
		return EmailSetup{}, fmt.Errorf("app.EmailSetup: %w", err)
	}
	out := EmailSetup{Settings: st, PasswordSet: pw != "", Warnings: domain.EmailSenderWarnings(st)}
	if fb, ok := s.fallback(); ok {
		out.Fallback = fallbackText(fb)
	}
	return out, nil
}

// SetEmailSetup saves the mail server (admin, web session; audited). password nil keeps the
// stored one, "" removes it. The stored password is never sent to another server or user:
// changing those needs the password again.
func (s *Service) SetEmailSetup(ctx context.Context, p Principal, st domain.SMTPSettings, password *string) (EmailSetup, error) {
	if err := s.llmAdmin(p); err != nil {
		return EmailSetup{}, err
	}
	st = st.Normalize()
	if err := st.Validate(); err != nil {
		return EmailSetup{}, err
	}
	cur, saved, err := s.smtpSettings(ctx)
	if err != nil {
		return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
	}
	pw, err := s.smtpPassword(ctx)
	if err != nil {
		return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
	}
	if password == nil && pw != "" && saved && (cur.Host != st.Host || cur.Username != st.Username) {
		return EmailSetup{}, domain.Invalid("password", "enter the password again: the stored one is for "+cur.Username+" at "+cur.Host)
	}
	if password != nil {
		pw = *password
		if len(pw) > 1024 || strings.ContainsAny(pw, "\r\n") {
			return EmailSetup{}, domain.Invalid("password", "at most 1024 characters, one line")
		}
	}
	if st.Enabled && st.Username != "" && pw == "" {
		return EmailSetup{}, domain.Invalid("password", "is required with a user name (for Gmail: an app password)")
	}
	if password != nil {
		if pw == "" {
			if err := s.d.Secrets.Delete(ctx, credSMTPPassword); err != nil && !errors.Is(err, domain.ErrNotFound) {
				return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
			}
		} else if err := s.d.Secrets.Put(ctx, credSMTPPassword, pw); err != nil {
			return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
		}
	}
	b, err := json.Marshal(smtpJSON{Enabled: st.Enabled, Host: st.Host, Port: st.Port, Username: st.Username, From: st.From, TLS: st.TLS})
	if err != nil {
		return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
	}
	if err := s.d.Store.Settings().Set(ctx, settingSMTP, string(b), s.d.Clock.Now().UTC()); err != nil {
		return EmailSetup{}, fmt.Errorf("app.SetEmailSetup: %w", err)
	}
	detail := fmt.Sprintf("%s:%d as %s, enabled=%t", st.Host, st.Port, st.Username, st.Enabled)
	if password != nil {
		detail += ", password changed"
	}
	s.audit(ctx, p, "email.server_updated", "email", detail)
	return s.EmailSetup(ctx, p)
}

// mailServer picks the server mail goes through: the in-app one when switched on, else the
// deployment's fallback; ok is false when there is none (mail waits in the outbox).
func (s *Service) mailServer(ctx context.Context) (domain.SMTPSettings, string, bool, error) {
	st, pw, ok, _, err := s.mailRoute(ctx)
	return st, pw, ok, err
}

// mailRoute is mailServer plus whether the server is a test mailbox that never reaches the
// user (only ever the deployment's fallback; a server set in the app is taken as real).
func (s *Service) mailRoute(ctx context.Context) (st domain.SMTPSettings, pw string, ok, testMailbox bool, err error) {
	st, _, err = s.smtpSettings(ctx)
	if err != nil {
		return domain.SMTPSettings{}, "", false, false, err
	}
	if st.Enabled {
		pw, err = s.smtpPassword(ctx)
		if err != nil {
			return domain.SMTPSettings{}, "", false, false, err
		}
		return st, pw, true, false, nil
	}
	if fb, ok := s.fallback(); ok {
		return fb.Server, fb.Password, true, fb.TestMailbox, nil
	}
	return domain.SMTPSettings{}, "", false, false, nil
}

// MailError is a failure of the mail server itself (not of the input or the database).
type MailError struct{ Err error }

func (e *MailError) Error() string { return e.Err.Error() }
func (e *MailError) Unwrap() error { return e.Err }

// SendTestEmail sends a test message straight away (not through the outbox) so the admin
// sees at once whether the server works (admin, web session; audited).
func (s *Service) SendTestEmail(ctx context.Context, p Principal, to string) error {
	if err := s.llmAdmin(p); err != nil {
		return err
	}
	to = strings.TrimSpace(to)
	if to == "" {
		return domain.Invalid("to", "enter an e-mail address")
	}
	if err := domain.ValidateEmail("to", to); err != nil {
		return err
	}
	if s.d.Mailer == nil {
		return fmt.Errorf("e-mail is not available: %w", domain.ErrUnavailable)
	}
	server, pw, ok, err := s.mailServer(ctx)
	if err != nil {
		return fmt.Errorf("app.SendTestEmail: %w", err)
	}
	if !ok {
		const msg = "No mail server: fill in the server and tick \"Use this server\""
		return &domain.MissingError{What: domain.MissingEmailServer, Msg: msg, CanFix: true, Err: domain.Invalid("enabled", msg)}
	}
	err = s.d.Mailer.Send(ctx, server, pw, domain.Mail{
		ID: s.d.Random.ID(), To: to, Subject: "cactusTrade test e-mail",
		Body: "This is a test e-mail from cactusTrade. Your mail server settings work.\n\n— cactusTrade (software, not financial advice)",
	})
	if err != nil {
		s.audit(ctx, p, "email.test_failed", "email", "to "+to)
		return &MailError{Err: err}
	}
	s.audit(ctx, p, "email.test_sent", "email", "to "+to)
	return nil
}

// enqueue puts a message in the outbox (logged, never fatal to the caller).
func (s *Service) enqueue(ctx context.Context, to, subject, body string) {
	now := s.d.Clock.Now().UTC()
	m := domain.OutboxMail{Mail: domain.Mail{ID: s.d.Random.ID(), To: to, Subject: subject, Body: body}, CreatedAt: now, NextAt: now}
	if err := s.d.Store.Outbox().Enqueue(ctx, m); err != nil {
		s.d.Log.ErrorContext(ctx, "outbox write failed", "err", err)
	}
}

// enqueueLink puts a mail carrying a one-time link in the outbox with Scrub set: its body is
// blanked once sent or once its link expires unsent (OD47). Unlike enqueue it returns the
// error, so a caller can tell the admin that an invitation was not queued. Neither logs the
// body.
func (s *Service) enqueueLink(ctx context.Context, to, subject, body string) error {
	now := s.d.Clock.Now().UTC()
	m := domain.OutboxMail{Mail: domain.Mail{ID: s.d.Random.ID(), To: to, Subject: subject, Body: body}, CreatedAt: now, NextAt: now, Scrub: true}
	if err := s.d.Store.Outbox().Enqueue(ctx, m); err != nil {
		return fmt.Errorf("outbox: %w", err)
	}
	return nil
}

// DeliverMail sends the outbox's due mail (called every few seconds by the runner). It
// returns how many were sent. Without a server nothing is tried and mail waits.
func (s *Service) DeliverMail(ctx context.Context) (int, error) {
	if s.d.Mailer == nil {
		return 0, nil
	}
	server, pw, ok, err := s.mailServer(ctx)
	if err != nil || !ok {
		return 0, err
	}
	due, err := s.d.Store.Outbox().Due(ctx, s.d.Clock.Now().UTC(), mailBatch)
	if err != nil {
		return 0, fmt.Errorf("app.DeliverMail: %w", err)
	}
	sent := 0
	for _, m := range due {
		if ctx.Err() != nil {
			return sent, ctx.Err()
		}
		if err := s.d.Mailer.Send(ctx, server, pw, m.Mail); err != nil {
			n := m.Attempts + 1
			if ferr := s.d.Store.Outbox().MarkFailed(ctx, m.ID, n, s.d.Clock.Now().UTC().Add(domain.MailRetryDelay(n)), err.Error()); ferr != nil {
				s.d.Log.ErrorContext(ctx, "outbox update failed", "id", m.ID, "err", ferr)
			}
			s.d.Log.WarnContext(ctx, "mail not sent", "id", m.ID, "attempt", n, "err", err)
			continue
		}
		// Accepted: record it. If recording fails the message could be sent again, so stop
		// this round rather than risk sending the rest twice as well.
		if err := s.d.Store.Outbox().MarkSent(ctx, m.ID, s.d.Clock.Now().UTC()); err != nil {
			return sent, fmt.Errorf("app.DeliverMail: %w", err)
		}
		sent++
	}
	return sent, nil
}

// PurgeOldMail deletes outbox entries past the retention period (called periodically). Before
// that it blanks the link of every unsent link mail that was given up or is older than the
// longest link lifetime (domain.InvitationTTL): such a mail is never sent (OD47). The count
// returned is of deleted entries only.
func (s *Service) PurgeOldMail(ctx context.Context) (int64, error) {
	if _, err := s.d.Store.Outbox().ScrubUnsent(ctx, s.d.Clock.Now().Add(-domain.InvitationTTL)); err != nil {
		return 0, fmt.Errorf("app.PurgeOldMail: %w", err)
	}
	n, err := s.d.Store.Outbox().DeleteBefore(ctx, s.d.Clock.Now().Add(-mailRetention))
	if err != nil {
		return 0, err
	}
	m, err := s.d.Store.PasswordResets().DeleteBefore(ctx, s.d.Clock.Now().Add(-24*time.Hour))
	return n + m, err
}

// Outbox lists the newest mail (admin). Bodies are returned as stored: an unsent account
// mail (password reset, invitation) still holds its one-time link until it is sent or its
// link expires (then the body is blanked, R54.3), so callers must not expose bodies; the
// HTTP adapter returns only the envelope (to, subject, times, attempts, last error).
func (s *Service) Outbox(ctx context.Context, p Principal, limit int) ([]domain.OutboxMail, error) {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.d.Store.Outbox().List(ctx, limit)
}

// ---- notifications --------------------------------------------------------------------

// NotifyPrefs returns a user's notification choices (defaults when never saved).
func (s *Service) notifyPrefs(ctx context.Context, userID string) domain.NotifyPrefs {
	v, err := s.d.Store.Settings().Get(ctx, notifyKey(userID))
	if err != nil {
		return domain.DefaultNotifyPrefs()
	}
	var m map[string]bool
	if json.Unmarshal([]byte(v), &m) != nil {
		return domain.DefaultNotifyPrefs()
	}
	out := domain.NotifyPrefs{}
	for _, c := range domain.NotifyCategories {
		out[c] = m[string(c)]
	}
	return out
}

// Profile is the caller's own e-mail address and notification choices.
type Profile struct {
	Email  string
	Notify domain.NotifyPrefs
}

// MyProfile returns the caller's e-mail and notification choices.
func (s *Service) MyProfile(ctx context.Context, p Principal) (Profile, error) {
	u, err := s.Me(ctx, p)
	if err != nil {
		return Profile{}, err
	}
	return Profile{Email: u.Email, Notify: s.notifyPrefs(ctx, u.ID)}, nil
}

// SetMyProfile changes the caller's e-mail and notification choices (web session; audited).
// A new e-mail address needs the caller's current password (PLAN 7.1.11); notification
// choices alone need none.
func (s *Service) SetMyProfile(ctx context.Context, p Principal, pr Profile, currentPassword string) (Profile, error) {
	if p.UserID == "" || p.Via != ViaSession {
		return Profile{}, domain.ErrForbidden
	}
	if p.MustChangePassword {
		return Profile{}, domain.ErrPasswordChangeRequired
	}
	pr.Email = strings.TrimSpace(pr.Email)
	if err := domain.ValidateEmail("email", pr.Email); err != nil {
		return Profile{}, err
	}
	u, err := s.d.Store.Users().Get(ctx, p.UserID)
	if err != nil {
		return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
	}
	// The address receives password-reset links: a stolen session must not be able to
	// redirect them (PLAN 7.1.11). A password sent along is always checked, so that a
	// right answer means one was verified (the HTTP limiter relies on it).
	if u.Email != pr.Email && currentPassword == "" {
		return Profile{}, domain.Invalid("currentPassword", "is needed to change the e-mail address")
	}
	if currentPassword != "" {
		ok, err := s.d.Hasher.Verify(u.PasswordHash, currentPassword)
		if err != nil {
			return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
		}
		if !ok {
			return Profile{}, domain.Invalid("currentPassword", "is not correct")
		}
	}
	if old := u.Email; old != pr.Email {
		// Open reset and invitation links went to the old address: they stop working (OD47),
		// and the old address is told (OD42). They go first (C26): if that fails the address
		// stays as it was, never a new address with the old address's links still open.
		if err := s.d.Store.PasswordResets().DeleteForUser(ctx, u.ID); err != nil {
			return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
		}
		u.Email, u.UpdatedAt = pr.Email, s.d.Clock.Now().UTC()
		if err := s.d.Store.Users().Update(ctx, u); err != nil {
			return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
		}
		s.audit(ctx, p, "user.email_changed", u.ID, "by=self old="+maskedOrNone(old)+" new="+maskedOrNone(pr.Email))
		if old != "" {
			subject, body := domain.EmailChangedMail(u, s.displayName(ctx, p), domain.MaskEmail(pr.Email), u.UpdatedAt)
			s.enqueue(ctx, old, subject, body)
		}
	}
	m := map[string]bool{}
	for _, c := range domain.NotifyCategories {
		m[string(c)] = pr.Notify[c]
	}
	b, err := json.Marshal(m)
	if err != nil {
		return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
	}
	if err := s.d.Store.Settings().Set(ctx, notifyKey(u.ID), string(b), s.d.Clock.Now().UTC()); err != nil {
		return Profile{}, fmt.Errorf("app.SetMyProfile: %w", err)
	}
	return s.MyProfile(ctx, p)
}

// notify e-mails an event to the users who can see it, have an address and asked for its
// category. System-wide events go to administrators only. Failures are logged.
func (s *Service) notify(ctx context.Context, e domain.Event) {
	cat := domain.CategoryOf(e)
	if cat == "" {
		return
	}
	var users []domain.User
	if e.AccountID == "" {
		all, err := s.d.Store.Users().List(ctx)
		if err != nil {
			s.d.Log.WarnContext(ctx, "notify: listing users failed", "err", err)
			return
		}
		for _, u := range all {
			if u.Role.Allows(domain.PermManageSettings) {
				users = append(users, u)
			}
		}
	} else {
		a, err := s.d.Store.Accounts().Get(ctx, e.AccountID)
		if err != nil {
			s.d.Log.WarnContext(ctx, "notify: account lookup failed", "account", e.AccountID, "err", err)
			return
		}
		ids := []string{a.OwnerID}
		shares, err := s.d.Store.Accounts().Shares(ctx, a.ID)
		if err != nil {
			s.d.Log.WarnContext(ctx, "notify: shares lookup failed", "account", a.ID, "err", err)
			return
		}
		for _, sh := range shares {
			ids = append(ids, sh.UserID)
		}
		for _, id := range ids {
			if u, err := s.d.Store.Users().Get(ctx, id); err == nil {
				users = append(users, u)
			}
		}
	}
	for _, u := range users {
		if u.Disabled || u.PendingActivation || u.Email == "" || !s.notifyPrefs(ctx, u.ID)[cat] {
			continue
		}
		body := e.Title + "\n"
		if e.Detail != "" {
			body += "\n" + e.Detail + "\n"
		}
		body += "\nWhen: " + e.At.Format("Mon 2 Jan 2006 15:04 MST") + "\nBy: " + e.Actor +
			"\n\nYou get this because you asked for " + string(cat) + " e-mails (Your account in cactusTrade).\n" +
			"cactusTrade is software, not financial advice — trading can lose money."
		s.enqueue(ctx, u.Email, "[cactusTrade] "+e.Title, body)
	}
}

// ---- password reset -------------------------------------------------------------------

// PasswordResetAvailable reports whether "Forgot password" can work: a public address for
// the link and a mail server that reaches the user. A test mailbox (the bundled Mailpit) does
// not, unless the deployment opted in (PLAN 7.1.15).
func (s *Service) PasswordResetAvailable(ctx context.Context) bool {
	_, msg := s.resetBlocker(ctx)
	return msg == ""
}

// resetBlocker says why account e-mails cannot work (msg "" when they can): password reset,
// username reminders and invitations all need a public address for the link and a mail
// server that reaches the user (OD45).
func (s *Service) resetBlocker(ctx context.Context) (what domain.Missing, msg string) {
	const noServer = "Account e-mails (password reset, username reminders, invitations) are not set up: an admin must set up a mail server"
	if s.cfg.PublicURL == "" {
		return domain.MissingPublicURL, "Account e-mails (password reset, username reminders, invitations) are not set up: " +
			"the server's public address (CACTUSTRADE_PUBLIC_URL) is not set"
	}
	if s.d.Mailer == nil {
		return domain.MissingEmailServer, noServer
	}
	_, _, ok, test, err := s.mailRoute(ctx)
	switch {
	case err != nil || !ok:
		return domain.MissingEmailServer, noServer
	case test:
		return domain.MissingEmailServer, "Account e-mails (password reset, username reminders, invitations) are off: " +
			"the only mail server is a test mailbox (Mailpit), which never reaches you; an admin must set up a real mail server (Setup → E-mail)"
	}
	return "", ""
}

// RequestPasswordReset e-mails a reset link when the user exists, is enabled and has an
// e-mail address. It answers the same in every case (no user enumeration) and sends at most
// domain.PasswordResetPerHour links per user per hour. The answer comes after the lookup
// alone: the matched case's count, token, mail and audit run in the background (C25), so a
// match does not take longer to answer than a miss.
func (s *Service) RequestPasswordReset(ctx context.Context, username, remoteIP string) error {
	if what, msg := s.resetBlocker(ctx); msg != "" {
		// Asked before signing in: nobody here can fix it (CanFix false); an admin can.
		return domain.MissingSetup(what, msg, fmt.Errorf("password reset by e-mail is not available: %w", domain.ErrUnavailable))
	}
	u, err := s.d.Store.Users().GetByUsername(ctx, domain.NormalizeUsername(username))
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("app.RequestPasswordReset: %w", err)
	}
	if u.Disabled || u.Email == "" {
		return nil
	}
	s.background(ctx, "password reset mail", func(ctx context.Context) error {
		return s.sendPasswordReset(ctx, u, remoteIP)
	})
	return nil
}

// sendPasswordReset is RequestPasswordReset's matched case: the hourly limit, the token, the
// scrubbed mail and the audit line. Its errors never hold the token or the link.
func (s *Service) sendPasswordReset(ctx context.Context, u domain.User, remoteIP string) error {
	s.acctMail.Lock()
	defer s.acctMail.Unlock()
	now := s.d.Clock.Now().UTC()
	n, err := s.d.Store.PasswordResets().CountSince(ctx, u.ID, domain.TokenReset, now.Add(-time.Hour))
	if err != nil {
		return fmt.Errorf("app.RequestPasswordReset: %w", err)
	}
	if n >= domain.PasswordResetPerHour {
		return nil
	}
	token := s.d.Random.Token()
	if err := s.d.Store.PasswordResets().Create(ctx, domain.PasswordReset{
		TokenHash: hashToken(token), UserID: u.ID, Purpose: domain.TokenReset, CreatedAt: now, ExpiresAt: now.Add(domain.PasswordResetTTL),
	}); err != nil {
		return fmt.Errorf("app.RequestPasswordReset: %w", err)
	}
	link := strings.TrimRight(s.cfg.PublicURL, "/") + "/reset-password#token=" + token
	subject, body := domain.PasswordResetMail(u, link, domain.PasswordResetTTL)
	if err := s.enqueueLink(ctx, u.Email, subject, body); err != nil {
		// The same answer as when it works (no user enumeration); the link is not logged.
		s.d.Log.ErrorContext(ctx, "reset mail not queued", "user", u.ID, "err", err)
	}
	s.audit(ctx, Principal{UserID: u.ID, Username: u.Username, RemoteIP: remoteIP}, "auth.password_reset_requested", u.ID, "")
	return nil
}

// ResetPassword sets a new password with a one-time link's token (a reset or an invitation):
// the link is used up, every link and session of the user ends, and the default-password
// flag clears. Either purpose activates an invited user (OD47); an invitation link for a user
// who is already active is refused as used.
func (s *Service) ResetPassword(ctx context.Context, token, next, remoteIP string) error {
	if len(token) < domain.PasswordResetMinLength || len(token) > 256 {
		return domain.Invalid("token", "the link is not valid (ask for a new one)")
	}
	h := hashToken(token)
	r, err := s.d.Store.PasswordResets().Get(ctx, h)
	now := s.d.Clock.Now().UTC()
	if err != nil || !r.UsedAt.IsZero() || !now.Before(r.ExpiresAt) {
		return domain.Invalid("token", "the link has expired or was already used (ask for a new one)")
	}
	u, err := s.d.Store.Users().Get(ctx, r.UserID)
	if err != nil || u.Disabled {
		return domain.Invalid("token", "the link is not valid (ask for a new one)")
	}
	if r.Purpose == domain.TokenInvite && !u.PendingActivation {
		return domain.Invalid("token", "the link was already used: the account is active, so sign in (or use \"Forgot password\")")
	}
	if err := domain.ValidatePassword(next, u.Username); err != nil {
		return err
	}
	if err := s.d.Store.PasswordResets().Use(ctx, h, now); err != nil {
		return domain.Invalid("token", "the link has expired or was already used (ask for a new one)")
	}
	hash, err := s.d.Hasher.Hash(next)
	if err != nil {
		return fmt.Errorf("app.ResetPassword: %w", err)
	}
	action := "auth.password_reset"
	if r.Purpose == domain.TokenInvite {
		action = "auth.activated"
	}
	// Only the password columns, only while the user is enabled (C27): an admin's change made
	// while the hash was computed (disable, role, e-mail) is kept, and a user disabled
	// meanwhile gets no password from the link.
	ok, err := s.d.Store.Users().SetPassword(ctx, u.ID, hash, now)
	if err != nil {
		return fmt.Errorf("app.ResetPassword: %w", err)
	}
	if !ok {
		return domain.Invalid("token", "the link is not valid (ask for a new one)")
	}
	if err := s.d.Store.Sessions().DeleteForUser(ctx, u.ID); err != nil {
		return fmt.Errorf("app.ResetPassword: %w", err)
	}
	if err := s.d.Store.PasswordResets().DeleteForUser(ctx, u.ID); err != nil {
		return fmt.Errorf("app.ResetPassword: %w", err)
	}
	s.audit(ctx, Principal{UserID: u.ID, Username: u.Username, RemoteIP: remoteIP}, action, u.ID, "")
	return nil
}

// RequestUsernameReminder e-mails the usernames on an address (OD43, OD44): one mail to that
// address listing every enabled user on it (invited ones marked not activated yet) with a
// link to the sign-in page, never a token. It answers the same whether 0, 1 or many users
// match, and sends at most domain.UsernameReminderPerHour reminders to an address per hour
// (counted from the outbox, so the limit lasts across restarts and replicas). As with a
// password reset, the answer comes after the lookup alone; the rest runs in the background.
func (s *Service) RequestUsernameReminder(ctx context.Context, email, remoteIP string) error {
	if what, msg := s.resetBlocker(ctx); msg != "" {
		// Asked before signing in: nobody here can fix it (CanFix false); an admin can.
		return domain.MissingSetup(what, msg, fmt.Errorf("username reminders by e-mail are not available: %w", domain.ErrUnavailable))
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return domain.Invalid("email", "enter your e-mail address")
	}
	if err := domain.ValidateEmail("email", email); err != nil {
		return err
	}
	users, err := s.d.Store.Users().ListByEmail(ctx, email)
	if err != nil {
		return fmt.Errorf("app.RequestUsernameReminder: %w", err)
	}
	var found []domain.User
	var named []domain.NamedUser
	for _, u := range users {
		if !u.Disabled {
			found, named = append(found, u), append(named, u.Named())
		}
	}
	if len(found) == 0 {
		return nil
	}
	s.background(ctx, "username reminder mail", func(ctx context.Context) error {
		return s.sendUsernameReminder(ctx, email, found, named, remoteIP)
	})
	return nil
}

// sendUsernameReminder is RequestUsernameReminder's matched case (C25): the hourly limit per
// address, the mail and one audit line per user found.
func (s *Service) sendUsernameReminder(ctx context.Context, email string, found []domain.User, named []domain.NamedUser, remoteIP string) error {
	s.acctMail.Lock()
	defer s.acctMail.Unlock()
	n, err := s.d.Store.Outbox().CountTo(ctx, email, domain.UsernameReminderSubject, s.d.Clock.Now().UTC().Add(-time.Hour))
	if err != nil {
		return fmt.Errorf("app.RequestUsernameReminder: %w", err)
	}
	if n >= domain.UsernameReminderPerHour {
		return nil
	}
	subject, body := domain.UsernameReminderMail(named, strings.TrimRight(s.cfg.PublicURL, "/")+"/")
	// To the address as stored (it matched without case): the one the users gave.
	s.enqueue(ctx, found[0].Email, subject, body)
	for _, u := range found {
		s.audit(ctx, Principal{RemoteIP: remoteIP}, "auth.username_reminder_sent", u.ID, "")
	}
	return nil
}
