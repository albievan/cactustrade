package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// Review fixes on R54 (PLAN C25–C30).

// gatedStore counts the store's repository look-ups and holds every use of the repositories
// only the matched case of an account-mail request writes to (tokens, outbox, audit) until
// gate is closed.
type gatedStore struct {
	*fakes.Store
	gate  chan struct{}
	calls atomic.Int64
}

func (g *gatedStore) wait() { <-g.gate }

func (g *gatedStore) Users() ports.Users       { g.calls.Add(1); return g.Store.Users() }
func (g *gatedStore) Settings() ports.Settings { g.calls.Add(1); return g.Store.Settings() }
func (g *gatedStore) Secrets() ports.Secrets   { g.calls.Add(1); return g.Store.Secrets() }

func (g *gatedStore) Audit() ports.Audit {
	g.wait()
	g.calls.Add(1)
	return g.Store.Audit()
}

func (g *gatedStore) Outbox() ports.Outbox {
	g.wait()
	g.calls.Add(1)
	return g.Store.Outbox()
}

func (g *gatedStore) PasswordResets() ports.PasswordResets {
	g.wait()
	g.calls.Add(1)
	return g.Store.PasswordResets()
}

// TestAccountMailAnsweredBeforeWrites is C25: an anonymous password-reset or username-reminder
// request is answered after the same store work whether or not anyone matched; the matched
// case's limit check, token, mail and audit run after the answer.
func TestAccountMailAnsweredBeforeWrites(t *testing.T) {
	tests := []struct {
		name      string
		request   func(s *Service, ctx context.Context, who string) error
		hit, miss string
		subject   string
		audit     string
	}{
		{
			name: "password reset",
			request: func(s *Service, ctx context.Context, who string) error {
				return s.RequestPasswordReset(ctx, who, "1.2.3.4")
			},
			hit: "vera", miss: "ghost", subject: domain.ResetMailSubject, audit: "auth.password_reset_requested",
		},
		{
			name: "username reminder",
			request: func(s *Service, ctx context.Context, who string) error {
				return s.RequestUsernameReminder(ctx, who, "1.2.3.4")
			},
			hit: "vera@example.com", miss: "nobody@example.com", subject: domain.UsernameReminderSubject, audit: "auth.username_reminder_sent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withAccountMail(t)
			vera := e.user(t, "vera", domain.RoleOperator)
			if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com"}, "vera password!"); err != nil {
				t.Fatal(err)
			}
			g := &gatedStore{Store: e.store, gate: make(chan struct{})}
			e.svc.d.Store = g
			released := sync.OnceFunc(func() { close(g.gate) })
			t.Cleanup(released) // before newEnv's settle (cleanups run last-in first-out)

			answer := func(who string) (calls int64) {
				t.Helper()
				before := g.calls.Load()
				done := make(chan error, 1)
				go func() { done <- tt.request(e.svc, ctx, who) }()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("%s: %v", who, err)
					}
				case <-time.After(5 * time.Second):
					released()
					<-done
					t.Fatalf("%s was answered only after the matched case's writes", who)
				}
				return g.calls.Load() - before
			}
			miss := answer(tt.miss)
			hit := answer(tt.hit)
			if hit != miss {
				t.Fatalf("store look-ups before the answer: %d on a match, %d on a miss", hit, miss)
			}
			if n := len(outboxTo(t, e, "vera@example.com", tt.subject)); n != 0 {
				t.Fatalf("%d mails queued before the answer", n)
			}
			// the handed-off work is waiting: WaitBackground gives up with its context
			cctx, cancel := context.WithCancel(ctx)
			cancel()
			if err := e.svc.WaitBackground(cctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("WaitBackground with a cancelled context = %v", err)
			}

			released()
			e.settle(t)
			if n := len(outboxTo(t, e, "vera@example.com", tt.subject)); n != 1 {
				t.Fatalf("%d mails queued after the answer, want 1", n)
			}
			if a := auditFor(t, e, tt.audit); len(a) != 1 || a[0].Target != vera.UserID || a[0].RemoteIP != "1.2.3.4" {
				t.Fatalf("audit = %+v", a)
			}
		})
	}
}

// TestBackgroundTaskErrorLogged is C25: a failed handed-off task is logged by its name.
func TestBackgroundTaskErrorLogged(t *testing.T) {
	e := newEnv(t)
	logs := &lockedBuf{}
	e.svc.d.Log = slog.New(slog.NewTextHandler(logs, nil))
	e.svc.background(context.Background(), "test task", func(context.Context) error { return errors.New("boom") })
	e.settle(t)
	if out := logs.String(); !strings.Contains(out, "test task") || !strings.Contains(out, "boom") {
		t.Fatalf("log = %q", out)
	}
}

// lockedBuf is a log sink safe for a background goroutine to write to.
type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// failingResets fails DeleteForUser.
type failingResets struct{ ports.PasswordResets }

func (failingResets) DeleteForUser(context.Context, string) error {
	return errors.New("database is locked")
}

type failingDeleteStore struct{ *fakes.Store }

func (f failingDeleteStore) PasswordResets() ports.PasswordResets {
	return failingResets{f.Store.PasswordResets()}
}

// TestEmailChangeCancelsLinksFirst is C26: open links are deleted before a new address is
// stored, so a failed delete leaves the address (and the old address's links) as they were.
func TestEmailChangeCancelsLinksFirst(t *testing.T) {
	tests := []struct {
		name   string
		change func(e *env, vera Principal) error
	}{
		{"by an admin", func(e *env, vera Principal) error {
			_, err := e.svc.UpdateUser(context.Background(), e.admin, vera.UserID, UserUpdate{Email: sp("vera@new.example")})
			return err
		}},
		{"by the user", func(e *env, vera Principal) error {
			_, err := e.svc.SetMyProfile(context.Background(), vera, Profile{Email: "vera@new.example"}, "vera password!")
			return err
		}},
		{"an admin sets the password", func(e *env, vera Principal) error {
			_, err := e.svc.UpdateUser(context.Background(), e.admin, vera.UserID, UserUpdate{Password: sp("brand new password 1")})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withAccountMail(t)
			vera := e.user(t, "vera", domain.RoleOperator)
			if _, err := e.svc.SetMyProfile(ctx, vera, Profile{Email: "vera@example.com"}, "vera password!"); err != nil {
				t.Fatal(err)
			}
			before, _ := e.store.Users().Get(ctx, vera.UserID)
			e.svc.d.Store = failingDeleteStore{e.store}
			if err := tt.change(e, vera); err == nil || !strings.Contains(err.Error(), "database is locked") {
				t.Fatalf("change with a failing delete = %v", err)
			}
			if after, _ := e.store.Users().Get(ctx, vera.UserID); after != before {
				t.Fatalf("user changed although the links stayed open:\n%+v\n%+v", before, after)
			}
			if n := len(outboxTo(t, e, "vera@example.com", domain.EmailChangedSubject)); n != 0 {
				t.Fatalf("%d change notices for a change that was not made", n)
			}
		})
	}
}

// hookHasher runs onHash once, inside the first Hash: a change made while the password is
// being hashed.
type hookHasher struct {
	fakes.Hasher
	once   *sync.Once
	onHash func()
}

func (h hookHasher) Hash(p string) (string, error) {
	h.once.Do(h.onHash)
	return h.Hasher.Hash(p)
}

// TestPasswordWriteKeepsConcurrentChanges is C27: setting a password (by a link or by the
// user) writes only the password columns of an enabled user, so an admin's change made while
// the password is hashed is kept, and a user disabled meanwhile gets no new password.
func TestPasswordWriteKeepsConcurrentChanges(t *testing.T) {
	tests := []struct {
		name    string
		self    bool // ChangePassword instead of a reset link
		change  func(u *domain.User)
		wantErr error
		check   func(t *testing.T, u domain.User)
	}{
		{
			"link: disabled meanwhile", false, func(u *domain.User) { u.Disabled = true }, domain.ErrInvalid,
			func(t *testing.T, u domain.User) {
				if !u.Disabled || u.PasswordHash == "h:new password 123" {
					t.Fatalf("disabled user got a password or was enabled: %+v", u)
				}
			},
		},
		{
			"link: role changed meanwhile", false, func(u *domain.User) { u.Role = domain.RoleViewer }, nil,
			func(t *testing.T, u domain.User) {
				if u.Role != domain.RoleViewer || u.PasswordHash != "h:new password 123" {
					t.Fatalf("after reset = %+v", u)
				}
			},
		},
		{
			"link: e-mail changed meanwhile", false, func(u *domain.User) { u.Email = "vera@new.example" }, nil,
			func(t *testing.T, u domain.User) {
				if u.Email != "vera@new.example" || u.PasswordHash != "h:new password 123" {
					t.Fatalf("after reset = %+v", u)
				}
			},
		},
		{
			"self: disabled meanwhile", true, func(u *domain.User) { u.Disabled = true }, domain.ErrForbidden,
			func(t *testing.T, u domain.User) {
				if !u.Disabled || u.PasswordHash == "h:new password 123" {
					t.Fatalf("disabled user got a password or was enabled: %+v", u)
				}
			},
		},
		{
			"self: role changed meanwhile", true, func(u *domain.User) { u.Role = domain.RoleViewer }, nil,
			func(t *testing.T, u domain.User) {
				if u.Role != domain.RoleViewer || u.PasswordHash != "h:new password 123" || u.MustChangePassword {
					t.Fatalf("after change = %+v", u)
				}
			},
		},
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
			e.svc.d.Hasher = hookHasher{once: &sync.Once{}, onHash: func() {
				u, err := e.store.Users().Get(ctx, vera.UserID)
				if err != nil {
					t.Error(err)
					return
				}
				tt.change(&u)
				if err := e.store.Users().Update(ctx, u); err != nil {
					t.Error(err)
				}
			}}
			var err error
			if tt.self {
				err = e.svc.ChangePassword(ctx, vera, "vera password!", "new password 123")
			} else {
				err = e.svc.ResetPassword(ctx, tok, "new password 123", "")
			}
			if !errors.Is(err, tt.wantErr) && (tt.wantErr != nil || err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			u, _ := e.store.Users().Get(ctx, vera.UserID)
			tt.check(t, u)
		})
	}
}

// TestOperationalNoticesSkipPendingUsers is C13/C29: an invited admin who has not activated
// the account gets no backup, data-reset or real-gate notice; an active admin does.
func TestOperationalNoticesSkipPendingUsers(t *testing.T) {
	tests := []struct {
		name    string
		send    func(e *env)
		subject string
	}{
		{"backup notice", func(e *env) {
			e.svc.mailAdmins(context.Background(), "", "Backup failed", "details")
		}, "[cactusTrade] Backup failed"},
		{"data reset", func(e *env) {
			e.svc.announceReset(context.Background(), e.admin, nil, DataResetResult{BackupFile: "b.age", At: e.clock.T})
		}, "[cactusTrade] All trading data was reset"},
		{"real gate", func(e *env) {
			e.svc.mailGateChange(context.Background(), domain.Account{ID: "acc-x", OwnerID: "someone-else"}, "", "Real gate armed", "details")
		}, "[cactusTrade] Real gate armed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, _ := withAccountMail(t)
			// the active admin takes no notification e-mails, so only the notice reaches them
			if _, err := e.svc.SetMyProfile(ctx, e.admin, Profile{Email: "boss@example.com"}, "admin password 1"); err != nil {
				t.Fatal(err)
			}
			ivy, _ := invite(t, e, "ivy", "ivy@example.com", domain.RoleAdmin)
			if err := e.store.Settings().Set(ctx, notifyKey(ivy.ID), "{}", e.clock.T); err != nil {
				t.Fatal(err)
			}
			tt.send(e)
			if n := len(outboxTo(t, e, "boss@example.com", tt.subject)); n != 1 {
				t.Fatalf("active admin got %d notices, want 1", n)
			}
			if n := len(outboxTo(t, e, "ivy@example.com", tt.subject)); n != 0 {
				t.Fatalf("invited admin got %d notices, want 0", n)
			}
		})
	}
}
