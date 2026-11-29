package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// strictHasher is the fake hasher, but like argon2id it refuses to verify against something
// that is not a hash (an invited user's empty hash): a pending sign-in must never reach it.
type strictHasher struct{ fakes.Hasher }

func (h strictHasher) Verify(hash, p string) (bool, error) {
	if !strings.HasPrefix(hash, "h:") {
		return false, errors.New("not a hash")
	}
	return h.Hasher.Verify(hash, p)
}

// withAccountMail is withMail with account e-mails working: a public address and a real
// mail server switched on in the app.
func withAccountMail(t *testing.T) (*env, *fakes.Mailer) {
	t.Helper()
	e, m := withMail(t)
	e.svc.cfg.PublicURL = "https://trader.example/"
	if _, err := e.svc.SetEmailSetup(context.Background(), e.admin, gmail(true), sp("pw")); err != nil {
		t.Fatal(err)
	}
	return e, m
}

// outboxTo is the outbox's mail to one address with one subject, newest first.
func outboxTo(t *testing.T, e *env, to, subject string) []domain.OutboxMail {
	t.Helper()
	all, err := e.store.Outbox().List(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.OutboxMail
	for _, m := range all {
		if domain.SameEmail(m.To, to) && m.Subject == subject {
			out = append(out, m)
		}
	}
	return out
}

// linkToken is the token of the link with this prefix in a mail body ("" when none).
func linkToken(body, prefix string) string {
	i := strings.Index(body, prefix)
	if i < 0 {
		return ""
	}
	return strings.Fields(body[i+len(prefix):])[0]
}

// auditFor is the audit entries of one action, newest first.
func auditFor(t *testing.T, e *env, action string) []domain.AuditEntry {
	t.Helper()
	all, err := e.store.Audit().List(context.Background(), 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.AuditEntry
	for _, a := range all {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

// invite creates an invited user (account mail must be on) and returns them and their token.
func invite(t *testing.T, e *env, username, email string, role domain.Role) (domain.User, string) {
	t.Helper()
	u, err := e.svc.CreateUser(context.Background(), e.admin, NewUser{
		Username: username, FirstName: "Ivy", LastName: "Invited", Email: email, Role: role,
	})
	if err != nil {
		t.Fatal(err)
	}
	ms := outboxTo(t, e, email, domain.InvitationSubject)
	if len(ms) == 0 {
		t.Fatal("no invitation queued")
	}
	return u, linkToken(ms[0].Body, "/activate#token=")
}

// TestCreateUser is R54.4: names required, a password or an invitation (OD41, OD48).
func TestCreateUser(t *testing.T) {
	tests := []struct {
		name       string
		publicURL  bool
		server     bool
		apiKey     bool
		nu         NewUser
		wantErr    error
		wantField  string
		wantReason string // part of the refusal
		wantInvite bool
	}{
		{
			name: "with a password", publicURL: true, server: true,
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Email: "vera@example.com", Password: "vera password!", Role: domain.RoleOperator},
		},
		{
			name: "with a password, no e-mail, mail off",
			nu:   NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "invitation", publicURL: true, server: true, wantInvite: true,
			nu: NewUser{Username: " Vera ", FirstName: " Vera ", LastName: "Smit", Email: " vera@example.com ", Role: domain.RoleOperator},
		},
		{
			name: "no password, no e-mail", publicURL: true, server: true, wantErr: domain.ErrInvalid, wantField: "password", wantReason: "no e-mail address",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Role: domain.RoleViewer},
		},
		{
			name: "no password, no public address", server: true, wantErr: domain.ErrInvalid, wantField: "password", wantReason: "CACTUSTRADE_PUBLIC_URL",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Email: "vera@example.com", Role: domain.RoleViewer},
		},
		{
			name: "no password, no mail server", publicURL: true, wantErr: domain.ErrInvalid, wantField: "password", wantReason: "no mail server",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Email: "vera@example.com", Role: domain.RoleViewer},
		},
		{
			name: "no first name", publicURL: true, server: true, wantErr: domain.ErrInvalid, wantField: "firstName",
			nu: NewUser{Username: "vera", LastName: "Smit", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "no last name", wantErr: domain.ErrInvalid, wantField: "lastName",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "  ", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "a line break in a name", wantErr: domain.ErrInvalid, wantField: "firstName",
			nu: NewUser{Username: "vera", FirstName: "Vera\r\nBcc: x@evil.example", LastName: "Smit", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "a bad e-mail address", wantErr: domain.ErrInvalid, wantField: "email",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Email: "vera at example", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "a weak password", wantErr: domain.ErrInvalid, wantField: "password",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Password: "short", Role: domain.RoleViewer},
		},
		{
			name: "a bad username", wantErr: domain.ErrInvalid, wantField: "username",
			nu: NewUser{Username: "-", FirstName: "Vera", LastName: "Smit", Password: "vera password!", Role: domain.RoleViewer},
		},
		{
			name: "a bad role", wantErr: domain.ErrInvalid, wantField: "role",
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Password: "vera password!", Role: "god"},
		},
		{
			name: "an API key", apiKey: true, publicURL: true, server: true, wantErr: domain.ErrForbidden,
			nu: NewUser{Username: "vera", FirstName: "Vera", LastName: "Smit", Email: "vera@example.com", Role: domain.RoleViewer},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withMail(t)
			if tt.publicURL {
				e.svc.cfg.PublicURL = "https://trader.example/"
			}
			if tt.server {
				if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw")); err != nil {
					t.Fatal(err)
				}
			}
			p := e.admin
			if tt.apiKey {
				p.Via, p.APIKeyID = ViaAPIKey, "key-1"
			}
			before, _ := e.store.Outbox().List(ctx, 200)
			u, err := e.svc.CreateUser(ctx, p, tt.nu)
			if tt.wantErr != nil {
				var ve *domain.ValidationError
				if !errors.Is(err, tt.wantErr) || (tt.wantField != "" && (!errors.As(err, &ve) || ve.Field != tt.wantField)) ||
					!strings.Contains(err.Error(), tt.wantReason) {
					t.Fatalf("err = %v, want %v on %q naming %q", err, tt.wantErr, tt.wantField, tt.wantReason)
				}
				if n, _ := e.store.Users().Count(ctx); n != 1 {
					t.Fatalf("a refused user was stored (%d users)", n)
				}
				if after, _ := e.store.Outbox().List(ctx, 200); len(after) != len(before) {
					t.Fatal("a refused user was mailed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.store.Users().Get(ctx, u.ID)
			if err != nil || got.Username != "vera" || got.FirstName != "Vera" || got.LastName != "Smit" || got.PendingActivation != tt.wantInvite {
				t.Fatalf("stored = %+v %v", got, err)
			}
			creates := auditFor(t, e, "user.create")
			if len(creates) != 1 || strings.Contains(creates[0].Details, "invite=sent") != tt.wantInvite {
				t.Fatalf("audit user.create = %+v", creates)
			}
			mails := outboxTo(t, e, "vera@example.com", domain.InvitationSubject)
			if !tt.wantInvite {
				if got.PasswordHash == "" || len(mails) != 0 || len(auditFor(t, e, "user.invitation_sent")) != 0 {
					t.Fatalf("a user with a password: hash %q, %d invitations", got.PasswordHash, len(mails))
				}
				if _, err := e.svc.Login(ctx, "vera", tt.nu.Password, ""); err != nil {
					t.Fatalf("login: %v", err)
				}
				return
			}
			if got.PasswordHash != "" || got.Email != "vera@example.com" {
				t.Fatalf("an invited user = %+v", got)
			}
			if len(mails) != 1 || !mails[0].Scrub {
				t.Fatalf("invitation mails = %+v", mails)
			}
			body := mails[0].Body
			token := linkToken(body, "https://trader.example/activate#token=")
			if token == "" || strings.Count(body, token) != 1 || strings.Contains(body, hashToken(token)) ||
				!strings.Contains(body, "Your username: vera") || !strings.Contains(body, "Hello Vera,") {
				t.Fatalf("invitation body = %q", body)
			}
			r, err := e.store.PasswordResets().Get(ctx, hashToken(token))
			if err != nil || r.UserID != u.ID || r.Purpose != domain.TokenInvite || !r.ExpiresAt.Equal(e.clock.T.UTC().Add(domain.InvitationTTL)) {
				t.Fatalf("stored invitation = %+v %v", r, err)
			}
			sent := auditFor(t, e, "user.invitation_sent")
			if len(sent) != 1 || sent[0].Target != u.ID || strings.Contains(sent[0].Details, "vera@example.com") || strings.Contains(sent[0].Details, token) {
				t.Fatalf("audit user.invitation_sent = %+v", sent)
			}
		})
	}
}

// TestPendingUserCannotSignIn: an invited user is answered like a wrong password, through
// the dummy hash (never their empty one), and audited as a failed sign-in.
func TestPendingUserCannotSignIn(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)
	e.svc.d.Hasher = strictHasher{}
	invite(t, e, "ivy", "ivy@example.com", domain.RoleViewer)
	for _, pw := range []string{"", "any password 123", "admin password 1"} {
		if _, err := e.svc.Login(ctx, "ivy", pw, "1.2.3.4"); !errors.Is(err, domain.ErrUnauthenticated) || strings.Contains(err.Error(), "hash") {
			t.Fatalf("pending sign-in with %q = %v", pw, err)
		}
	}
	if fails := auditFor(t, e, "auth.login_failed"); len(fails) != 3 || fails[0].Target != "ivy" {
		t.Fatalf("audit = %+v", fails)
	}
}

// TestUpdateUserEmail is OD42: an admin changes another user's address (notice to the old
// one, links cancelled, masked audit, a pending user invited again) but never their own.
func TestUpdateUserEmail(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)
	if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "boss@example.com"}, "admin password 1"); err != nil {
		t.Fatal(err)
	}
	// own address: refused here (Your account, with the password), unchanged is fine
	if _, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, UserUpdate{Email: sp("evil@example.com")}); !errors.Is(err, domain.ErrForbidden) ||
		!strings.Contains(err.Error(), "Your account") {
		t.Fatalf("own e-mail = %v", err)
	}
	if _, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, UserUpdate{Email: sp(" boss@example.com ")}); err != nil {
		t.Fatalf("own unchanged e-mail = %v", err)
	}

	vera := e.user(t, "vera", domain.RoleOperator)
	if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "old@example.com"}, "vera password!"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestPasswordReset(ctx, "vera", ""); err != nil {
		t.Fatal(err)
	}
	e.settle(t)
	resetTok := linkToken(outboxTo(t, e, "old@example.com", domain.ResetMailSubject)[0].Body, "#token=")

	if _, err := e.svc.UpdateUser(ctx, e.admin, vera.UserID, UserUpdate{Email: sp("not an address")}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("bad address = %v", err)
	}
	u, err := e.svc.UpdateUser(ctx, e.admin, vera.UserID, UserUpdate{Email: sp(" new@example.com ")})
	if err != nil || u.Email != "new@example.com" {
		t.Fatalf("change = %+v %v", u, err)
	}
	notice := outboxTo(t, e, "old@example.com", domain.EmailChangedSubject)
	if len(notice) != 1 || !strings.Contains(notice[0].Body, "n***@example.com") || strings.Contains(notice[0].Body, "new@example.com") {
		t.Fatalf("notice to the old address = %+v", notice)
	}
	if _, err := e.store.PasswordResets().Get(ctx, hashToken(resetTok)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the open reset link survived the e-mail change")
	}
	if err := e.svc.ResetPassword(ctx, resetTok, "taken over 12345", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("cancelled link used: %v", err)
	}
	changed := auditFor(t, e, "user.email_changed")
	if changed[0].Details != "by=admin old=o***@example.com new=n***@example.com" || changed[0].Target != vera.UserID {
		t.Fatalf("audit = %+v", changed)
	}
	if len(outboxTo(t, e, "new@example.com", domain.InvitationSubject)) != 0 {
		t.Fatal("an active user was invited")
	}
	// removed: the old address is told, the audit says none
	if _, err := e.svc.UpdateUser(ctx, e.admin, vera.UserID, UserUpdate{Email: sp("")}); err != nil {
		t.Fatal(err)
	}
	if n := outboxTo(t, e, "new@example.com", domain.EmailChangedSubject); len(n) != 1 || !strings.Contains(n[0].Body, "was removed") {
		t.Fatalf("removal notice = %+v", n)
	}
	if a := auditFor(t, e, "user.email_changed"); a[0].Details != "by=admin old=n***@example.com new=none" {
		t.Fatalf("removal audit = %+v", a[0])
	}

	// a pending user: the old invitation goes, a new one goes to the new address
	ivy, tok := invite(t, e, "ivy", "ivy@example.com", domain.RoleViewer)
	if _, err := e.svc.UpdateUser(ctx, e.admin, ivy.ID, UserUpdate{Email: sp("ivy@new.example")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PasswordResets().Get(ctx, hashToken(tok)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the old invitation survived")
	}
	again := outboxTo(t, e, "ivy@new.example", domain.InvitationSubject)
	if len(again) != 1 || !again[0].Scrub {
		t.Fatalf("new invitation = %+v", again)
	}
	newTok := linkToken(again[0].Body, "/activate#token=")
	if r, err := e.store.PasswordResets().Get(ctx, hashToken(newTok)); err != nil || r.Purpose != domain.TokenInvite {
		t.Fatalf("new invitation token = %+v %v", r, err)
	}
	// with account mail off the address still changes; no invitation is sent
	e.svc.cfg.PublicURL = ""
	if _, err := e.svc.UpdateUser(ctx, e.admin, ivy.ID, UserUpdate{Email: sp("ivy@third.example")}); err != nil {
		t.Fatal(err)
	}
	if len(outboxTo(t, e, "ivy@third.example", domain.InvitationSubject)) != 0 {
		t.Fatal("an invitation was queued with account mail off")
	}
	if _, err := e.store.PasswordResets().Get(ctx, hashToken(newTok)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the invitation to the previous address survived")
	}
}

// TestUpdateUserPasswordAndNames: an admin-set password activates an invited user and
// cancels their links; names are optional on existing users but checked when given.
func TestUpdateUserPasswordAndNames(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)
	ivy, tok := invite(t, e, "ivy", "ivy@example.com", domain.RoleViewer)
	u, err := e.svc.UpdateUser(ctx, e.admin, ivy.ID, UserUpdate{Password: sp("ivy password 123")})
	if err != nil || u.PendingActivation {
		t.Fatalf("set password = %+v %v", u, err)
	}
	if _, err := e.store.PasswordResets().Get(ctx, hashToken(tok)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the invitation survived an admin-set password")
	}
	if a := auditFor(t, e, "user.update"); !strings.Contains(a[0].Details, "password=reset activated=true") {
		t.Fatalf("audit = %+v", a[0])
	}
	if _, err := e.svc.Login(ctx, "ivy", "ivy password 123", ""); err != nil {
		t.Fatalf("login after activation: %v", err)
	}

	tests := []struct {
		name      string
		up        UserUpdate
		wantErr   error
		wantFirst string
		wantLast  string
	}{
		{name: "set both", up: UserUpdate{FirstName: sp(" Ada "), LastName: sp("Lovelace")}, wantFirst: "Ada", wantLast: "Lovelace"},
		{name: "unchanged when nil", up: UserUpdate{}, wantFirst: "Ada", wantLast: "Lovelace"},
		{name: "cleared", up: UserUpdate{LastName: sp("  ")}, wantFirst: "Ada"},
		{name: "too long", up: UserUpdate{FirstName: sp(strings.Repeat("a", domain.MaxPersonNameLen+1))}, wantErr: domain.ErrInvalid, wantFirst: "Ada"},
		{name: "a tab", up: UserUpdate{LastName: sp("a\tb")}, wantErr: domain.ErrInvalid, wantFirst: "Ada"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, tt.up)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			got, _ := e.store.Users().Get(ctx, e.admin.UserID)
			if got.FirstName != tt.wantFirst || got.LastName != tt.wantLast {
				t.Fatalf("names = %q %q", got.FirstName, got.LastName)
			}
		})
	}
}

// TestResendInvitation: only for an enabled invited user with an address while account mail
// works, at most domain.InvitationsPerHour per hour, the old link cancelled.
func TestResendInvitation(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)
	ivy, first := invite(t, e, "ivy", "ivy@example.com", domain.RoleViewer)
	active := e.user(t, "vera", domain.RoleViewer)
	off, _ := invite(t, e, "otto", "otto@example.com", domain.RoleViewer)
	if _, err := e.svc.UpdateUser(ctx, e.admin, off.ID, UserUpdate{Disabled: bp(true)}); err != nil {
		t.Fatal(err)
	}
	noMail, _ := invite(t, e, "nora", "nora@example.com", domain.RoleViewer)
	if _, err := e.svc.UpdateUser(ctx, e.admin, noMail.ID, UserUpdate{Email: sp("")}); err != nil {
		t.Fatal(err)
	}
	key := e.admin
	key.Via, key.APIKeyID = ViaAPIKey, "key-1"
	viewer := active
	refusals := []struct {
		name string
		p    Principal
		id   string
		want error
	}{
		{"an active user", e.admin, active.UserID, domain.ErrConflict},
		{"a disabled user", e.admin, off.ID, domain.ErrConflict},
		{"no e-mail address", e.admin, noMail.ID, domain.ErrInvalid},
		{"unknown", e.admin, "nope", domain.ErrNotFound},
		{"an API key", key, ivy.ID, domain.ErrForbidden},
		{"a viewer", viewer, ivy.ID, domain.ErrForbidden},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			if err := e.svc.ResendInvitation(ctx, tt.p, tt.id); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	// mail off: the admin is told what is missing
	e.svc.cfg.PublicURL = ""
	var me *domain.MissingError
	if err := e.svc.ResendInvitation(ctx, e.admin, ivy.ID); !errors.Is(err, domain.ErrUnavailable) || !errors.As(err, &me) ||
		me.What != domain.MissingPublicURL || !me.CanFix {
		t.Fatalf("mail off = %v", err)
	}
	e.svc.cfg.PublicURL = "https://trader.example/"

	// two resends after the first invitation, ten minutes apart; the old link goes each time
	prev := first
	for i := range domain.InvitationsPerHour - 1 {
		e.clock.T = e.clock.T.Add(10 * time.Minute)
		if err := e.svc.ResendInvitation(ctx, e.admin, ivy.ID); err != nil {
			t.Fatalf("resend %d: %v", i+1, err)
		}
		if _, err := e.store.PasswordResets().Get(ctx, hashToken(prev)); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("resend %d: the old link survived", i+1)
		}
		prev = linkToken(outboxTo(t, e, "ivy@example.com", domain.InvitationSubject)[0].Body, "/activate#token=")
	}
	// the fourth within the hour: refused, naming when (the first was at 09:00 → after 10:00)
	e.clock.T = e.clock.T.Add(10 * time.Minute)
	err := e.svc.ResendInvitation(ctx, e.admin, ivy.ID)
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "try again after 10:01 UTC") {
		t.Fatalf("over the limit = %v", err)
	}
	if n := len(outboxTo(t, e, "ivy@example.com", domain.InvitationSubject)); n != domain.InvitationsPerHour {
		t.Fatalf("%d invitations queued", n)
	}
	if _, err := e.store.PasswordResets().Get(ctx, hashToken(prev)); err != nil {
		t.Fatal("a refused resend cancelled the live link")
	}
	// an hour after the first, one place is free again
	e.clock.T = e.clock.T.Add(31 * time.Minute)
	if err := e.svc.ResendInvitation(ctx, e.admin, ivy.ID); err != nil {
		t.Fatalf("after the hour: %v", err)
	}
}

func bp(b bool) *bool { return &b }

// TestRetryAfter pins the minute search behind "try again after".
func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		oldest time.Time // the mail whose leaving frees a place
		want   time.Time
	}{
		{"an hour ago", now.Add(-time.Hour), now.Add(time.Minute)},
		{"just now", now, now.Add(61 * time.Minute)},
		{"half an hour ago, mid-minute", now.Add(-30*time.Minute - 30*time.Second), now.Add(30 * time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := retryAfter(now, func(since time.Time) (bool, error) { return !since.After(tt.oldest), nil })
			if err != nil || !got.Equal(tt.want) {
				t.Fatalf("retryAfter = %v %v, want %v", got, err, tt.want)
			}
		})
	}
	if _, err := retryAfter(now, func(time.Time) (bool, error) { return false, errors.New("db down") }); err == nil {
		t.Fatal("a store error was swallowed")
	}
}

// TestPendingAdminIsNotTheLastAdmin is OD49: an invited admin does not keep the last
// enabled admin removable, and is mailed no notifications until activated.
func TestPendingAdminIsNotTheLastAdmin(t *testing.T) {
	ctx := context.Background()
	e, _ := withAccountMail(t)
	ada, _ := invite(t, e, "ada", "ada@example.com", domain.RoleAdmin)
	if _, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, UserUpdate{Role: rp(domain.RoleViewer)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("last active admin demoted beside a pending one: %v", err)
	}
	if _, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, UserUpdate{Disabled: bp(true)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("last active admin disabled beside a pending one: %v", err)
	}
	// a system alert reaches administrators, never a pending one
	_ = e.store.Settings().Set(ctx, notifyKey(ada.ID), `{"alerts":true}`, e.clock.T)
	e.svc.emit(ctx, "system", "killswitch", domain.SeverityDanger, "Kill switch on", "")
	if n := len(outboxTo(t, e, "ada@example.com", "[cactusTrade] Kill switch on")); n != 0 {
		t.Fatalf("a pending admin was notified %d times", n)
	}
	// a pending admin can be disabled and deleted freely
	if _, err := e.svc.UpdateUser(ctx, e.admin, ada.ID, UserUpdate{Disabled: bp(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateUser(ctx, e.admin, ada.ID, UserUpdate{Disabled: bp(false)}); err != nil {
		t.Fatal(err)
	}
	// once activated, the other admin counts
	if _, err := e.svc.UpdateUser(ctx, e.admin, ada.ID, UserUpdate{Password: sp("ada password 123")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateUser(ctx, e.admin, e.admin.UserID, UserUpdate{Role: rp(domain.RoleOperator)}); err != nil {
		t.Fatalf("demote beside an active admin: %v", err)
	}
	bea, _ := invite(t, e, "bea", "bea@example.com", domain.RoleAdmin)
	adaP := Principal{UserID: ada.ID, Username: "ada", Role: domain.RoleAdmin, Via: ViaSession}
	if err := e.svc.DeleteUser(ctx, adaP, bea.ID); err != nil {
		t.Fatalf("delete a pending admin: %v", err)
	}
}

func rp(r domain.Role) *domain.Role { return &r }

// TestAccountMailStatus: admins see what is missing; others are refused.
func TestAccountMailStatus(t *testing.T) {
	ctx := context.Background()
	e, _ := withMail(t)
	op := e.user(t, "olaf", domain.RoleOperator)
	if _, err := e.svc.AccountMailStatus(ctx, op); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator = %v", err)
	}
	st, err := e.svc.AccountMailStatus(ctx, e.admin)
	if err != nil || st.Available || st.Missing != domain.MissingPublicURL || !strings.Contains(st.Reason, "CACTUSTRADE_PUBLIC_URL") || st.PublicURL != "" {
		t.Fatalf("no address = %+v %v", st, err)
	}
	e.svc.cfg.PublicURL = "https://trader.example"
	if st, _ := e.svc.AccountMailStatus(ctx, e.admin); st.Available || st.Missing != domain.MissingEmailServer || st.Reason == "" {
		t.Fatalf("no server = %+v", st)
	}
	if _, err := e.svc.SetEmailSetup(ctx, e.admin, gmail(true), sp("pw")); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.AccountMailStatus(ctx, e.admin); !st.Available || st.Missing != "" || st.Reason != "" || st.PublicURL != "https://trader.example" {
		t.Fatalf("set up = %+v", st)
	}
}
