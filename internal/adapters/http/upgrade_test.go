package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// stubUpgrader accepts a program whose bytes start with "GOOD".
type stubUpgrader struct {
	mu       sync.Mutex
	received int
	slow     time.Duration // Receive takes this long (a slow link, a long backup)
}

func (*stubUpgrader) Installable() (string, error) { return "/opt/ct/cactustrade", nil }

func (*stubUpgrader) Asset() string                                { return "cactustrade-linux-amd64" }
func (*stubUpgrader) Latest(context.Context, bool) (string, error) { return "10.0.0", nil }
func (*stubUpgrader) Install(ports.StagedRelease) (string, error) {
	return "/opt/ct/cactustrade.old", nil
}
func (*stubUpgrader) Discard(ports.StagedRelease) {}
func (u *stubUpgrader) Fetch(context.Context, string, func(int64, int64)) (ports.StagedRelease, error) {
	return ports.StagedRelease{Path: "/opt/ct/cactustrade.download", Version: "10.0.0", Build: "1"}, nil
}

func (u *stubUpgrader) Receive(_ context.Context, r io.Reader, sums, sig []byte) (ports.StagedRelease, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return ports.StagedRelease{}, err
	}
	time.Sleep(u.slow)
	u.mu.Lock()
	u.received = len(b)
	u.mu.Unlock()
	if !bytes.HasPrefix(b, []byte("GOOD")) || string(sums) != "sums" || string(sig) != "sig" {
		return ports.StagedRelease{}, domain.Invalid("release", "the program's checksum is not the one in the signed SHA256SUMS: not installing")
	}
	return ports.StagedRelease{Path: "/opt/ct/cactustrade.download", Version: "10.0.0", Build: "1"}, nil
}

func upgradeServer(t *testing.T) (*agentTC, *stubUpgrader, *int) {
	t.Helper()
	u := &stubUpgrader{}
	restarts := 0
	x := newAgentTCServer(t, func(d *app.Deps) {
		d.Backups, d.Upgrader = &fakes.Backups{}, u
		d.Restart = func() { restarts++ }
	}, Config{RateLimits: RateLimits{Export: 100}}, slog.New(slog.DiscardHandler))
	admin := app.Principal{UserID: "x", Role: domain.RoleAdmin, Via: app.ViaSession, Username: "admin"}
	if _, err := x.svc.SetBackupRecipients(context.Background(), admin, []string{"age1aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}); err != nil {
		t.Fatal(err)
	}
	return x, u, &restarts
}

// form is a multipart body with the parts in order.
func form(t *testing.T, parts ...[2]string) (string, *bytes.Buffer) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, p := range parts {
		fw, err := w.CreateFormFile(p[0], p[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(p[1]))
	}
	_ = w.Close()
	return w.FormDataContentType(), &b
}

func (x *agentTC) upload(ct string, body io.Reader, hdr ...string) (int, map[string]any) {
	x.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), "POST", x.srv.URL+upgradeUploadPath, body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("X-CSRF-Token", x.csrf)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := x.c.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestUpgradeEndpoints(t *testing.T) {
	x, _, restarts := upgradeServer(t)
	code, m, _ := x.do("GET", "/api/v1/system/upgrade?refresh=true", "")
	if code != 200 || m["current"] != "9.9.9" || m["latest"] != "10.0.0" || m["newer"] != true || m["canInstall"] != true ||
		m["backupReady"] != true || len(m["trading"].([]any)) != 0 || m["asset"] != "cactustrade-linux-amd64" {
		t.Fatalf("status %d %v", code, m)
	}
	if code, _, _ := x.do("POST", "/api/v1/system/upgrade", `{}`); code != 403 {
		t.Fatalf("no CSRF token: %d", code)
	}
	if code, m, _ := x.do("POST", "/api/v1/system/upgrade", `{"version":"newest"}`, x.csrfHdr()...); code != 400 || m["field"] != "version" {
		t.Fatalf("not a version: %d %v", code, m)
	}
	if code, _, _ := x.do("POST", "/api/v1/system/upgrade", `{"bogus":1}`, x.csrfHdr()...); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}
	code, m, _ = x.do("POST", "/api/v1/system/upgrade", `{}`, x.csrfHdr()...)
	if code != 202 || m["from"] != "9.9.9" || m["to"] != "10.0.0" || m["by"] != "admin" {
		t.Fatalf("start %d %v", code, m)
	}
	x.svc.WaitUpgradeForTest()
	_, m, _ = x.do("GET", "/api/v1/system/upgrade", "")
	j := m["job"].(map[string]any)
	if j["state"] != "restarting" || j["previous"] != "/opt/ct/cactustrade.old" || j["backup"] == nil || *restarts != 1 {
		t.Fatalf("job %v, restarts %d", j, *restarts)
	}
	if code, m, _ := x.do("POST", "/api/v1/system/upgrade", `{}`, x.csrfHdr()...); code != 409 {
		t.Fatalf("a second upgrade: %d %v", code, m)
	}
}

func TestUpgradeUpload(t *testing.T) {
	x, u, restarts := upgradeServer(t)
	// refused forms: nothing received, nothing restarted
	for _, tc := range []struct {
		name  string
		parts [][2]string
		code  int
		want  string
	}{
		{"program first", [][2]string{{"program", "GOOD"}, {"sums", "sums"}, {"sig", "sig"}}, 400, "before program"},
		{"no program", [][2]string{{"sums", "sums"}, {"sig", "sig"}}, 400, "are needed"},
		{"unknown part", [][2]string{{"x", "1"}}, 400, "unknown part"},
		{"too large a signature", [][2]string{{"sums", "sums"}, {"sig", strings.Repeat("s", domain.MaxReleaseSmall+1)}}, 400, "too large"},
		{"bad program", [][2]string{{"sums", "sums"}, {"sig", "sig"}, {"program", "EVIL"}}, 400, "checksum"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, body := form(t, tc.parts...)
			code, m := x.upload(ct, body)
			if code != tc.code || !strings.Contains(m["detail"].(string), tc.want) {
				t.Fatalf("%d %v, want %d %q", code, m, tc.code, tc.want)
			}
		})
	}
	if code, _ := x.upload("application/octet-stream", strings.NewReader("GOOD")); code != 415 {
		t.Fatalf("not a form: %d", code)
	}
	if *restarts != 0 {
		t.Fatal("a refused upload restarted")
	}
	// A program larger than the 1 MiB every other request is held to is received whole.
	ct, body := form(t, [2]string{"sums", "sums"}, [2]string{"sig", "sig"}, [2]string{"program", "GOOD" + strings.Repeat("x", 2<<20)})
	code, m := x.upload(ct, body)
	if code != 202 || m["state"] != "restarting" || m["to"] != "10.0.0" || u.received != 4+2<<20 || *restarts != 1 {
		t.Fatalf("upload %d %v (received %d, restarts %d)", code, m, u.received, *restarts)
	}
	// Larger than a release can be: refused before it is read (the client itself will not send
	// a body shorter than it declares, so the handler is asked directly).
	req := httptest.NewRequest("POST", upgradeUploadPath, strings.NewReader("x"))
	req.ContentLength = maxUpgradeBody + 1
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	x.h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("too large: %d %s", rec.Code, rec.Body)
	}
	// Every other request is still held to 1 MiB.
	big := `{"version":"` + strings.Repeat("1", 2<<20) + `"}`
	if code, _, _ := x.do("POST", "/api/v1/system/upgrade", big, x.csrfHdr()...); code != 413 {
		t.Fatalf("a large JSON body: %d", code)
	}
}

// TestUpgradeUploadOutlivesServerTimeouts (R84 review): an upload whose checks, backup and
// install take longer than the server's read and write timeouts is still answered, over
// HTTP/2 as browsers use it; a viewer gets no extra time.
func TestUpgradeUploadOutlivesServerTimeouts(t *testing.T) {
	x, u, restarts := upgradeServer(t)
	u.slow = 600 * time.Millisecond
	srv := httptest.NewUnstartedServer(x.h)
	srv.EnableHTTP2 = true
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.Jar = x.c.Jar // the session cookie (cookies do not depend on the port)
	ct, body := form(t, [2]string{"sums", "sums"}, [2]string{"sig", "sig"}, [2]string{"program", "GOOD"})
	req, _ := http.NewRequestWithContext(context.Background(), "POST", srv.URL+upgradeUploadPath, body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("X-CSRF-Token", x.csrf)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("the upload was cut: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 202 || resp.ProtoMajor != 2 || *restarts != 1 {
		t.Fatalf("%d over %s, restarts %d", resp.StatusCode, resp.Proto, *restarts)
	}
}
