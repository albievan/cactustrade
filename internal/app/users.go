package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// ListUsers lists every user (admin).
func (s *Service) ListUsers(ctx context.Context, p Principal) ([]domain.User, error) {
	if err := s.authorize(p, domain.PermManageUsers); err != nil {
		return nil, err
	}
	us, err := s.d.Store.Users().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.ListUsers: %w", err)
	}
	return us, nil
}

// userAdmin checks that p may manage the user target ("" = a new user): the manage-users
// permission and a web session (PLAN 7.1.1: an API key never creates, changes or deletes a
// user). As defence in depth, a key is also refused outright when it targets its own owner.
func (s *Service) userAdmin(p Principal, target string) error {
	if err := s.authorize(p, domain.PermManageUsers); err != nil {
		return err
	}
	if p.APIKeyID != "" && target == p.UserID {
		return fmt.Errorf("an API key cannot change its own user: %w", domain.ErrForbidden)
	}
	if p.Via != ViaSession {
		return fmt.Errorf("users are managed in the web UI only: %w", domain.ErrForbidden)
	}
	return nil
}

// NewUser is a user an admin creates. First and last name are required (OD48); the e-mail
// address is optional. Without a password the user is invited by e-mail to choose one
// (OD41, domain.NewUserCredential).
type NewUser struct {
	Username  string
	FirstName string
	LastName  string
	Email     string
	Password  string
	Role      domain.Role
}

// CreateUser adds a user (admin, web session). With a password the user is active at once;
// without one, a user with an e-mail address on a server whose account e-mails work is
// created pending activation and sent an invitation link (72 h) to choose their password.
func (s *Service) CreateUser(ctx context.Context, p Principal, nu NewUser) (domain.User, error) {
	if err := s.userAdmin(p, ""); err != nil {
		return domain.User{}, err
	}
	username := domain.NormalizeUsername(nu.Username)
	if err := domain.ValidateUsername(username); err != nil {
		return domain.User{}, err
	}
	first, last := domain.NormalizePersonName(nu.FirstName), domain.NormalizePersonName(nu.LastName)
	if err := domain.ValidatePersonName("firstName", first); err != nil {
		return domain.User{}, err
	}
	if err := domain.ValidatePersonName("lastName", last); err != nil {
		return domain.User{}, err
	}
	email := strings.TrimSpace(nu.Email)
	if err := domain.ValidateEmail("email", email); err != nil {
		return domain.User{}, err
	}
	if !nu.Role.Valid() {
		return domain.User{}, domain.Invalid("role", "must be admin, operator or viewer")
	}
	what, blocked := s.resetBlocker(ctx)
	invite, err := domain.NewUserCredential(nu.Password, email, blocked == "")
	if err != nil {
		if email != "" && blocked != "" {
			// Say which part of the set-up is missing (the admin can have it fixed).
			return domain.User{}, domain.Invalid("password", "is required: invitations by e-mail are off because "+invitationBlocker(what))
		}
		return domain.User{}, err
	}
	now := s.d.Clock.Now().UTC()
	u := domain.User{
		ID: s.d.Random.ID(), Username: username, Role: nu.Role, Email: email,
		FirstName: first, LastName: last, PendingActivation: invite, CreatedAt: now, UpdatedAt: now,
	}
	if !invite {
		if err := domain.ValidatePassword(nu.Password, username); err != nil {
			return domain.User{}, err
		}
		if u.PasswordHash, err = s.d.Hasher.Hash(nu.Password); err != nil {
			return domain.User{}, fmt.Errorf("app.CreateUser: hash password: %w", err)
		}
	}
	if err := s.d.Store.Users().Create(ctx, u); err != nil {
		return domain.User{}, fmt.Errorf("app.CreateUser: %w", err)
	}
	details := "username=" + u.Username + " role=" + string(u.Role)
	if invite {
		details += " invite=sent"
	}
	s.audit(ctx, p, "user.create", u.ID, details)
	if invite {
		if err := s.sendInvitation(ctx, p, u); err != nil {
			return domain.User{}, fmt.Errorf("app.CreateUser: the user was created, the invitation failed (resend it): %w", err)
		}
	}
	return u, nil
}

// UserUpdate holds the fields an admin may change; nil = unchanged. A name may be set to ""
// on an existing user (OD48); Email "" removes the address.
type UserUpdate struct {
	Role      *domain.Role
	Disabled  *bool
	Password  *string
	FirstName *string
	LastName  *string
	Email     *string
}

// UpdateUser changes a user's names, e-mail address, role, enabled state or password (admin,
// web session). The last enabled admin can be neither demoted nor disabled. A disabled user
// or a new password ends the user's sessions; disabling or demoting also revokes API keys
// above the new role. An admin cannot change their own e-mail address here (that needs their
// password, under Your account: PLAN 7.1.11). Changing another user's address mails a notice
// to the old one and cancels the user's open links; an invited user is invited again at the
// new address. A password set here activates an invited user and cancels their links (OD42).
func (s *Service) UpdateUser(ctx context.Context, p Principal, id string, up UserUpdate) (domain.User, error) {
	if err := s.userAdmin(p, id); err != nil {
		return domain.User{}, err
	}
	u, err := s.d.Store.Users().Get(ctx, id)
	if err != nil {
		return domain.User{}, fmt.Errorf("app.UpdateUser: %w", err)
	}
	oldEmail := u.Email
	newEmail := oldEmail
	if up.Email != nil {
		newEmail = strings.TrimSpace(*up.Email)
	}
	emailChanged := newEmail != oldEmail
	if emailChanged && id == p.UserID {
		return domain.User{}, fmt.Errorf("change your own address under Your account: %w", domain.ErrForbidden)
	}
	if err := domain.ValidateEmail("email", newEmail); err != nil {
		return domain.User{}, err
	}
	wasActiveAdmin := u.Role == domain.RoleAdmin && !u.Disabled && !u.PendingActivation
	details := ""
	for _, n := range []struct {
		field string
		in    *string
		out   *string
	}{{"firstName", up.FirstName, &u.FirstName}, {"lastName", up.LastName, &u.LastName}} {
		if n.in == nil {
			continue
		}
		v := domain.NormalizePersonName(*n.in)
		if v != "" {
			if err := domain.ValidatePersonName(n.field, v); err != nil {
				return domain.User{}, err
			}
		}
		if v != *n.out {
			details += " " + n.field + "=changed"
			*n.out = v
		}
	}
	if up.Role != nil {
		if !up.Role.Valid() {
			return domain.User{}, domain.Invalid("role", "must be admin, operator or viewer")
		}
		details += " role=" + string(*up.Role)
		u.Role = *up.Role
	}
	if up.Disabled != nil {
		details += fmt.Sprintf(" disabled=%t", *up.Disabled)
		u.Disabled = *up.Disabled
	}
	if up.Password != nil {
		if err := domain.ValidatePassword(*up.Password, u.Username); err != nil {
			return domain.User{}, err
		}
		if u.PasswordHash, err = s.d.Hasher.Hash(*up.Password); err != nil {
			return domain.User{}, fmt.Errorf("app.UpdateUser: %w", err)
		}
		details += " password=reset"
		if u.PendingActivation {
			details += " activated=true"
		}
		u.PendingActivation = false
	}
	if emailChanged {
		details += " email=changed"
		u.Email = newEmail
	}
	if wasActiveAdmin && (u.Role != domain.RoleAdmin || u.Disabled) {
		if err := s.ensureAnotherAdmin(ctx); err != nil {
			return domain.User{}, err
		}
	}
	if emailChanged || up.Password != nil {
		// Every open reset or invitation link goes: it was sent to an address that is no
		// longer the user's, or the password it would set is now chosen (OD47). They go
		// before the change is stored (C26): a failure here leaves the user unchanged.
		if err := s.d.Store.PasswordResets().DeleteForUser(ctx, u.ID); err != nil {
			return domain.User{}, fmt.Errorf("app.UpdateUser: %w", err)
		}
	}
	u.UpdatedAt = s.d.Clock.Now().UTC()
	if err := s.d.Store.Users().Update(ctx, u); err != nil {
		return domain.User{}, fmt.Errorf("app.UpdateUser: %w", err)
	}
	if u.Disabled || up.Password != nil {
		if err := s.d.Store.Sessions().DeleteForUser(ctx, u.ID); err != nil {
			return domain.User{}, fmt.Errorf("app.UpdateUser: %w", err)
		}
	}
	if err := s.trimKeys(ctx, u); err != nil {
		return domain.User{}, err
	}
	s.audit(ctx, p, "user.update", u.ID, details[min(1, len(details)):])
	if emailChanged {
		s.audit(ctx, p, "user.email_changed", u.ID,
			"by=admin old="+maskedOrNone(oldEmail)+" new="+maskedOrNone(newEmail))
		if oldEmail != "" {
			subject, body := domain.EmailChangedMail(u, s.displayName(ctx, p), domain.MaskEmail(newEmail), u.UpdatedAt)
			s.enqueue(ctx, oldEmail, subject, body)
		}
		if u.PendingActivation && newEmail != "" && s.PasswordResetAvailable(ctx) {
			if err := s.sendInvitation(ctx, p, u); err != nil {
				return domain.User{}, fmt.Errorf("app.UpdateUser: the user was changed, the new invitation failed (resend it): %w", err)
			}
		}
	}
	return u, nil
}

// invitationBlocker names the missing part of the account e-mail set-up in a sentence.
func invitationBlocker(what domain.Missing) string {
	if what == domain.MissingPublicURL {
		return "the server's public address (CACTUSTRADE_PUBLIC_URL) is not set"
	}
	return "no mail server that reaches users is set up (Setup → E-mail; the Mailpit test mailbox does not count)"
}

// maskedOrNone is an address for an audit line: masked, or "none".
func maskedOrNone(addr string) string {
	if addr == "" {
		return "none"
	}
	return domain.MaskEmail(addr)
}

// displayName names the person acting in a mail: their full name when set, else their
// username ("an administrator" when neither can be read).
func (s *Service) displayName(ctx context.Context, p Principal) string {
	if p.UserID != "" {
		if u, err := s.d.Store.Users().Get(ctx, p.UserID); err == nil {
			if n := u.FullName(); n != "" {
				return n
			}
			return u.Username
		}
	}
	if p.Username != "" {
		return p.Username
	}
	return "an administrator"
}

// sendInvitation cancels the user's open links, stores a new invitation token (only its
// hash, purpose invite, 72 h) and queues the invitation mail, scrubbed once sent (OD41,
// OD47). The token and the link are never logged nor audited.
func (s *Service) sendInvitation(ctx context.Context, p Principal, u domain.User) error {
	if err := s.d.Store.PasswordResets().DeleteForUser(ctx, u.ID); err != nil {
		return fmt.Errorf("cancel old links: %w", err)
	}
	now := s.d.Clock.Now().UTC()
	token := s.d.Random.Token()
	if err := s.d.Store.PasswordResets().Create(ctx, domain.PasswordReset{
		TokenHash: hashToken(token), UserID: u.ID, Purpose: domain.TokenInvite, CreatedAt: now, ExpiresAt: now.Add(domain.InvitationTTL),
	}); err != nil {
		return fmt.Errorf("store the invitation: %w", err)
	}
	link := strings.TrimRight(s.cfg.PublicURL, "/") + "/activate#token=" + token
	subject, body := domain.InvitationMail(u, s.displayName(ctx, p), link, domain.InvitationTTL)
	if err := s.enqueueLink(ctx, u.Email, subject, body); err != nil {
		return fmt.Errorf("queue the invitation: %w", err)
	}
	s.audit(ctx, p, "user.invitation_sent", u.ID, "to="+domain.MaskEmail(u.Email))
	return nil
}

// ResendInvitation sends an invited user a new invitation link, cancelling the old ones
// (admin, web session). The user must be pending activation, enabled and have an e-mail
// address, account e-mails must work, and at most domain.InvitationsPerHour invitations go
// to the user's address per hour (counted from the outbox, so cancelled links still count).
func (s *Service) ResendInvitation(ctx context.Context, p Principal, id string) error {
	if err := s.userAdmin(p, id); err != nil {
		return err
	}
	u, err := s.d.Store.Users().Get(ctx, id)
	if err != nil {
		return fmt.Errorf("app.ResendInvitation: %w", err)
	}
	switch {
	case !u.PendingActivation:
		return fmt.Errorf("%s has already chosen a password: %w", u.Username, domain.ErrConflict)
	case u.Disabled:
		return fmt.Errorf("%s is disabled: enable the user first: %w", u.Username, domain.ErrConflict)
	case u.Email == "":
		return domain.Invalid("email", "the user has no e-mail address: set one, or set a password instead")
	}
	if what, msg := s.resetBlocker(ctx); msg != "" {
		return &domain.MissingError{What: what, Msg: msg, CanFix: true, Err: fmt.Errorf("invitations by e-mail are not available: %w", domain.ErrUnavailable)}
	}
	now := s.d.Clock.Now().UTC()
	sent := func(since time.Time) (bool, error) {
		n, err := s.d.Store.Outbox().CountTo(ctx, u.Email, domain.InvitationSubject, since)
		return n >= domain.InvitationsPerHour, err
	}
	full, err := sent(now.Add(-time.Hour))
	if err != nil {
		return fmt.Errorf("app.ResendInvitation: %w", err)
	}
	if full {
		at, err := retryAfter(now, sent)
		if err != nil {
			return fmt.Errorf("app.ResendInvitation: %w", err)
		}
		return fmt.Errorf("%d invitations were sent to this address in the last hour: try again after %s: %w",
			domain.InvitationsPerHour, at.Format("15:04 MST"), domain.ErrConflict)
	}
	if err := s.sendInvitation(ctx, p, u); err != nil {
		return fmt.Errorf("app.ResendInvitation: %w", err)
	}
	return nil
}

// retryAfter is when an hourly limit that is full now frees a place, to the minute (rounded
// up): full(since) reports whether the limit is reached counting from since; it is true for
// now − 1 h and false for any later since once enough has dropped out.
func retryAfter(now time.Time, full func(since time.Time) (bool, error)) (time.Time, error) {
	lo, hi := 0, 60 // full(now − 1 h + lo min) is true
	for lo < hi {
		mid := (lo + hi + 1) / 2
		ok, err := full(now.Add(-time.Hour + time.Duration(mid)*time.Minute))
		if err != nil {
			return time.Time{}, err
		}
		if ok {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return now.Add(time.Duration(lo+1) * time.Minute), nil
}

// AccountMail says whether account e-mails (password reset, username reminders,
// invitations) work and, when not, what is missing (OD45; admins only, never before sign-in).
type AccountMail struct {
	Available bool
	Missing   domain.Missing // domain.MissingPublicURL, domain.MissingEmailServer or ""
	Reason    string
	PublicURL string
}

// AccountMailStatus reports whether account e-mails work (users.manage).
func (s *Service) AccountMailStatus(ctx context.Context, p Principal) (AccountMail, error) {
	if err := s.authorize(p, domain.PermManageUsers); err != nil {
		return AccountMail{}, err
	}
	what, msg := s.resetBlocker(ctx)
	return AccountMail{Available: msg == "", Missing: what, Reason: msg, PublicURL: s.cfg.PublicURL}, nil
}

// trimKeys revokes a user's API keys that exceed their role, or all of them when disabled.
func (s *Service) trimKeys(ctx context.Context, u domain.User) error {
	keys, err := s.d.Store.APIKeys().List(ctx, u.ID)
	if err != nil {
		return fmt.Errorf("app.trimKeys: %w", err)
	}
	for _, k := range keys {
		if u.Disabled || !k.Role.AtMost(u.Role) {
			if err := s.d.Store.APIKeys().Delete(ctx, k.ID); err != nil {
				return fmt.Errorf("app.trimKeys: %w", err)
			}
		}
	}
	return nil
}

func (s *Service) ensureAnotherAdmin(ctx context.Context) error {
	n, err := s.d.Store.Users().CountActiveAdmins(ctx)
	if err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	if n <= 1 {
		return fmt.Errorf("the last enabled admin must stay: %w", domain.ErrConflict)
	}
	return nil
}

// DeleteUser removes a user, their sessions and API keys (admin, web session). Admins cannot
// delete themselves, and the last enabled admin stays.
func (s *Service) DeleteUser(ctx context.Context, p Principal, id string) error {
	if err := s.userAdmin(p, id); err != nil {
		return err
	}
	if id == p.UserID {
		return fmt.Errorf("you cannot delete yourself: %w", domain.ErrConflict)
	}
	u, err := s.d.Store.Users().Get(ctx, id)
	if err != nil {
		return fmt.Errorf("app.DeleteUser: %w", err)
	}
	if u.Role == domain.RoleAdmin && !u.Disabled && !u.PendingActivation {
		if err := s.ensureAnotherAdmin(ctx); err != nil {
			return err
		}
	}
	if n, err := s.d.Store.Accounts().CountOwnedBy(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteUser: %w", err)
	} else if n > 0 {
		return fmt.Errorf("%s owns %d eToro account(s): delete them first: %w", u.Username, n, domain.ErrConflict)
	}
	if err := s.d.Store.Sessions().DeleteForUser(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteUser: %w", err)
	}
	if err := s.d.Store.APIKeys().DeleteForOwner(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteUser: %w", err)
	}
	if err := s.d.Store.Users().Delete(ctx, id); err != nil {
		return fmt.Errorf("app.DeleteUser: %w", err)
	}
	s.audit(ctx, p, "user.delete", id, "username="+u.Username)
	return nil
}
