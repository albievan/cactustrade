package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Upgrading the program from the web UI (R84, as cactusDB): download (or receive) a release,
// check it (signature, checksum, it runs here and is newer: ports.Upgrader), take a database
// backup, put it in place and restart gracefully. The restart is the shutdown of Restart:
// requests finish, the loops stop and the leases are released, positions are left to the
// start-up reconciliation. Nothing starts while an account is trading or an order is in
// flight (the deploy check, R58), and that is checked again right before the program is
// replaced, after the backup.

// UpgradeView is what the System page shows about upgrading.
type UpgradeView struct {
	Current, Build string
	Asset          string // the release file for this system
	Latest         string // the newest release ("" when unknown)
	LatestError    string // why Latest is unknown
	Newer          bool   // Latest is newer than Current
	// CanInstall: this program can be replaced here; Reason says why not.
	CanInstall bool
	Reason     string
	// Trading is what holds an upgrade back now (one line per account; empty = none).
	Trading []string
	// BackupReady: a backup can be taken first (backups set up with a recipient).
	BackupReady bool
	Job         *domain.UpgradeJob
}

type upgradeState struct {
	mu   sync.Mutex
	job  domain.UpgradeJob
	done chan struct{} // closed when the running job ends (tests wait on it)
}

func (u *upgradeState) snapshot() *domain.UpgradeJob {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.job.State == "" {
		return nil
	}
	j := u.job
	return &j
}

func (u *upgradeState) set(f func(j *domain.UpgradeJob)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f(&u.job)
}

// claim starts a job unless one is running.
func (u *upgradeState) claim(j domain.UpgradeJob) (chan struct{}, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.job.Active() {
		return nil, fmt.Errorf("an upgrade is already running (%s): %w", strings.ReplaceAll(u.job.State, "_", " "), domain.ErrConflict)
	}
	u.job, u.done = j, make(chan struct{})
	return u.done, nil
}

// WaitUpgradeForTest waits for the running upgrade to end.
func (s *Service) WaitUpgradeForTest() {
	s.upgrade.mu.Lock()
	done := s.upgrade.done
	s.upgrade.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) upgradeAdmin(p Principal) error {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return err
	}
	if p.Via != ViaSession {
		return fmt.Errorf("only from the web UI: %w", domain.ErrForbidden)
	}
	if s.d.Upgrader == nil {
		return fmt.Errorf("upgrading from the app is not supported here: %w", domain.ErrUnavailable)
	}
	return nil
}

// CanUpgrade says whether p may upgrade (admin, web session): the upload handler asks before
// it gives the request the time a release upload needs.
func (s *Service) CanUpgrade(p Principal) error { return s.upgradeAdmin(p) }

// UpgradeStatus says whether a newer release exists and whether it can be installed now
// (admin, web session). refresh asks GitHub again instead of the cached answer.
func (s *Service) UpgradeStatus(ctx context.Context, p Principal, refresh bool) (UpgradeView, error) {
	if err := s.upgradeAdmin(p); err != nil {
		return UpgradeView{}, err
	}
	v := UpgradeView{Current: s.cfg.Version, Build: s.cfg.Build, Asset: s.d.Upgrader.Asset(), Job: s.upgrade.snapshot()}
	if _, err := s.d.Upgrader.Installable(); err != nil {
		v.Reason = errText(err)
	} else {
		v.CanInstall = true
	}
	if latest, err := s.d.Upgrader.Latest(ctx, refresh); err != nil {
		v.LatestError = errText(err)
	} else {
		v.Latest, v.Newer = latest, domain.NewerVersion(latest, s.cfg.Version)
	}
	v.Trading = s.tradingNow(ctx)
	v.BackupReady = s.upgradeBackupReady(ctx) == nil
	return v, nil
}

// errText is an error's message without the wrapped sentinel's (": unavailable").
func errText(err error) string {
	msg := err.Error()
	for _, e := range []error{domain.ErrUnavailable, domain.ErrConflict, domain.ErrInvalid} {
		if errors.Is(err, e) {
			msg = strings.TrimSuffix(msg, ": "+e.Error())
		}
	}
	return msg
}

// tradingNow is the deploy check's lines; a check that fails counts as trading (fail closed).
func (s *Service) tradingNow(ctx context.Context) []string {
	c, err := s.deployCheck(ctx)
	if err != nil {
		return []string{"the trading state cannot be read (" + err.Error() + ")"}
	}
	if !c.Busy {
		return nil
	}
	return c.Reasons
}

// upgradeBackupReady says why the backup taken before an upgrade could not be taken.
func (s *Service) upgradeBackupReady(ctx context.Context) error {
	if err := s.backupsAvailable(); err != nil {
		return fmt.Errorf("a database backup is taken before every upgrade, and backups are not set up in this deployment: %w", domain.ErrConflict)
	}
	if rs, _ := s.backupRecipients(ctx); len(rs) == 0 {
		return fmt.Errorf("a database backup is taken before every upgrade: add a backup key under System → Backups first: %w", domain.ErrConflict)
	}
	return nil
}

// upgradeReady checks what must hold before an upgrade starts: the program can be replaced,
// nothing is trading, a backup can be taken.
func (s *Service) upgradeReady(ctx context.Context) error {
	if _, err := s.d.Upgrader.Installable(); err != nil {
		return err
	}
	if t := s.tradingNow(ctx); len(t) > 0 {
		return fmt.Errorf("not while trading (stop the agents, or upgrade after the markets close): %s: %w", strings.Join(t, "; "), domain.ErrConflict)
	}
	return s.upgradeBackupReady(ctx)
}

// StartUpgrade downloads release version ("" = the newest), checks and installs it, and
// restarts (admin, web session). It answers once the job has started; the job runs on.
func (s *Service) StartUpgrade(ctx context.Context, p Principal, version string) (domain.UpgradeJob, error) {
	if err := s.upgradeAdmin(p); err != nil {
		return domain.UpgradeJob{}, err
	}
	if version != "" && !domain.ValidVersion(version) {
		return domain.UpgradeJob{}, domain.Invalid("version", "a release version such as 1.2.0")
	}
	if err := s.upgradeReady(ctx); err != nil {
		return domain.UpgradeJob{}, err
	}
	if version == "" {
		latest, err := s.d.Upgrader.Latest(ctx, true)
		if err != nil {
			return domain.UpgradeJob{}, err
		}
		version = latest
	}
	if !domain.NewerVersion(version, s.cfg.Version) {
		return domain.UpgradeJob{}, fmt.Errorf("cactusTrade %s is not newer than this %s: %w", version, s.cfg.Version, domain.ErrConflict)
	}
	done, err := s.upgrade.claim(domain.UpgradeJob{State: domain.UpgradeDownloading, From: s.cfg.Version, To: version, By: p.Username, StartedAt: s.d.Clock.Now().UTC()})
	if err != nil {
		return domain.UpgradeJob{}, err
	}
	s.audit(ctx, p, "system.upgrade", version, "download from the release")
	s.emit(ctx, p.Username, "system.upgrade", domain.SeverityWarning, "cactusTrade is being upgraded",
		fmt.Sprintf("%s → %s, started by %s: it restarts once installed", s.cfg.Version, version, p.Username))
	bg := context.WithoutCancel(ctx)
	go func() {
		defer close(done)
		s.runUpgrade(bg, p, version, func(ctx context.Context) (ports.StagedRelease, error) {
			return s.d.Upgrader.Fetch(ctx, version, func(n, total int64) {
				s.upgrade.set(func(j *domain.UpgradeJob) { j.Done, j.Total = n, total })
			})
		})
	}()
	return *s.upgrade.snapshot(), nil
}

// UploadUpgrade installs a release sent from the browser (a server without internet access):
// the program with its release's SHA256SUMS and signature, checked exactly like a download
// (admin, web session). It answers when the program is installed and the restart begins, or
// with why it was not.
func (s *Service) UploadUpgrade(ctx context.Context, p Principal, program io.Reader, sums, sig []byte) (domain.UpgradeJob, error) {
	if err := s.upgradeAdmin(p); err != nil {
		return domain.UpgradeJob{}, err
	}
	if err := s.upgradeReady(ctx); err != nil {
		return domain.UpgradeJob{}, err
	}
	done, err := s.upgrade.claim(domain.UpgradeJob{State: domain.UpgradeChecking, From: s.cfg.Version, By: p.Username, StartedAt: s.d.Clock.Now().UTC()})
	if err != nil {
		return domain.UpgradeJob{}, err
	}
	defer close(done)
	s.audit(ctx, p, "system.upgrade", "", "from a file sent from the browser")
	s.runUpgrade(context.WithoutCancel(ctx), p, "", func(ctx context.Context) (ports.StagedRelease, error) {
		return s.d.Upgrader.Receive(ctx, program, sums, sig)
	})
	j := *s.upgrade.snapshot()
	if j.State == domain.UpgradeFailed {
		return j, upgradeFailure(j.Error)
	}
	return j, nil
}

// upgradeFailure is a failed upload's answer: a refused file is invalid input.
func upgradeFailure(msg string) error {
	return domain.Invalid("release", msg)
}

// runUpgrade gets the program, checks it is newer (and the version asked for), takes the
// backup, checks again that nothing trades, installs it and restarts. Any failure leaves the
// running program as it is.
func (s *Service) runUpgrade(ctx context.Context, p Principal, want string, get func(context.Context) (ports.StagedRelease, error)) {
	var staged ports.StagedRelease
	fail := func(err error) {
		s.d.Upgrader.Discard(staged)
		msg := errText(err)
		s.upgrade.set(func(j *domain.UpgradeJob) { j.State, j.Error = domain.UpgradeFailed, msg })
		s.d.Log.ErrorContext(ctx, "upgrade failed", "err", err)
		s.audit(ctx, p, "system.upgrade.failed", want, msg)
		s.emit(ctx, p.Username, "system.upgrade.failed", domain.SeverityWarning, "The upgrade of cactusTrade failed",
			msg+". cactusTrade "+s.cfg.Version+" keeps running.")
	}
	staged, err := get(ctx)
	if err != nil {
		fail(err)
		return
	}
	s.upgrade.set(func(j *domain.UpgradeJob) { j.State, j.To = domain.UpgradeChecking, staged.Version })
	switch {
	case want != "" && staged.Version != want:
		fail(fmt.Errorf("the release v%s holds cactusTrade %s", want, staged.Version))
		return
	case !domain.NewerVersion(staged.Version, s.cfg.Version):
		fail(fmt.Errorf("the program is cactusTrade %s, not newer than this %s", staged.Version, s.cfg.Version))
		return
	}
	s.upgrade.set(func(j *domain.UpgradeJob) { j.State = domain.UpgradeBackingUp })
	if err := s.upgradeReady(ctx); err != nil {
		fail(err)
		return
	}
	b, err := s.runBackup(ctx, p, domain.BackupTriggerUpgrade)
	if err != nil {
		fail(fmt.Errorf("the backup before the upgrade failed, so nothing was installed: %w", err))
		return
	}
	s.upgrade.set(func(j *domain.UpgradeJob) { j.Backup = b.Name })
	// The backup took a while: check once more right before the program is replaced.
	if t := s.tradingNow(ctx); len(t) > 0 {
		fail(fmt.Errorf("an account started trading meanwhile: %s", strings.Join(t, "; ")))
		return
	}
	s.upgrade.set(func(j *domain.UpgradeJob) { j.State = domain.UpgradeInstalling })
	prev, err := s.d.Upgrader.Install(staged)
	if err != nil {
		fail(err)
		return
	}
	s.upgrade.set(func(j *domain.UpgradeJob) { j.State, j.Previous = domain.UpgradeRestarting, prev })
	s.audit(ctx, p, "system.upgrade.installed", staged.Version,
		fmt.Sprintf("%s → %s (build %s), backup %s, previous program kept as %s", s.cfg.Version, staged.Version, staged.Build, b.Name, prev))
	s.emit(ctx, p.Username, "system.upgrade.installed", domain.SeverityWarning, "cactusTrade "+staged.Version+" is installed",
		"cactusTrade restarts now with the new version. The previous program is kept as "+prev+"; the backup taken first is "+b.Name+".")
	if s.d.Restart == nil {
		s.upgrade.set(func(j *domain.UpgradeJob) {
			j.State, j.Error = domain.UpgradeFailed, "installed, but this deployment cannot restart itself: restart cactusTrade to run "+staged.Version
		})
		return
	}
	s.d.Restart()
}
