package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

const (
	testToken = "test-token-not-real"
	filePath  = "learnings/abcd1234/20261208T220000Z-0123456789ab.json"
)

var cfg = ports.HubConfig{Repo: "owner/hub", Branch: "main", Token: testToken}

type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func testClient(t *testing.T, h func(w http.ResponseWriter, r *http.Request, body []byte)) (*Client, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs, s.body = append(s.reqs, r), append(s.body, string(b))
		s.mu.Unlock()
		h(w, r, b)
	}))
	t.Cleanup(srv.Close)
	c := New("0.30.0")
	c.baseURL, c.http = srv.URL, srv.Client()
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, s
}

func TestCreateNeverSendsASha(t *testing.T) {
	c, s := testClient(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.WriteHeader(http.StatusCreated)
	})
	content := []byte(`{"format":"cactustrade-learnings/1"}`)
	if err := c.Create(context.Background(), cfg, filePath, content, "learnings from abcd1234"); err != nil {
		t.Fatal(err)
	}
	r := s.reqs[0]
	if r.Method != http.MethodPut || r.URL.Path != "/repos/owner/hub/contents/"+filePath {
		t.Fatalf("%s %s", r.Method, r.URL.Path)
	}
	if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-GitHub-Api-Version") != APIVersion || r.Header.Get("User-Agent") != "cactusTrade/0.30.0" {
		t.Errorf("headers %v", r.Header)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(s.body[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["sha"]; ok {
		t.Fatal("a sha was sent: GitHub would replace the file")
	}
	if got, _ := base64.StdEncoding.DecodeString(sent["content"]); string(got) != string(content) || sent["branch"] != "main" || sent["message"] == "" {
		t.Errorf("body %v", sent)
	}
}

func TestCreateAnswers(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusUnprocessableEntity: domain.ErrConflict,
		http.StatusConflict:            domain.ErrConflict,
		http.StatusOK:                  domain.ErrUnavailable,
		http.StatusUnauthorized:        domain.ErrForbidden,
		http.StatusForbidden:           domain.ErrForbidden,
		http.StatusNotFound:            domain.ErrNotFound,
		http.StatusBadGateway:          domain.ErrUnavailable,
	} {
		c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"Invalid request. \"sha\" wasn't supplied."}`))
		})
		err := c.Create(context.Background(), cfg, filePath, []byte("{}"), "m")
		if !errors.Is(err, want) {
			t.Errorf("HTTP %d: %v, want %v", status, err, want)
		}
		if err != nil && strings.Contains(err.Error(), testToken) {
			t.Errorf("HTTP %d: the token is in the error", status)
		}
	}
}

func TestCreateRefusesBeforeSending(t *testing.T) {
	c, s := testClient(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { w.WriteHeader(http.StatusCreated) })
	ctx := context.Background()
	if err := c.Create(ctx, cfg, "README.md", []byte("x"), "m"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("other file: %v", err)
	}
	if err := c.Create(ctx, cfg, "learnings/../x.json", []byte("x"), "m"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("traversal: %v", err)
	}
	noToken := cfg
	noToken.Token = ""
	if err := c.Create(ctx, noToken, filePath, []byte("x"), "m"); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("no token: %v", err)
	}
	bad := cfg
	bad.Repo = "owner/hub/../x"
	if err := c.Create(ctx, bad, filePath, []byte("x"), "m"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad repo: %v", err)
	}
	if len(s.reqs) != 0 {
		t.Fatalf("%d requests sent", len(s.reqs))
	}
}

func TestListAndRead(t *testing.T) {
	content := []byte(`{"format":"cactustrade-learnings/1"}`)
	sha := gitBlobSHA(content)
	other := "learnings/ffff0000/20261209T220000Z-ba9876543210.json"
	c, s := testClient(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch {
		case strings.Contains(r.URL.Path, "/git/trees/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"tree": []map[string]any{
				{"path": "README.md", "type": "blob", "sha": sha, "size": 3},
				{"path": "learnings", "type": "tree", "sha": sha},
				{"path": filePath, "type": "blob", "sha": sha, "size": len(content)},
				{"path": other, "type": "blob", "sha": strings.Repeat("a", 40), "size": 10},
				{"path": "learnings/abcd1234/notes.txt", "type": "blob", "sha": sha, "size": 1},
			}, "truncated": false})
		case strings.HasSuffix(r.URL.Path, "/git/blobs/"+sha):
			_, _ = w.Write(content)
		default:
			_, _ = w.Write([]byte("tampered"))
		}
	})
	ctx := context.Background()
	files, err := c.List(ctx, cfg)
	if err != nil || len(files) != 2 || files[0].Path != filePath || files[1].Path != other {
		t.Fatalf("List = %+v, %v", files, err)
	}
	if q := s.reqs[0].URL.RawQuery; q != "recursive=1" || s.reqs[0].URL.Path != "/repos/owner/hub/git/trees/main" {
		t.Errorf("tree request %s?%s", s.reqs[0].URL.Path, q)
	}
	got, err := c.Read(ctx, cfg, files[0])
	if err != nil || string(got) != string(content) {
		t.Fatalf("Read = %q, %v", got, err)
	}
	if _, err := c.Read(ctx, cfg, files[1]); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a blob that does not match its sha: %v", err)
	}
	if _, err := c.Read(ctx, cfg, ports.HubFile{Path: filePath, SHA: sha, Size: domain.MaxBundleBytes + 1}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("too large: %v", err)
	}
	if _, err := c.Read(ctx, cfg, ports.HubFile{Path: filePath, SHA: "../x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad sha: %v", err)
	}
}

func TestListEmptyAndTruncated(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"Git Repository is empty."}`))
	})
	if files, err := c.List(context.Background(), cfg); err != nil || len(files) != 0 {
		t.Errorf("empty: %v, %v", files, err)
	}
	c, _ = testClient(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		_, _ = w.Write([]byte(`{"tree":[],"truncated":true}`))
	})
	if _, err := c.List(context.Background(), cfg); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("truncated: %v", err)
	}
	c, _ = testClient(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Location", "https://example.com/")
		w.WriteHeader(http.StatusMovedPermanently)
	})
	if _, err := c.List(context.Background(), cfg); err == nil {
		t.Error("a redirect was followed")
	}
}

func TestAllowed(t *testing.T) {
	sha := strings.Repeat("0", 40)
	ok := []struct{ method, url string }{
		{"PUT", "https://api.github.com/repos/owner/hub/contents/" + filePath},
		{"GET", "https://api.github.com/repos/owner/hub/git/trees/main?recursive=1"},
		{"GET", "https://api.github.com/repos/owner/hub/git/blobs/" + sha},
	}
	for _, c := range ok {
		u, _ := url.Parse(c.url)
		if !allowed(c.method, u) {
			t.Errorf("%s %s refused", c.method, c.url)
		}
	}
	bad := []struct{ method, url string }{
		{"DELETE", "https://api.github.com/repos/owner/hub/contents/" + filePath},
		{"PATCH", "https://api.github.com/repos/owner/hub/contents/" + filePath},
		{"GET", "https://api.github.com/repos/owner/hub/contents/" + filePath},
		{"PUT", "https://api.github.com/repos/owner/hub/contents/README.md"},
		{"PUT", "https://api.github.com/repos/owner/hub/contents/" + filePath + "?x=1"},
		{"PUT", "http://api.github.com/repos/owner/hub/contents/" + filePath},
		{"PUT", "https://evil.example/repos/owner/hub/contents/" + filePath},
		{"PUT", "https://user:pw@api.github.com/repos/owner/hub/contents/" + filePath},
		{"GET", "https://api.github.com/repos/owner/hub/git/trees/main"},
		{"GET", "https://api.github.com/repos/owner/hub/git/trees/main?recursive=1&x=2"},
		{"GET", "https://api.github.com/repos/owner/hub/git/blobs/xyz"},
		{"POST", "https://api.github.com/repos/owner/hub/git/blobs"},
		{"GET", "https://api.github.com/user"},
		{"PUT", "https://api.github.com/repos/owner/hub/collaborators/x"},
	}
	for _, c := range bad {
		u, _ := url.Parse(c.url)
		if allowed(c.method, u) {
			t.Errorf("%s %s allowed", c.method, c.url)
		}
	}
}

// TestAllowlistSource fails when this package names another host or a method beyond GET and
// PUT: the hub only creates, lists and reads.
func TestAllowlistSource(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	host := regexp.MustCompile(`(?i)\b[a-z0-9-]+(\.[a-z0-9-]+)+\.(com|org|net|io|dev|app)\b`)
	method := regexp.MustCompile(`http\.Method(Delete|Patch|Post)|"(DELETE|PATCH|POST)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range host.FindAllString(string(b), -1) {
			if h != Host {
				t.Errorf("%s names host %s", f, h)
			}
		}
		if m := method.FindString(string(b)); m != "" {
			t.Errorf("%s uses %s", f, m)
		}
	}
}
