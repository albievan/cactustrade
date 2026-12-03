package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// fakeUpgrader is a ports.Upgrader whose release is in memory.
type fakeUpgrader struct {
	mu           sync.Mutex
	notHere      error  // Installable's refusal
	latest       string // "" = Latest fails
	staged       ports.StagedRelease
	fetchErr     error
	installErr   error
	fetched      []string
	received     []byte
	installed    []ports.StagedRelease
	discarded    int
	beforeReturn func() // runs inside Fetch/Receive (a test changes the world meanwhile)
}

func (f *fakeUpgrader) Installable() (string, error) {
	if f.notHere != nil {
		return "", f.notHere
	}
	return "/opt/ct/cactustrade", nil
}
func (f *fakeUpgrader) Asset() string { return "cactustrade-linux-amd64" }
func (f *fakeUpgrader) Latest(context.Context, bool) (string, error) {
	if f.latest == "" {
		return "", errors.New("no release is published yet: " + domain.ErrUnavailable.Error())
	}
	return f.latest, nil
}

func (f *fakeUpgrader) Fetch(_ context.Context, v string, progress func(int64, int64)) (ports.StagedRelease, error) {
	f.mu.Lock()
	f.fetched = append(f.fetched, v)
	f.mu.Unlock()
	progress(10, 20)
	if f.beforeReturn != nil {
		f.beforeReturn()
	}
	return f.result()
}

// result is what Fetch and Receive answer: nothing staged when they fail (as the adapter).
func (f *fakeUpgrader) result() (ports.StagedRelease, error) {
	if f.fetchErr != nil {
		return ports.StagedRelease{}, f.fetchErr
	}
	return f.staged, nil
}

func (f *fakeUpgrader) Receive(_ context.Context, r io.Reader, _, _ []byte) (ports.StagedRelease, error) {
	b, _ := io.ReadAll(r)
	f.mu.Lock()
	f.received = b
	f.mu.Unlock()
	return f.result()
}

func (f *fakeUpgrader) Install(s ports.StagedRelease) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.installErr != nil {
		return "", f.installErr
	}
	f.installed = append(f.installed, s)
	return "/opt/ct/cactustrade.old", nil
}

func (f *fakeUpgrader) Discard(s ports.StagedRelease) {
	if s.Path != "" {
		f.discarded++
	}
}

// upgradeEnv is an idle deployment (no account trading) with backups set up, version 0.1.0,
// a release 0.2.0 and a restart that is counted.
func upgradeEnv(t *testing.T) (*env, *fakeUpgrader, *fakes.Backups, *int) {
	t.Helper()
	e, b := backupEnv(t)
	if _, err := e.svc.SetBackupRecipients(context.Background(), e.admin, []string{rcptA}); err != nil {
		t.Fatal(err)
	}
	u := &fakeUpgrader{latest: "0.2.0", staged: ports.StagedRelease{Path: "/opt/ct/cactustrade.download", Version: "0.2.0", Build: "20"}}
	e.svc.d.Upgrader = u
	restarts := 0
	e.svc.d.Restart = func() { restarts++ }
	return e, u, b, &restarts
}

func TestUpgradeFromTheLatestRelease(t *testing.T) {
	e, u, b, restarts := upgradeEnv(t)
	ctx := context.Background()
	v, err := e.svc.UpgradeStatus(ctx, e.admin, false)
	if err != nil {
		t.Fatal(err)
	}
	if v.Current != "0.1.0" || v.Latest != "0.2.0" || !v.Newer || !v.CanInstall || v.Reason != "" || len(v.Trading) != 0 || !v.BackupReady || v.Job != nil || v.Asset != "cactustrade-linux-amd64" {
		t.Fatalf("status %+v", v)
	}
	j, err := e.svc.StartUpgrade(ctx, e.admin, "")
	if err != nil {
		t.Fatal(err)
	}
	if j.From != "0.1.0" || j.To != "0.2.0" || j.By != "admin" {
		t.Fatalf("job %+v", j)
	}
	if _, err := e.svc.StartUpgrade(ctx, e.admin, ""); err != nil && !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second upgrade: %v", err)
	}
	e.svc.WaitUpgradeForTest()
	v, _ = e.svc.UpgradeStatus(ctx, e.admin, false)
	if v.Job == nil || v.Job.State != domain.UpgradeRestarting || v.Job.Done != 10 || v.Job.Total != 20 || v.Job.Previous != "/opt/ct/cactustrade.old" || v.Job.Backup == "" {
		t.Fatalf("after the upgrade: %+v", v.Job)
	}
	if len(u.fetched) != 1 || u.fetched[0] != "0.2.0" || len(u.installed) != 1 || *restarts != 1 || len(b.Writes) != 1 {
		t.Fatalf("fetched %v, installed %v, restarts %d, backups %d", u.fetched, u.installed, *restarts, len(b.Writes))
	}
	for _, a := range []string{"system.upgrade", "system.upgrade.installed", "backup.run"} {
		if !hasAuditAction(e.store, a, "") {
			t.Errorf("no %s audit", a)
		}
	}
	if _, err := e.svc.StartUpgrade(ctx, e.admin, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an upgrade while restarting: %v", err)
	}
}

func TestUpgradeRefusedBeforeStarting(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		change  func(e *env, u *fakeUpgrader, b *fakes.Backups)
		version string
		is      error
		want    string
	}{
		{"not installable here", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) {
			u.notHere = errors.New("cactusTrade runs in a container here: " + domain.ErrUnavailable.Error())
		}, "", nil, "container"},
		{"no newer release", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) { u.latest = "0.1.0" }, "", domain.ErrConflict, "not newer"},
		{"an older version asked for", nil, "0.0.9", domain.ErrConflict, "not newer"},
		{"not a version", nil, "latest", domain.ErrInvalid, "version"},
		{"no release published", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) { u.latest = "" }, "", nil, "no release"},
		{"no backup key", func(e *env, _ *fakeUpgrader, _ *fakes.Backups) {
			if _, err := e.svc.SetBackupRecipients(ctx, e.admin, nil); err != nil {
				panic(err)
			}
		}, "", domain.ErrConflict, "add a backup key"},
		{"no backups here", func(e *env, _ *fakeUpgrader, _ *fakes.Backups) { e.svc.d.Backups = nil }, "", domain.ErrConflict, "backups are not set up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, u, b, restarts := upgradeEnv(t)
			if tc.change != nil {
				tc.change(e, u, b)
			}
			_, err := e.svc.StartUpgrade(ctx, e.admin, tc.version)
			if err == nil || !strings.Contains(err.Error(), tc.want) || (tc.is != nil && !errors.Is(err, tc.is)) {
				t.Fatalf("err = %v, want %q (%v)", err, tc.want, tc.is)
			}
			if len(u.fetched) != 0 || *restarts != 0 || e.svc.upgrade.snapshot() != nil {
				t.Fatalf("it went ahead: fetched %v, restarts %d", u.fetched, *restarts)
			}
		})
	}
}

func TestUpgradeFailures(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		change func(e *env, u *fakeUpgrader, b *fakes.Backups)
		want   string
	}{
		{"download refused", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) {
			u.fetchErr = domain.Invalid("release", "the program's checksum is not the one in the signed SHA256SUMS: not installing")
		}, "checksum"},
		{"the release holds another version", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) { u.staged.Version = "0.3.0" }, "holds cactusTrade 0.3.0"},
		{"backup fails", func(_ *env, _ *fakeUpgrader, b *fakes.Backups) { b.WriteErr = errors.New("disk full") }, "backup before the upgrade failed"},
		{"install fails", func(_ *env, u *fakeUpgrader, _ *fakes.Backups) { u.installErr = errors.New("permission denied") }, "permission denied"},
		{"backups switched off meanwhile", func(e *env, u *fakeUpgrader, _ *fakes.Backups) {
			u.beforeReturn = func() { e.svc.d.Backups = nil }
		}, "backups are not set up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, u, b, restarts := upgradeEnv(t)
			tc.change(e, u, b)
			if _, err := e.svc.StartUpgrade(ctx, e.admin, "0.2.0"); err != nil {
				t.Fatal(err)
			}
			e.svc.WaitUpgradeForTest()
			j := e.svc.upgrade.snapshot()
			if j == nil || j.State != domain.UpgradeFailed || !strings.Contains(j.Error, tc.want) {
				t.Fatalf("job %+v, want failed with %q", j, tc.want)
			}
			if *restarts != 0 || len(u.installed) != 0 && u.installErr == nil {
				t.Fatalf("restarts %d, installed %v", *restarts, u.installed)
			}
			if !hasAuditAction(e.store, "system.upgrade.failed", "") {
				t.Error("the failure is not audited")
			}
			// A failed job makes room for the next one.
			u.fetchErr, u.installErr, u.beforeReturn, u.staged.Version, b.WriteErr = nil, nil, nil, "0.2.0", nil
			e.svc.d.Backups = b
			if _, err := e.svc.StartUpgrade(ctx, e.admin, "0.2.0"); err != nil {
				t.Fatalf("after a failure: %v", err)
			}
			e.svc.WaitUpgradeForTest()
			if *restarts != 1 {
				t.Fatalf("the retry did not restart: %+v", e.svc.upgrade.snapshot())
			}
		})
	}
}

func TestUpgradeWithoutRestart(t *testing.T) {
	e, u, _, _ := upgradeEnv(t)
	e.svc.d.Restart = nil
	if _, err := e.svc.StartUpgrade(context.Background(), e.admin, ""); err != nil {
		t.Fatal(err)
	}
	e.svc.WaitUpgradeForTest()
	if j := e.svc.upgrade.snapshot(); len(u.installed) != 1 || !strings.Contains(j.Error, "restart cactusTrade to run 0.2.0") {
		t.Fatalf("job %+v", j)
	}
}

func TestUploadUpgrade(t *testing.T) {
	e, u, _, restarts := upgradeEnv(t)
	ctx := context.Background()
	j, err := e.svc.UploadUpgrade(ctx, e.admin, bytes.NewReader([]byte("program")), []byte("sums"), []byte("sig"))
	if err != nil || j.State != domain.UpgradeRestarting || j.To != "0.2.0" || string(u.received) != "program" || *restarts != 1 {
		t.Fatalf("upload: %+v %v (received %q, restarts %d)", j, err, u.received, *restarts)
	}
	e2, u2, _, restarts2 := upgradeEnv(t)
	u2.fetchErr = domain.Invalid("release", "SHA256SUMS is not signed by the cactusTrade release key")
	if _, err := e2.svc.UploadUpgrade(ctx, e2.admin, strings.NewReader("x"), nil, nil); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("a refused upload: %v", err)
	}
	if *restarts2 != 0 {
		t.Fatal("a refused upload restarted")
	}
	u2.staged.Version = "0.1.0"
	u2.fetchErr = nil
	if _, err := e2.svc.UploadUpgrade(ctx, e2.admin, strings.NewReader("x"), nil, nil); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("an older upload: %v", err)
	}
	if u2.discarded != 1 {
		t.Fatalf("the older program was not discarded: %d", u2.discarded)
	}
}

func TestUpgradeAccess(t *testing.T) {
	e, _, _, _ := upgradeEnv(t)
	ctx := context.Background()
	key := e.admin
	key.Via = ViaAPIKey
	calls := map[string]func(p Principal) error{
		"status": func(p Principal) error { _, err := e.svc.UpgradeStatus(ctx, p, false); return err },
		"may":    func(p Principal) error { return e.svc.CanUpgrade(p) },
		"start":  func(p Principal) error { _, err := e.svc.StartUpgrade(ctx, p, "0.2.0"); return err },
		"upload": func(p Principal) error {
			_, err := e.svc.UploadUpgrade(ctx, p, strings.NewReader(""), nil, nil)
			return err
		},
	}
	for name, call := range calls {
		for who, tc := range map[string]struct {
			p  Principal
			is error
		}{
			"operator":      {e.user(t, "op"+name, domain.RoleOperator), domain.ErrForbidden},
			"viewer":        {e.user(t, "vw"+name, domain.RoleViewer), domain.ErrForbidden},
			"admin API key": {key, domain.ErrForbidden},
			"anonymous":     {Principal{}, domain.ErrUnauthenticated},
		} {
			if err := call(tc.p); !errors.Is(err, tc.is) {
				t.Errorf("%s by %s: %v, want %v", name, who, err, tc.is)
			}
		}
	}
	e.svc.d.Upgrader = nil
	if _, err := e.svc.UpgradeStatus(ctx, e.admin, false); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("no upgrader: %v", err)
	}
}

// TestUpgradeWhileTrading: nothing starts while an agent trades, and a job finding an account
// trading after its download installs nothing.
func TestUpgradeWhileTrading(t *testing.T) {
	ae := newAgentEnv(t) // "Demo": running, NYSE open
	bk := &fakes.Backups{}
	ae.svc.d.Backups = bk
	if _, err := ae.svc.SetBackupRecipients(ae.ctx, ae.admin, []string{rcptA}); err != nil {
		t.Fatal(err)
	}
	u := &fakeUpgrader{latest: "9.0.0", staged: ports.StagedRelease{Path: "/x.download", Version: "9.0.0"}}
	ae.svc.d.Upgrader = u
	restarts := 0
	ae.svc.d.Restart = func() { restarts++ }
	v, err := ae.svc.UpgradeStatus(ae.ctx, ae.admin, false)
	if err != nil || len(v.Trading) != 1 || !strings.Contains(v.Trading[0], "the agent is running") {
		t.Fatalf("status while trading: %+v %v", v, err)
	}
	if _, err := ae.svc.StartUpgrade(ae.ctx, ae.admin, ""); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "not while trading") {
		t.Fatalf("start while trading: %v", err)
	}
	if _, err := ae.svc.UploadUpgrade(ae.ctx, ae.admin, strings.NewReader("x"), nil, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("upload while trading: %v", err)
	}
	// Paused: it starts; the agent is started again during the download: nothing installs.
	if _, err := ae.svc.PauseAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	u.beforeReturn = func() {
		if _, err := ae.svc.StartAgent(context.Background(), ae.admin, ae.a.ID); err != nil {
			panic(err)
		}
	}
	if _, err := ae.svc.StartUpgrade(ae.ctx, ae.admin, ""); err != nil {
		t.Fatal(err)
	}
	ae.svc.WaitUpgradeForTest()
	if j := ae.svc.upgrade.snapshot(); j.State != domain.UpgradeFailed || !strings.Contains(j.Error, "not while trading") || len(u.installed) != 0 || restarts != 0 {
		t.Fatalf("job %+v, installed %v, restarts %d", j, u.installed, restarts)
	}
	// The agent is started while the backup runs: the check right before the install stops it.
	if _, err := ae.svc.PauseAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	u.beforeReturn = nil
	bk.OnWrite = func() {
		if _, err := ae.svc.StartAgent(context.Background(), ae.admin, ae.a.ID); err != nil {
			panic(err)
		}
	}
	if _, err := ae.svc.StartUpgrade(ae.ctx, ae.admin, ""); err != nil {
		t.Fatal(err)
	}
	ae.svc.WaitUpgradeForTest()
	if j := ae.svc.upgrade.snapshot(); j.State != domain.UpgradeFailed || !strings.Contains(j.Error, "started trading meanwhile") || j.Backup == "" || len(u.installed) != 0 || restarts != 0 {
		t.Fatalf("after the backup: job %+v, installed %v, restarts %d", j, u.installed, restarts)
	}
}

func TestErrText(t *testing.T) {
	if got := errText(errors.New("x: " + domain.ErrUnavailable.Error())); got != "x: "+domain.ErrUnavailable.Error() {
		t.Errorf("an error that does not wrap the sentinel is kept: %q", got)
	}
	if got := errText(fmt.Errorf("GitHub cannot be reached: %w", domain.ErrUnavailable)); got != "GitHub cannot be reached" {
		t.Errorf("errText = %q", got)
	}
}
