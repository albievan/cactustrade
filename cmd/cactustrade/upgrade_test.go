package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/adapters/release"
	"github.com/albievan/cactustrade/internal/domain"
)

// signedRelease is a dist folder of release 9.8.7, made and signed by the release scripts
// with a throw-away key, whose program for this system is a script answering `version`.
func signedRelease(t *testing.T) (dist, signer, program string) {
	t.Helper()
	root := releaseRoot(t)
	work := t.TempDir()
	key, signers := releaseKey(t, work, "release")
	dist = filepath.Join(work, "dist")
	if err := os.Mkdir(dist, 0o700); err != nil {
		t.Fatal(err)
	}
	asset, _ := domain.ReleaseAsset(runtime.GOOS, runtime.GOARCH)
	program = "#!/bin/sh\necho '9.8.7 (build 42)'\n"
	writeExec(t, filepath.Join(dist, asset), program)
	if out, err := sh(t, root, nil, filepath.Join(root, "scripts", "release-sums.sh"), dist); err != nil {
		t.Fatalf("sums: %v\n%s", err, out)
	}
	if out, err := sh(t, root, nil, filepath.Join(root, "scripts", "release-sign.sh"), key, dist); err != nil {
		t.Fatalf("sign: %v\n%s", err, out)
	}
	b, err := os.ReadFile(signers)
	if err != nil {
		t.Fatal(err)
	}
	return dist, strings.TrimSpace(string(b)), program
}

// serveRelease serves dist as GitHub serves release v9.8.7.
func serveRelease(t *testing.T, dist string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest" {
			http.Redirect(w, r, "/releases/tag/v9.8.7", http.StatusFound)
			return
		}
		name, ok := strings.CutPrefix(r.URL.Path, "/releases/download/v9.8.7/")
		if !ok || strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dist, name))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/releases"
}

// running is a stand-in for the installed program: a folder with cactustrade version 1.0.0.
func running(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "cactustrade")
	writeExec(t, exe, "#!/bin/sh\necho '1.0.0 (build 1)'\n")
	return exe
}

func asVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestUpgradeCommand (R84): `cactustrade upgrade` checks a release exactly as setup.sh does
// (signature by the release key, checksum) and that it runs and is newer, then replaces the
// program and keeps the previous one; the same steps on every system.
func TestUpgradeCommand(t *testing.T) {
	asVersion(t, "1.0.0")
	dist, signer, program := signedRelease(t)
	url := serveRelease(t, dist)
	ctx := context.Background()
	upgrader := func(exe string) *release.Upgrader {
		return release.New(release.Config{
			Signer: signer, Releases: url, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
			Executable: func() (string, error) { return exe, nil },
		})
	}

	// --check says what would happen and changes nothing
	exe := running(t)
	var out bytes.Buffer
	if err := runUpgradeCmd(ctx, upgrader(exe), true, "", "", &out); err != nil || !strings.Contains(out.String(), "Release 9.8.7 is newer.") {
		t.Fatalf("--check: %v\n%s", err, out.String())
	}
	if content(t, exe) == program {
		t.Fatal("--check installed")
	}

	// the newest release, downloaded
	out.Reset()
	if err := runUpgradeCmd(ctx, upgrader(exe), false, "", "", &out); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out.String())
	}
	if content(t, exe) != program || !strings.Contains(content(t, exe+".old"), "1.0.0") ||
		!strings.Contains(out.String(), "Installed cactustrade 9.8.7 (build 42)") || !strings.Contains(out.String(), "Release signature: valid.") {
		t.Fatalf("after the upgrade:\n%s", out.String())
	}

	// from a local folder (no internet)
	exe = running(t)
	out.Reset()
	if err := runUpgradeCmd(ctx, upgrader(exe), false, "", dist, &out); err != nil || content(t, exe) != program {
		t.Fatalf("--from: %v\n%s", err, out.String())
	}

	// refusals leave the program alone
	for _, tc := range []struct {
		name  string
		want  string
		from  string
		setup func(exe string) *release.Upgrader
		ver   string
	}{
		{"not newer", "not newer", "", upgrader, "0.9.0"},
		{"another key", "not signed by the cactusTrade release key", dist, func(exe string) *release.Upgrader {
			other := strings.Replace(signer, "AAAA", "AAAB", 1)
			return release.New(release.Config{Signer: other, Releases: url, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Executable: func() (string, error) { return exe, nil }})
		}, ""},
		{"no key built in", "no release key", "", func(exe string) *release.Upgrader {
			return release.New(release.Config{Releases: url, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Executable: func() (string, error) { return exe, nil }})
		}, ""},
		{"container", "deploy.sh --upgrade", "", func(exe string) *release.Upgrader {
			return release.New(release.Config{Signer: signer, Container: true, Releases: url, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Executable: func() (string, error) { return exe, nil }})
		}, ""},
		{"empty folder", "no such file", t.TempDir(), upgrader, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := running(t)
			before := content(t, exe)
			var out bytes.Buffer
			err := runUpgradeCmd(ctx, tc.setup(exe), false, tc.ver, tc.from, &out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q\n%s", err, tc.want, out.String())
			}
			if content(t, exe) != before {
				t.Fatal("the program changed")
			}
		})
	}

	// the command line
	out.Reset()
	if err := upgradeCmd(ctx, []string{"extra"}, func(string) string { return "" }, &out); err == nil {
		t.Fatal("an extra argument was taken")
	}
	if err := upgradeCmd(ctx, []string{"--check"}, func(k string) string {
		if k == "CACTUSTRADE_CONTAINER" {
			return "1"
		}
		return ""
	}, &out); err != nil || !strings.Contains(out.String(), "It cannot be installed here") {
		t.Fatalf("--check in a container: %v\n%s", err, out.String())
	}
}

// fakeInstalled is an upgrader that replaced exe, keeping prev.
type fakeInstalled struct{ exe, prev string }

func (f fakeInstalled) Installed() (string, string, bool) { return f.exe, f.prev, f.exe != "" }

// TestRestartSelf (R84): the restart starts the program at the path it was started from
// (after an upgrade: the new version) with "serve" and the same arguments; a new version that
// cannot be started is replaced by the previous one, which is started instead.
func TestRestartSelf(t *testing.T) {
	var started [][]string
	fails := map[string]bool{}
	old := startProgram
	startProgram = func(exe string, args []string) error {
		started = append(started, append([]string{exe, content(t, exe)}, args...))
		if fails[content(t, exe)] {
			return errors.New("exec format error")
		}
		return nil
	}
	t.Cleanup(func() { startProgram = old })

	if err := restartSelf(true, "/x", nil, fakeInstalled{}); err != nil || len(started) != 0 {
		t.Fatalf("a container is restarted by its orchestrator: %v %v", err, started)
	}

	dir := t.TempDir()
	exe := filepath.Join(dir, "cactustrade")
	if err := os.WriteFile(exe, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".old", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restartSelf(false, exe, []string{"--addr", ":9"}, fakeInstalled{}); err != nil ||
		len(started) != 1 || strings.Join(started[0], " ") != exe+" new serve --addr :9" {
		t.Fatalf("restart: %v %v", err, started)
	}

	// the new version does not start: the previous one is put back and started
	started, fails["new"] = nil, true
	if err := restartSelf(false, exe, nil, fakeInstalled{exe: exe, prev: exe + ".old"}); err != nil {
		t.Fatal(err)
	}
	if len(started) != 2 || started[1][1] != "old" || content(t, exe) != "old" || content(t, exe+".failed") != "new" {
		t.Fatalf("rollback: %v", started)
	}

	// nothing to go back to: the error says to start it by hand
	started = nil
	fails["old"] = true
	if err := restartSelf(false, exe, nil, fakeInstalled{}); err == nil || !strings.Contains(err.Error(), "by hand") || len(started) != 1 {
		t.Fatalf("no way back: %v %v", err, started)
	}
}

// TestReleasePublishRefuses (R84): make release publishes nothing that does not verify
// against the published release key (none yet), before it touches git or GitHub.
func TestReleasePublishRefuses(t *testing.T) {
	root := releaseRoot(t)
	dist, _, _ := signedRelease(t) // signed with a throw-away key, not the published one
	out, err := sh(t, root, []string{"PATH=" + os.Getenv("PATH")}, filepath.Join(root, "scripts", "release-publish.sh"), dist)
	if err == nil || !strings.Contains(out, "nothing is published") {
		t.Fatalf("published: %v\n%s", err, out)
	}
}
