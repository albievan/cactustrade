package release

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// testKey is a throw-away release key and its allowed-signers line.
type testKey struct {
	priv   ed25519.PrivateKey
	signer string
}

func newKey(t *testing.T) testKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	return testKey{priv: priv, signer: Principal + ` namespaces="` + domain.ReleaseNamespace + `" ` + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " test"}
}

// sign makes an SSHSIG signature of msg, as `ssh-keygen -Y sign -n ns` does.
func (k testKey) sign(t *testing.T, ns string, msg []byte) []byte {
	t.Helper()
	s, err := ssh.NewSignerFromKey(k.priv)
	if err != nil {
		t.Fatal(err)
	}
	h := sha512.Sum512(msg)
	signed := append([]byte("SSHSIG"), ssh.Marshal(struct {
		N string
		R []byte
		H string
		D []byte
	}{ns, nil, "sha512", h[:]})...)
	sig, err := s.Sign(rand.Reader, signed)
	if err != nil {
		t.Fatal(err)
	}
	blob := append([]byte("SSHSIG"), ssh.Marshal(struct {
		V uint32
		P []byte
		N string
		R []byte
		H string
		S []byte
	}{1, s.PublicKey().Marshal(), ns, nil, "sha512", ssh.Marshal(sig)})...)
	enc := base64.StdEncoding.EncodeToString(blob)
	var b strings.Builder
	b.WriteString("-----BEGIN SSH SIGNATURE-----\n")
	for len(enc) > 70 {
		b.WriteString(enc[:70] + "\n")
		enc = enc[70:]
	}
	b.WriteString(enc + "\n-----END SSH SIGNATURE-----\n")
	return []byte(b.String())
}

func TestVerify(t *testing.T) {
	k, other := newKey(t), newKey(t)
	msg := []byte("abc  cactustrade-linux-amd64\n")
	good := k.sign(t, domain.ReleaseNamespace, msg)
	if err := Verify(k.signer, Principal, domain.ReleaseNamespace, msg, good); err != nil {
		t.Fatalf("a good signature: %v", err)
	}
	for _, tc := range []struct {
		name, signer, principal string
		msg, sig                []byte
		want                    string
	}{
		{"changed message", k.signer, Principal, []byte("abd  cactustrade-linux-amd64\n"), good, "does not match"},
		{"another key", other.signer, Principal, msg, good, "not by the release key"},
		{"another namespace", k.signer, Principal, msg, k.sign(t, "file", msg), `for "file"`},
		{"another principal", k.signer, "someone", msg, good, "not for"},
		{"key may not sign it", strings.Replace(k.signer, `namespaces="`+domain.ReleaseNamespace+`"`, `namespaces="git"`, 1), Principal, msg, good, "may not sign"},
		{"no key", "", Principal, msg, good, "not for"},
		{"not armored", k.signer, Principal, msg, []byte("hello"), "not an armored"},
		{"cut off", k.signer, Principal, msg, good[:60], "incomplete"},
		{"not base64", k.signer, Principal, msg, []byte("-----BEGIN SSH SIGNATURE-----\n@@@\n-----END SSH SIGNATURE-----"), "cannot be decoded"},
		{"not SSHSIG", k.signer, Principal, msg, []byte("-----BEGIN SSH SIGNATURE-----\nAAAA\n-----END SSH SIGNATURE-----"), "not an SSH signature"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Verify(tc.signer, tc.principal, domain.ReleaseNamespace, tc.msg, tc.sig)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestVerifyOpenSSH: a signature made by ssh-keygen -Y sign (as scripts/release-sign.sh makes
// it) verifies, and one over other text does not: the Go check is OpenSSH's.
func TestVerifyOpenSSH(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "release")
	run := func(stdin []byte, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), "ssh-keygen", args...)
		cmd.Stdin = bytes.NewReader(stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen %v: %v\n%s", args, err, out)
		}
	}
	run(nil, "-q", "-t", "ed25519", "-N", "", "-C", "test", "-f", key)
	sums := filepath.Join(dir, "SHA256SUMS")
	msg := []byte("0123  cactustrade-darwin-arm64\n")
	if err := os.WriteFile(sums, msg, 0o600); err != nil {
		t.Fatal(err)
	}
	run(nil, "-q", "-Y", "sign", "-f", key, "-n", domain.ReleaseNamespace, sums)
	pub, _ := os.ReadFile(key + ".pub")
	sig, _ := os.ReadFile(sums + ".sig")
	signer := Principal + ` namespaces="` + domain.ReleaseNamespace + `" ` + strings.TrimSpace(string(pub))
	if err := Verify(signer, Principal, domain.ReleaseNamespace, msg, sig); err != nil {
		t.Fatalf("ssh-keygen's signature: %v", err)
	}
	if err := Verify(signer, Principal, domain.ReleaseNamespace, []byte("other"), sig); err == nil {
		t.Fatal("ssh-keygen's signature over other text verified")
	}
}

// fakeRelease serves a releases page: /latest redirects to tag v<version>; /download/v<v>/
// has the program, SHA256SUMS and its signature.
type fakeRelease struct {
	version  string
	program  []byte
	sums     []byte
	sig      []byte
	noSig    bool
	noLatest bool
	hits     atomic.Int32
}

func (f *fakeRelease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch p := r.URL.Path; {
	case p == "/releases/latest":
		f.hits.Add(1)
		if f.noLatest {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/releases/tag/v"+f.version, http.StatusFound)
	case p == "/releases/download/v"+f.version+"/"+domain.ReleaseSums:
		_, _ = w.Write(f.sums)
	case p == "/releases/download/v"+f.version+"/"+domain.ReleaseSig && !f.noSig:
		_, _ = w.Write(f.sig)
	case strings.HasPrefix(p, "/releases/download/v"+f.version+"/cactustrade-"):
		_, _ = w.Write(f.program)
	default:
		http.NotFound(w, r)
	}
}

// release makes a signed release of program for linux/amd64.
func release(t *testing.T, k testKey, version string, program []byte) *fakeRelease {
	t.Helper()
	h := sha256.Sum256(program)
	sums := []byte(hex.EncodeToString(h[:]) + "  cactustrade-linux-amd64\n" + strings.Repeat("0", 64) + "  cactustrade-windows-amd64.exe\n")
	return &fakeRelease{version: version, program: program, sums: sums, sig: k.sign(t, domain.ReleaseNamespace, sums)}
}

// env is an Upgrader whose running program is a file in a temporary folder, and whose
// staged programs "run" by printing their own content.
func env(t *testing.T, k testKey, f *fakeRelease) (*Upgrader, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "cactustrade")
	if err := os.WriteFile(exe, []byte("0.7.0 (build 156)"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := New(Config{
		Signer: k.signer, Releases: srv.URL + "/releases/", GOOS: "linux", GOARCH: "amd64", HTTP: srv.Client(),
		Executable: func() (string, error) { return exe, nil },
		Run: func(_ context.Context, path string) (string, error) {
			b, err := os.ReadFile(path)
			if bytes.HasPrefix(b, []byte("crash")) {
				return "", errors.New("exec format error")
			}
			return string(b), err
		},
	})
	return u, exe
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpgradeFromRelease(t *testing.T) {
	k := newKey(t)
	f := release(t, k, "0.8.0", []byte("0.8.0 (build 160)"))
	u, exe := env(t, k, f)
	if got, err := u.Installable(); err != nil || got != exe {
		t.Fatalf("Installable = %q, %v", got, err)
	}
	v, err := u.Latest(context.Background(), false)
	if err != nil || v != "0.8.0" {
		t.Fatalf("Latest = %q, %v", v, err)
	}
	if _, err := u.Latest(context.Background(), false); err != nil || f.hits.Load() != 1 {
		t.Fatalf("the latest version is not cached: %d asks, %v", f.hits.Load(), err)
	}
	if _, err := u.Latest(context.Background(), true); err != nil || f.hits.Load() != 2 {
		t.Fatalf("refresh did not ask again: %d", f.hits.Load())
	}
	var last int64
	s, err := u.Fetch(context.Background(), "0.8.0", func(done, _ int64) { last = done })
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != "0.8.0" || s.Build != "160" || !staged(exe, s.Path) || last != int64(len(f.program)) {
		t.Fatalf("staged %+v, progress %d", s, last)
	}
	if _, _, ok := u.Installed(); ok {
		t.Fatal("installed before Install")
	}
	prev, err := u.Install(s)
	if err != nil {
		t.Fatal(err)
	}
	if prev != exe+".old" || read(t, exe) != "0.8.0 (build 160)" || read(t, prev) != "0.7.0 (build 156)" {
		t.Fatalf("after install: %s = %q, %s = %q", exe, read(t, exe), prev, read(t, prev))
	}
	if e, p, ok := u.Installed(); !ok || e != exe || p != prev {
		t.Fatalf("Installed = %q %q %v", e, p, ok)
	}
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the staged file is still there")
	}
	// Two upgrades at once (the web UI and a terminal) stage separate files.
	a, errA := u.Receive(context.Background(), bytes.NewReader(f.program), f.sums, f.sig)
	b, errB := u.Receive(context.Background(), bytes.NewReader(f.program), f.sums, f.sig)
	if errA != nil || errB != nil || a.Path == b.Path {
		t.Fatalf("concurrent staging: %q %q %v %v", a.Path, b.Path, errA, errB)
	}
	u.Discard(a)
	u.Discard(b)
	// A second upgrade replaces the last .old.
	s2, err := u.Receive(context.Background(), bytes.NewReader(f.program), f.sums, f.sig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Install(s2); err != nil || read(t, exe+".old") != "0.8.0 (build 160)" {
		t.Fatalf("second install: %v", err)
	}
}

func TestUpgradeRefusals(t *testing.T) {
	k, other := newKey(t), newKey(t)
	program := []byte("0.8.0 (build 160)")
	for _, tc := range []struct {
		name   string
		change func(f *fakeRelease)
		want   string
		is     error
	}{
		{"changed program", func(f *fakeRelease) { f.program = []byte("0.8.0 (build 666)") }, "checksum", domain.ErrInvalid},
		{"changed SHA256SUMS", func(f *fakeRelease) {
			f.sums = bytes.Replace(f.sums, []byte("  cactustrade-windows"), []byte("  cactustrade-windowz"), 1)
		}, "not signed", domain.ErrInvalid},
		{"another key", func(f *fakeRelease) { f.sig = other.sign(t, domain.ReleaseNamespace, f.sums) }, "not signed", domain.ErrInvalid},
		{"unsigned", func(f *fakeRelease) { f.noSig = true }, "unsigned release is never installed", domain.ErrUnavailable},
		{"no program for this system", func(f *fakeRelease) {
			f.sums = []byte(strings.Repeat("0", 64) + "  cactustrade-windows-amd64.exe\n")
			f.sig = k.sign(t, domain.ReleaseNamespace, f.sums)
		}, "no program for this system", domain.ErrInvalid},
		{"does not run here", func(f *fakeRelease) { f.program = []byte("crash"); f.resign(t, k) }, "does not run on this system", domain.ErrInvalid},
		{"not cactustrade", func(f *fakeRelease) { f.program = []byte("hello world"); f.resign(t, k) }, "not a cactustrade release", domain.ErrInvalid},
		{"too large", func(f *fakeRelease) { f.program = make([]byte, domain.MaxReleaseBinary+1); f.resign(t, k) }, "larger than", domain.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := release(t, k, "0.8.0", program)
			tc.change(f)
			u, exe := env(t, k, f)
			_, err := u.Fetch(context.Background(), "0.8.0", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, tc.is) {
				t.Fatalf("err = %v, want %q (%v)", err, tc.want, tc.is)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), stagePrefix+"*")); len(left) != 0 {
				t.Fatalf("a refused program was left staged: %v", left)
			}
			if read(t, exe) != "0.7.0 (build 156)" {
				t.Fatal("the running program changed")
			}
		})
	}
	t.Run("an upload is checked the same way", func(t *testing.T) {
		f := release(t, k, "0.8.0", program)
		u, _ := env(t, k, f)
		if _, err := u.Receive(context.Background(), strings.NewReader("evil"), f.sums, f.sig); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("changed upload: %v", err)
		}
		if _, err := u.Receive(context.Background(), bytes.NewReader(program), f.sums, nil); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("upload without a signature: %v", err)
		}
	})
	t.Run("invalid version", func(t *testing.T) {
		u, _ := env(t, k, release(t, k, "0.8.0", program))
		if _, err := u.Fetch(context.Background(), "../../x", nil); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no release published", func(t *testing.T) {
		f := release(t, k, "0.8.0", program)
		f.noLatest = true
		u, _ := env(t, k, f)
		if _, err := u.Latest(context.Background(), true); err == nil || !strings.Contains(err.Error(), "no release is published yet") {
			t.Fatalf("err = %v", err)
		}
	})
}

func (f *fakeRelease) resign(t *testing.T, k testKey) {
	h := sha256.Sum256(f.program)
	f.sums = []byte(hex.EncodeToString(h[:]) + "  cactustrade-linux-amd64\n")
	f.sig = k.sign(t, domain.ReleaseNamespace, f.sums)
}

func TestNotInstallable(t *testing.T) {
	k := newKey(t)
	exe := filepath.Join(t.TempDir(), "cactustrade")
	base := Config{Signer: k.signer, GOOS: "linux", GOARCH: "amd64", Executable: func() (string, error) { return exe, nil }}
	for _, tc := range []struct {
		name   string
		change func(c *Config)
		want   string
	}{
		{"container", func(c *Config) { c.Container = true }, "deploy.sh --upgrade"},
		{"no release key", func(c *Config) { c.Signer = " " }, "no release key"},
		{"no release for the system", func(c *Config) { c.GOOS = "plan9" }, "no releases for plan9/amd64"},
		{"no program path", func(c *Config) { c.Executable = func() (string, error) { return "", errors.New("gone") } }, "cannot be found"},
		{"folder not writable", func(c *Config) {
			c.Executable = func() (string, error) { return filepath.Join(exe, "missing", "cactustrade"), nil }
		}, "may not write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.change(&c)
			u := New(c)
			_, err := u.Installable()
			if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, domain.ErrUnavailable) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := u.Fetch(context.Background(), "1.0.0", nil); err == nil {
				t.Fatal("Fetch went ahead")
			}
			if _, err := u.Install(ports.StagedRelease{Path: filepath.Join(filepath.Dir(exe), stagePrefix+"1")}); err == nil {
				t.Fatal("Install went ahead")
			}
		})
	}
}

func TestInstallOnlyTheStagedFile(t *testing.T) {
	k := newKey(t)
	u, exe := env(t, k, release(t, k, "0.8.0", nil))
	other := filepath.Join(t.TempDir(), "x")
	if _, err := u.Install(ports.StagedRelease{Path: other}); err == nil {
		t.Fatal("installed a file from elsewhere")
	}
	if read(t, exe) != "0.7.0 (build 156)" {
		t.Fatal("the running program changed")
	}
	if _, err := u.Install(ports.StagedRelease{Path: filepath.Join(filepath.Dir(exe), stagePrefix+"gone")}); err == nil {
		t.Fatal("installed a staged file that does not exist")
	}
	// Discard removes only a staged program, never another file.
	keep := filepath.Join(filepath.Dir(exe), "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	u.Discard(ports.StagedRelease{Path: keep})
	u.Discard(ports.StagedRelease{Path: exe})
	if read(t, keep) != "x" || read(t, exe) != "0.7.0 (build 156)" {
		t.Fatal("Discard removed a file that was not staged")
	}
	if read(t, exe) != "0.7.0 (build 156)" {
		t.Fatal("the running program was not put back")
	}
	u.Discard(ports.StagedRelease{})
}

func TestSibling(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/ct/cactustrade":          "/opt/ct/cactustrade.old",
		`C:\ct\cactustrade.exe`:        `C:\ct\cactustrade.old.exe`,
		`C:\ct\CACTUSTRADE.EXE`:        `C:\ct\CACTUSTRADE.old.EXE`,
		"/opt/ct/cactustrade-linux-x1": "/opt/ct/cactustrade-linux-x1.old",
	} {
		if got := Sibling(in, "old"); got != want {
			t.Errorf("sibling(%q) = %q, want %q", in, got, want)
		}
	}
	if a := New(Config{GOOS: "windows", GOARCH: "arm64"}).Asset(); a != "cactustrade-windows-arm64.exe" {
		t.Errorf("asset %q", a)
	}
}

func TestRunVersion(t *testing.T) {
	if _, err := runVersion(context.Background(), filepath.Join(t.TempDir(), "none")); err == nil {
		t.Fatal("ran a missing program")
	}
	exe, err := executable()
	if err != nil || exe == "" {
		t.Fatalf("executable: %q %v", exe, err)
	}
	_ = io.Discard
}
