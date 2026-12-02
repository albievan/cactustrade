package httpapi

import (
	"errors"
	"net/http"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

func toEmailSetup(e app.EmailSetup) EmailSetup {
	out := EmailSetup{
		Enabled: e.Settings.Enabled, Host: e.Settings.Host, Port: e.Settings.Port, Username: e.Settings.Username,
		From: e.Settings.From, Tls: e.Settings.TLS, PasswordSet: e.PasswordSet, Warnings: e.Warnings,
		Fallback: e.Fallback, Presets: make([]SmtpPreset, 0, len(domain.SMTPPresets)),
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	for _, p := range domain.SMTPPresets {
		out.Presets = append(out.Presets, SmtpPreset{Id: p.ID, Label: p.Label, Host: p.Host, Port: p.Port, Tls: p.TLS})
	}
	return out
}

// GetEmailSetup returns the mail server.
func (s *Server) GetEmailSetup(w http.ResponseWriter, r *http.Request) {
	e, err := s.svc.EmailSetup(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toEmailSetup(e))
}

// SetEmailSetup stores the mail server.
func (s *Server) SetEmailSetup(w http.ResponseWriter, r *http.Request) {
	var req EmailSetupInput
	if !decode(w, r, &req) {
		return
	}
	st := domain.SMTPSettings{Enabled: req.Enabled, Host: req.Host, Port: req.Port, Username: req.Username, From: req.From, TLS: string(req.Tls)}
	e, err := s.svc.SetEmailSetup(r.Context(), state(r).principal, st, req.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toEmailSetup(e))
}

// SendTestEmail sends a test message now.
func (s *Server) SendTestEmail(w http.ResponseWriter, r *http.Request) {
	var req TestEmailRequest
	if !decode(w, r, &req) {
		return
	}
	if err := s.svc.SendTestEmail(r.Context(), state(r).principal, req.To); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListOutbox lists the mail waiting to be sent (R73).
func (s *Server) ListOutbox(w http.ResponseWriter, r *http.Request) {
	ms, err := s.svc.Outbox(r.Context(), state(r).principal, 100)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]OutboxMail, 0, len(ms))
	for _, m := range ms {
		o := OutboxMail{Id: m.ID, To: m.To, Subject: m.Subject, CreatedAt: m.CreatedAt, NextAt: m.NextAt, Attempts: m.Attempts, LastError: m.LastError}
		if !m.SentAt.IsZero() {
			o.SentAt = ptr(m.SentAt)
		}
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, out)
}

// ListPendingSummaries lists the summary e-mails being gathered (R73).
func (s *Server) ListPendingSummaries(w http.ResponseWriter, r *http.Request) {
	ps, err := s.svc.PendingSummaries(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]PendingSummary, 0, len(ps))
	for _, p := range ps {
		out = append(out, PendingSummary{Username: p.Username, Email: p.Email, IntervalMinutes: p.IntervalMinutes, Queued: p.Queued, NextAt: p.NextAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func toProfile(p app.Profile) Profile {
	return Profile{Email: p.Email, Notify: NotifyPrefs{
		Trades: p.Notify[domain.NotifyTrades], Watchlist: p.Notify[domain.NotifyWatchlist], Alerts: p.Notify[domain.NotifyAlerts],
	}, NotifyIntervalMinutes: p.IntervalMinutes, AlertsAtOnce: p.AlertsAtOnce}
}

// GetMyProfile returns the caller's e-mail and notification choices.
func (s *Server) GetMyProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.svc.MyProfile(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProfile(p))
}

// SetMyProfile changes the caller's e-mail and notification choices. A current password sent
// along (needed for a new e-mail address, PLAN 7.1.11) is limited like a sign-in.
func (s *Server) SetMyProfile(w http.ResponseWriter, r *http.Request) {
	var req ProfileInput
	if !decode(w, r, &req) {
		return
	}
	if n := req.NotifyIntervalMinutes; n != nil && *n < domain.MinNotifyInterval { // absent = the default; 0 sent is wrong
		s.fail(w, r, domain.ValidateNotifyInterval(*n))
		return
	}
	st := state(r)
	pw := deref(req.CurrentPassword)
	if pw != "" && !s.signInAttempt(w, r, st.ip, st.principal.Username) {
		return
	}
	p, err := s.svc.SetMyProfile(r.Context(), st.principal, app.Profile{Email: req.Email, Notify: domain.NotifyPrefs{
		domain.NotifyTrades: req.Notify.Trades, domain.NotifyWatchlist: req.Notify.Watchlist, domain.NotifyAlerts: req.Notify.Alerts,
	}, IntervalMinutes: intOr0(req.NotifyIntervalMinutes), AlertsAtOnce: req.AlertsAtOnce != nil && *req.AlertsAtOnce}, pw)
	if pw != "" {
		switch {
		case err == nil:
			s.limiter.Success(st.ip, st.principal.Username)
		case !isWrongPassword(err):
			s.limiter.Refund(st.ip, st.principal.Username)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProfile(p))
}

// maxResetUsernameLen is PasswordResetRequest.username's maxLength in the contract.
const maxResetUsernameLen = 64

// RequestPasswordReset e-mails a reset link. Requests are limited per address and per user
// name in their own buckets: they never count as failed sign-ins (PLAN 7.1.5).
func (s *Server) RequestPasswordReset(w http.ResponseWriter, r *http.Request) {
	var req PasswordResetRequest
	if !decode(w, r, &req) {
		return
	}
	ip := state(r).ip
	// The contract's maxLength, enforced before the limiter so its keys stay bounded (C28).
	// No username is that long (domain.ValidateUsername: at most 32), so the 400 tells
	// nothing about who exists.
	if len(req.Username) > maxResetUsernameLen {
		s.fail(w, r, domain.Invalid("username", "is too long"))
		return
	}
	if ok, wait := s.limiter.ResetRequest(ip, domain.NormalizeUsername(req.Username)); !ok {
		tooMany(w, r, wait)
		return
	}
	if err := s.svc.RequestPasswordReset(r.Context(), req.Username, ip); err != nil {
		s.failAnonymousMail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// RequestUsernameReminder e-mails every username on an address to it. The answer is the same
// whether or not anyone matched (PLAN R54, OD44). Requests are limited per address of the
// caller and per e-mail address in their own buckets: never failed sign-ins.
func (s *Server) RequestUsernameReminder(w http.ResponseWriter, r *http.Request) {
	var req UsernameReminderRequest
	if !decode(w, r, &req) {
		return
	}
	ip := state(r).ip
	// The contract's maxLength (no valid address is longer), enforced before the limiter so
	// its keys stay bounded (C28).
	if len(req.Email) > domain.MaxEmailLen {
		s.fail(w, r, domain.Invalid("email", "must be one plain e-mail address, such as you@example.com"))
		return
	}
	if ok, wait := s.limiter.ReminderRequest(ip, req.Email); !ok {
		tooMany(w, r, wait)
		return
	}
	if err := s.svc.RequestUsernameReminder(r.Context(), req.Email, ip); err != nil {
		s.failAnonymousMail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// accountMailOff is the only text a caller who is not signed in gets when account e-mails
// are not set up: no setup detail before sign-in (PLAN R54, OD45, C19). Admins read the
// reason in GET /api/v1/users/account-mail.
const accountMailOff = "E-mail help is not set up on this server; ask an administrator"

// failAnonymousMail is fail for the anonymous mail requests (password reset, username
// reminder): a missing setup becomes a generic 503 without `missing`, `canFix` or the
// reason; every other error is mapped as usual.
func (s *Server) failAnonymousMail(w http.ResponseWriter, r *http.Request, err error) {
	if _, ok := errors.AsType[*domain.MissingError](err); ok {
		s.log.WarnContext(r.Context(), "account e-mails not set up", "path", r.URL.Path, "err", err)
		writeProblem(w, r, http.StatusServiceUnavailable, "Unavailable", accountMailOff, "")
		return
	}
	s.fail(w, r, err)
}

// ConfirmPasswordReset sets a new password with a link's token: a reset link, or an
// invitation's (activation, PLAN R54). Bad tokens are limited per address only (PLAN 7.1.5).
func (s *Server) ConfirmPasswordReset(w http.ResponseWriter, r *http.Request) {
	var req PasswordResetConfirm
	if !decode(w, r, &req) {
		return
	}
	ip := state(r).ip
	if ok, wait := s.limiter.Allowed(confirmIP, ip); !ok {
		tooMany(w, r, wait)
		return
	}
	err := s.svc.ResetPassword(r.Context(), req.Token, req.Password, ip)
	var ve *domain.ValidationError
	if errors.As(err, &ve) && ve.Field == "token" {
		s.limiter.Failed(confirmIP, ip)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// intOr0 is *p, or 0 when absent.
func intOr0(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
