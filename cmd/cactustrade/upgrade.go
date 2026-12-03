package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/albievan/cactustrade/internal/adapters/release"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Upgrading the single program (R84): the same steps on Linux, macOS and Windows, from the
// web UI (System → Upgrade, internal/app/upgrade.go) or from a terminal (`cactustrade
// upgrade`). Both check a release with the release key built in (release.Signer), keep the
// previous program next to the new one, and never touch a container's program.

// newUpgrader is the upgrader of this program on this system. exe is the program's path as
// read once at start-up: on Linux the process's own link (/proc/self/exe) follows the file
// when it is moved aside, so asking again after an upgrade (from the web UI or a terminal)
// would name cactustrade.old (R84 review).
func newUpgrader(cfg config, exe string, exeErr error) *release.Upgrader {
	return release.New(release.Config{
		Signer: release.Signer, Container: cfg.Container, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Executable: func() (string, error) { return exe, exeErr },
	})
}

// programPath is the running program's file, links resolved.
func programPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe, nil
}

// installed is what restartSelf needs of the upgrader: the program replaced and where the
// previous one is.
type installed interface {
	Installed() (exe, previous string, ok bool)
}

// restartSelf starts the program at exe again with the same arguments once the server has
// stopped (standalone), or just exits in a container, where the orchestrator's restart
// policy starts it again. On Linux and macOS the new program takes over this process (same
// pid, terminal and service manager); on Windows it starts as a new process and this one
// exits. If an upgrade put exe in place and the system refuses to start it, the previous
// program is put back and started instead (R84). A new version that starts and then fails
// (its configuration, a migration) is not rolled back: RUNBOOK "An upgrade went wrong".
func restartSelf(container bool, exe string, args []string, up installed) error {
	if container {
		return nil
	}
	argv := append([]string{"serve"}, args...)
	err := startProgram(exe, argv)
	if err == nil {
		return nil
	}
	if e, prev, ok := up.Installed(); ok && e == exe {
		failed := release.Sibling(exe, "failed")
		_ = os.Remove(failed)
		if rerr := os.Rename(exe, failed); rerr == nil {
			if rerr := os.Rename(prev, exe); rerr == nil {
				fmt.Fprintf(os.Stderr, "cactustrade: the new version cannot be started (%v): the previous one is put back and started (the new one is kept as %s)\n", err, failed)
				if err2 := startProgram(exe, argv); err2 == nil {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("restart: %w (start cactustrade again by hand)", err)
}

// upgradeCmd is `cactustrade upgrade [--check] [--version V] [--from DIR]`: the upgrade from
// a terminal, the same checks as the web UI's. It replaces the program file only; the running
// server (if any) keeps running the old version until it is restarted.
func upgradeCmd(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	fs.SetOutput(out)
	check := fs.Bool("check", false, "only say whether a newer release exists")
	want := fs.String("version", "", "the release to install (default: the newest)")
	from := fs.String("from", "", "a folder holding the release files (the program for this system, SHA256SUMS and SHA256SUMS.sig) instead of downloading them")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("upgrade [--check] [--version 1.2.0] [--from DIR]")
	}
	up := release.New(release.Config{
		Signer: release.Signer, Container: getenv("CACTUSTRADE_CONTAINER") == "1", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
	})
	return runUpgradeCmd(ctx, up, *check, *want, *from, out)
}

// commandUpgrader is the part of release.Upgrader the command uses.
type commandUpgrader interface {
	ports.Upgrader
}

func runUpgradeCmd(ctx context.Context, up commandUpgrader, check bool, want, from string, out io.Writer) error {
	exe, err := up.Installable()
	if err != nil && !check {
		return err
	}
	fmt.Fprintf(out, "This is cactustrade %s (build %s) for %s/%s.\n", version, build, runtime.GOOS, runtime.GOARCH)
	if !check {
		// The web UI's upgrade checks that nothing trades and backs the database up first;
		// from a terminal only the file is replaced, and the server picks it up at its next
		// start (a restart, or after a crash), when the new version may migrate the database.
		fmt.Fprintln(out, "Note: this replaces the program file only. No database backup is taken: take one first")
		fmt.Fprintln(out, "(System → Backups, or cactustrade backup --out FILE), or upgrade from System → Upgrade instead.")
	}
	if from == "" || check {
		latest, lerr := up.Latest(ctx, true)
		switch {
		case lerr != nil:
			fmt.Fprintf(out, "The newest release is unknown: %v\n", lerr)
		case domain.NewerVersion(latest, version):
			fmt.Fprintf(out, "Release %s is newer.\n", latest)
		default:
			fmt.Fprintf(out, "Release %s is the newest: nothing to do.\n", latest)
		}
		if check {
			if err != nil {
				fmt.Fprintf(out, "It cannot be installed here: %v\n", err)
			}
			return nil
		}
		if lerr != nil && want == "" {
			return lerr
		}
		if want == "" {
			want = latest
		}
	}
	if want != "" && !domain.NewerVersion(want, version) {
		return fmt.Errorf("cactustrade %s is not newer than this %s", want, version)
	}
	var staged ports.StagedRelease
	if from != "" {
		staged, err = receiveFrom(ctx, up, from)
	} else {
		fmt.Fprintf(out, "Downloading %s %s ...\n", up.Asset(), want)
		staged, err = up.Fetch(ctx, want, nil)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Release signature: valid. Checksum: matches.")
	if (want != "" && staged.Version != want) || !domain.NewerVersion(staged.Version, version) {
		up.Discard(staged)
		return fmt.Errorf("the program is cactustrade %s, not the newer %s asked for", staged.Version, want)
	}
	prev, err := up.Install(staged)
	if err != nil {
		up.Discard(staged)
		return err
	}
	fmt.Fprintf(out, "Installed cactustrade %s (build %s) as %s; the previous program is kept as %s.\n", staged.Version, staged.Build, exe, prev)
	fmt.Fprintln(out, "If cactustrade is running, restart it to use the new version when no agent is trading:")
	fmt.Fprintln(out, "System → Restart in the web UI, or your service manager (systemctl restart, launchctl kickstart, Restart-Service).")
	return nil
}

// receiveFrom reads a release from a local folder.
func receiveFrom(ctx context.Context, up ports.Upgrader, dir string) (ports.StagedRelease, error) {
	sums, err := os.ReadFile(filepath.Join(dir, domain.ReleaseSums))
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the release folder: %w", err)
	}
	sig, err := os.ReadFile(filepath.Join(dir, domain.ReleaseSig))
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the release folder has no signature, and an unsigned release is never installed: %w", err)
	}
	f, err := os.Open(filepath.Join(dir, up.Asset()))
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the release folder has no program for this system: %w", err)
	}
	defer f.Close()
	return up.Receive(ctx, f, sums, sig)
}
