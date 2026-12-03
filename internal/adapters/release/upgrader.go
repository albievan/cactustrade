package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Releases is where cactusTrade's releases are published (setup.sh and setup.ps1 use it too).
const Releases = "https://github.com/albievan/cactustrade/releases"

// Principal is the name the release key has in the allowed-signers line.
const Principal = "cactustrade-release"

const (
	latestCache     = 10 * time.Minute
	smallTimeout    = 30 * time.Second
	downloadTimeout = 15 * time.Minute
	versionTimeout  = 20 * time.Second
)

// Config is an Upgrader's setting.
type Config struct {
	Signer    string // the release key's allowed-signers line ("" = none published: nothing installs)
	Releases  string // the releases page (default Releases); a test serves its own
	Container bool   // running in a container: the image is upgraded, never the program
	GOOS      string
	GOARCH    string
	HTTP      *http.Client // default: a client with no overall timeout (each call has its own)
	// Executable is the running program (default os.Executable, links resolved).
	Executable func() (string, error)
	// Run runs a staged program with `version` and returns what it printed (default: runs it).
	Run func(ctx context.Context, path string) (string, error)
}

// Upgrader is ports.Upgrader for this program.
type Upgrader struct {
	c Config

	mu       sync.Mutex
	latest   string
	latestAt time.Time
	previous string // set by Install: where the previous program is
	exe      string // set by Install: the program replaced
}

var _ ports.Upgrader = (*Upgrader)(nil)

// New returns an Upgrader for c.
func New(c Config) *Upgrader {
	if c.Releases == "" {
		c.Releases = Releases
	}
	c.Releases = strings.TrimSuffix(c.Releases, "/")
	if c.HTTP == nil {
		c.HTTP = &http.Client{}
	}
	if c.Executable == nil {
		c.Executable = executable
	}
	if c.Run == nil {
		c.Run = runVersion
	}
	return &Upgrader{c: c}
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe, nil
}

func runVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	return string(out), err
}

// Asset is the release file for this system.
func (u *Upgrader) Asset() string {
	a, _ := domain.ReleaseAsset(u.c.GOOS, u.c.GOARCH)
	return a
}

// Installable returns the running program, or why it cannot be replaced here.
func (u *Upgrader) Installable() (string, error) {
	if u.c.Container {
		return "", fmt.Errorf("cactusTrade runs in a container here: a new program would only last until the container restarts. Upgrade the image with ./deploy.sh --upgrade: %w", domain.ErrUnavailable)
	}
	if _, ok := domain.ReleaseAsset(u.c.GOOS, u.c.GOARCH); !ok {
		return "", fmt.Errorf("there are no releases for %s/%s (build it from source: make build): %w", u.c.GOOS, u.c.GOARCH, domain.ErrUnavailable)
	}
	if strings.TrimSpace(u.c.Signer) == "" {
		return "", fmt.Errorf("no release key is built into this program, so no release can be checked and none is installed (the owner publishes the key: RUNBOOK \"Releases\"): %w", domain.ErrUnavailable)
	}
	exe, err := u.c.Executable()
	if err != nil {
		return "", fmt.Errorf("the running program cannot be found: %w: %w", domain.ErrUnavailable, err)
	}
	dir := filepath.Dir(exe)
	f, err := os.CreateTemp(dir, ".cactustrade-write-test-*")
	if err != nil {
		return "", fmt.Errorf("cactusTrade may not write to %s, the folder it runs from: upgrade it with `cactustrade upgrade` as a user that may: %w", dir, domain.ErrUnavailable)
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return exe, nil
}

// Latest is the newest published release: GitHub answers /releases/latest with a redirect
// to /releases/tag/v<version> (no API call, no rate limit).
func (u *Upgrader) Latest(ctx context.Context, refresh bool) (string, error) {
	u.mu.Lock()
	if !refresh && u.latest != "" && time.Since(u.latestAt) < latestCache {
		v := u.latest
		u.mu.Unlock()
		return v, nil
	}
	u.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, smallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.c.Releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cactustrade-upgrade")
	client := *u.c.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GitHub cannot be reached (%s): %w", err.Error(), domain.ErrUnavailable)
	}
	_ = resp.Body.Close()
	loc := resp.Header.Get("Location")
	_, tag, ok := strings.Cut(loc, "/releases/tag/v")
	if resp.StatusCode/100 != 3 || !ok {
		if resp.StatusCode == http.StatusNotFound || (resp.StatusCode/100 == 3 && !ok) {
			return "", fmt.Errorf("no release is published yet: %w", domain.ErrUnavailable)
		}
		return "", fmt.Errorf("GitHub answered %s for the latest release: %w", resp.Status, domain.ErrUnavailable)
	}
	if !domain.ValidVersion(tag) {
		return "", fmt.Errorf("the latest release is named %q, not a version: %w", tag, domain.ErrUnavailable)
	}
	u.mu.Lock()
	u.latest, u.latestAt = tag, time.Now()
	u.mu.Unlock()
	return tag, nil
}

// Fetch downloads release version for this system and checks it.
func (u *Upgrader) Fetch(ctx context.Context, version string, progress func(done, total int64)) (ports.StagedRelease, error) {
	if !domain.ValidVersion(version) {
		return ports.StagedRelease{}, domain.Invalid("version", "a release version such as 1.2.0")
	}
	exe, err := u.Installable()
	if err != nil {
		return ports.StagedRelease{}, err
	}
	dir := u.c.Releases + "/download/v" + version + "/"
	sums, err := u.small(ctx, dir+domain.ReleaseSums)
	if err != nil {
		return ports.StagedRelease{}, err
	}
	sig, err := u.small(ctx, dir+domain.ReleaseSig)
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the release has no signature, and an unsigned release is never installed: %w", err)
	}
	want, err := u.verifySums(sums, sig)
	if err != nil {
		return ports.StagedRelease{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dir+u.Asset(), nil)
	if err != nil {
		return ports.StagedRelease{}, err
	}
	req.Header.Set("User-Agent", "cactustrade-upgrade")
	resp, err := u.c.HTTP.Do(req)
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the download of %s failed (%s): %w", u.Asset(), err.Error(), domain.ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ports.StagedRelease{}, fmt.Errorf("GitHub answered %s for %s: %w", resp.Status, u.Asset(), domain.ErrUnavailable)
	}
	if progress == nil {
		progress = func(int64, int64) {}
	}
	return u.stage(ctx, exe, &counter{r: resp.Body, total: resp.ContentLength, report: progress}, want)
}

// Receive checks a program sent with its release's SHA256SUMS and signature (a server without
// internet access): exactly the checks of a download.
func (u *Upgrader) Receive(ctx context.Context, program io.Reader, sums, sig []byte) (ports.StagedRelease, error) {
	exe, err := u.Installable()
	if err != nil {
		return ports.StagedRelease{}, err
	}
	want, err := u.verifySums(sums, sig)
	if err != nil {
		return ports.StagedRelease{}, err
	}
	return u.stage(ctx, exe, program, want)
}

// verifySums checks the signature of SHA256SUMS and returns this system's checksum in it.
func (u *Upgrader) verifySums(sums, sig []byte) (string, error) {
	if len(sums) == 0 || len(sums) > domain.MaxReleaseSmall || len(sig) == 0 || len(sig) > domain.MaxReleaseSmall {
		return "", domain.Invalid("release", "SHA256SUMS and SHA256SUMS.sig of the release are both needed")
	}
	if err := Verify(u.c.Signer, Principal, domain.ReleaseNamespace, sums, sig); err != nil {
		return "", domain.Invalid("release", "SHA256SUMS is not signed by the cactusTrade release key ("+err.Error()+"): not installing")
	}
	want, err := domain.SumFor(string(sums), u.Asset())
	if err != nil {
		return "", domain.Invalid("release", err.Error()+" (the release has no program for this system)")
	}
	return want, nil
}

// stage writes the program next to exe (so installing it is a rename), checks its checksum
// against want and runs it to read its version. Nothing that fails a check is left behind.
func (u *Upgrader) stage(ctx context.Context, exe string, r io.Reader, want string) (ports.StagedRelease, error) {
	// A new file of its own (O_EXCL, a random name): an upgrade from the web UI and one from
	// a terminal never write, check or install each other's file.
	f, err := os.CreateTemp(filepath.Dir(exe), stagePrefix+"*"+filepath.Ext(exe))
	if err != nil {
		return ports.StagedRelease{}, fmt.Errorf("the new program cannot be written next to the running one: %w: %w", domain.ErrUnavailable, err)
	}
	path := f.Name()
	if err := f.Chmod(0o755); err != nil && runtime.GOOS != "windows" {
		_ = f.Close()
		_ = os.Remove(path)
		return ports.StagedRelease{}, fmt.Errorf("the new program cannot be made runnable: %w: %w", domain.ErrUnavailable, err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, domain.MaxReleaseBinary+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	fail := func(e error) (ports.StagedRelease, error) {
		_ = os.Remove(path)
		return ports.StagedRelease{}, e
	}
	switch {
	case err != nil:
		return fail(fmt.Errorf("the new program did not arrive completely (%s): %w", err.Error(), domain.ErrUnavailable))
	case n > domain.MaxReleaseBinary:
		return fail(domain.Invalid("release", fmt.Sprintf("the program is larger than %d MiB: not a cactusTrade release", domain.MaxReleaseBinary>>20)))
	case hex.EncodeToString(h.Sum(nil)) != want:
		return fail(domain.Invalid("release", "the program's checksum is not the one in the signed SHA256SUMS: not installing"))
	}
	out, err := u.c.Run(ctx, path)
	if err != nil {
		return fail(domain.Invalid("release", fmt.Sprintf("the new program does not run on this system (%s/%s): %v", u.c.GOOS, u.c.GOARCH, err)))
	}
	v, b, err := domain.ParseProgramVersion(out)
	if err != nil {
		return fail(domain.Invalid("release", "the new program: "+err.Error()))
	}
	return ports.StagedRelease{Path: path, Version: v, Build: b}, nil
}

// Install moves the running program aside (cactustrade.old, cactustrade.old.exe) and s into
// its place. Both are renames in one folder, which every system allows for a running program
// (Windows forbids deleting it, not renaming it).
func (u *Upgrader) Install(s ports.StagedRelease) (string, error) {
	exe, err := u.Installable()
	if err != nil {
		return "", err
	}
	if !staged(exe, s.Path) {
		return "", errors.New("the staged program is not next to the running one")
	}
	prev := Sibling(exe, "old")
	if err := os.Remove(prev); err != nil && !errors.Is(err, os.ErrNotExist) {
		prev = Sibling(exe, "old-"+strconv.FormatInt(time.Now().Unix(), 10)) // the last .old still runs (Windows)
	}
	if err := os.Rename(exe, prev); err != nil {
		return "", fmt.Errorf("the running program cannot be moved aside: %w", err)
	}
	if err := os.Rename(s.Path, exe); err != nil {
		if rerr := os.Rename(prev, exe); rerr != nil {
			return "", fmt.Errorf("the new program cannot be put in place (%s), and the previous one is at %s: put it back by hand: %w", err.Error(), prev, rerr)
		}
		return "", fmt.Errorf("the new program cannot be put in place: %w", err)
	}
	u.mu.Lock()
	u.exe, u.previous = exe, prev
	u.mu.Unlock()
	return prev, nil
}

// Installed reports the program replaced by Install and where the previous one is kept, for
// the restart's way back.
func (u *Upgrader) Installed() (exe, previous string, ok bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.exe, u.previous, u.exe != ""
}

// Discard removes a staged program (only a file Fetch or Receive staged).
func (u *Upgrader) Discard(s ports.StagedRelease) {
	if exe, err := u.c.Executable(); err == nil && staged(exe, s.Path) {
		_ = os.Remove(s.Path)
	}
}

// stagePrefix starts the name of every staged program (next to the running one).
const stagePrefix = ".cactustrade-download-"

// staged reports whether path is a program staged next to exe.
func staged(exe, path string) bool {
	return path != "" && filepath.Dir(path) == filepath.Dir(exe) && strings.HasPrefix(filepath.Base(path), stagePrefix)
}

// small downloads a release's SHA256SUMS or signature.
func (u *Upgrader) small(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "cactustrade-upgrade")
	resp, err := u.c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub cannot be reached (%s): %w", err.Error(), domain.ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s for %s: %w", resp.Status, url[strings.LastIndex(url, "/")+1:], domain.ErrUnavailable)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, domain.MaxReleaseSmall+1))
	if err != nil {
		return nil, fmt.Errorf("the download stopped (%s): %w", err.Error(), domain.ErrUnavailable)
	}
	if len(b) > domain.MaxReleaseSmall {
		return nil, domain.Invalid("release", "the release's SHA256SUMS or signature is too large")
	}
	return b, nil
}

// Sibling names a file next to exe: cactustrade.<tag>, or cactustrade.<tag>.exe on Windows.
func Sibling(exe, tag string) string {
	if ext := filepath.Ext(exe); strings.EqualFold(ext, ".exe") {
		return strings.TrimSuffix(exe, ext) + "." + tag + ext
	}
	return exe + "." + tag
}

// counter reports a download's progress.
type counter struct {
	r      io.Reader
	done   int64
	total  int64
	report func(done, total int64)
	last   time.Time
}

func (c *counter) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.done += int64(n)
	if err != nil || time.Since(c.last) > 200*time.Millisecond {
		c.report(c.done, c.total)
		c.last = time.Now()
	}
	return n, err
}
