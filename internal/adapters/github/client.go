package github

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Response bounds.
const (
	maxTree  = 8 << 20               // a tree listing
	maxBlob  = domain.MaxBundleBytes // a learning file
	maxError = 4 << 10               // an error body (its message is shown)
	timeout  = 30 * time.Second      // per request
	maxFiles = 20_000                // files listed under domain.HubDir
	treeType = "blob"                // a file in a tree
	rawBlob  = "application/vnd.github.raw+json"
	jsonType = "application/vnd.github+json"
)

// Client is the learning hub on GitHub. It satisfies ports.LearningHub.
type Client struct {
	http    *http.Client
	agent   string
	baseURL string // "https://api.github.com"; tests point it at a test server
}

var _ ports.LearningHub = (*Client)(nil)

// New returns the client; version goes into the User-Agent ("cactusTrade/<version>").
func New(version string) *Client {
	return &Client{
		http: &http.Client{
			Timeout: timeout,
			// No redirect is followed: a moved repository is an error the admin fixes.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		agent:   "cactusTrade/" + version,
		baseURL: "https://" + Host,
	}
}

// Create adds a new file. It never sends a sha, so GitHub refuses (422) to replace a file
// that exists: that answers domain.ErrConflict.
func (c *Client) Create(ctx context.Context, cfg ports.HubConfig, path string, content []byte, message string) error {
	if _, ok := domain.ParseHubPath(path); !ok {
		return fmt.Errorf("github.Create: %q is not a learning file: %w", path, domain.ErrInvalid)
	}
	if cfg.Token == "" {
		return fmt.Errorf("github.Create: no token is set: %w", domain.ErrUnavailable)
	}
	body, err := json.Marshal(map[string]string{
		"message": message, "content": base64.StdEncoding.EncodeToString(content), "branch": cfg.Branch,
	})
	if err != nil {
		return fmt.Errorf("github.Create: %w", err)
	}
	resp, err := c.do(ctx, cfg, http.MethodPut, "/repos/"+cfg.Repo+"/contents/"+path, "", bytes.NewReader(body), jsonType)
	if err != nil {
		return fmt.Errorf("github.Create: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		return nil
	case http.StatusOK:
		// 200 is GitHub's answer to an update, which needs a sha this client never sends.
		return fmt.Errorf("github.Create: GitHub answered as for an update: %w", domain.ErrUnavailable)
	case http.StatusUnprocessableEntity, http.StatusConflict:
		return fmt.Errorf("github.Create: %s exists: %w", path, domain.ErrConflict)
	}
	return fmt.Errorf("github.Create: %w", statusError(resp))
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
}

// List returns every file under domain.HubDir on the branch; an empty repository has none.
func (c *Client) List(ctx context.Context, cfg ports.HubConfig) ([]ports.HubFile, error) {
	resp, err := c.do(ctx, cfg, http.MethodGet, "/repos/"+cfg.Repo+"/git/trees/"+cfg.Branch, "recursive=1", nil, jsonType)
	if err != nil {
		return nil, fmt.Errorf("github.List: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict { // "Git Repository is empty."
		return []ports.HubFile{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github.List: %w", statusError(resp))
	}
	var tree struct {
		Tree      []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTree)).Decode(&tree); err != nil {
		return nil, fmt.Errorf("github.List: %w: %w", err, domain.ErrUnavailable)
	}
	if tree.Truncated {
		return nil, fmt.Errorf("github.List: the repository has more files than GitHub lists at once: %w", domain.ErrUnavailable)
	}
	out := []ports.HubFile{}
	for _, e := range tree.Tree {
		if e.Type != treeType || !blobSHA.MatchString(e.SHA) {
			continue
		}
		if _, ok := domain.ParseHubPath(e.Path); !ok {
			continue
		}
		out = append(out, ports.HubFile{Path: e.Path, SHA: e.SHA, Size: e.Size})
		if len(out) > maxFiles {
			return nil, fmt.Errorf("github.List: more than %d learning files: %w", maxFiles, domain.ErrUnavailable)
		}
	}
	return out, nil
}

// Read returns a file's bytes, refused when larger than a learning file or when they do not
// match the blob's sha.
func (c *Client) Read(ctx context.Context, cfg ports.HubConfig, f ports.HubFile) ([]byte, error) {
	if !blobSHA.MatchString(f.SHA) {
		return nil, fmt.Errorf("github.Read: bad sha: %w", domain.ErrInvalid)
	}
	if f.Size > maxBlob {
		return nil, fmt.Errorf("github.Read: %s is larger than 1 MiB: %w", f.Path, domain.ErrInvalid)
	}
	resp, err := c.do(ctx, cfg, http.MethodGet, "/repos/"+cfg.Repo+"/git/blobs/"+f.SHA, "", nil, rawBlob)
	if err != nil {
		return nil, fmt.Errorf("github.Read: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github.Read: %w", statusError(resp))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBlob+1))
	if err != nil {
		return nil, fmt.Errorf("github.Read: %w: %w", err, domain.ErrUnavailable)
	}
	if len(data) > maxBlob {
		return nil, fmt.Errorf("github.Read: %s is larger than 1 MiB: %w", f.Path, domain.ErrInvalid)
	}
	if gitBlobSHA(data) != f.SHA {
		return nil, fmt.Errorf("github.Read: %s does not match its sha: %w", f.Path, domain.ErrInvalid)
	}
	return data, nil
}

// gitBlobSHA is git's name of a blob: SHA-1 of "blob <size>\0" and the bytes.
func gitBlobSHA(data []byte) string {
	h := sha1.New()
	h.Write([]byte("blob " + strconv.Itoa(len(data)) + "\x00"))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// do sends one allowlisted request. The token goes in the Authorization header only and is
// never part of an error.
func (c *Client) do(ctx context.Context, cfg ports.HubConfig, method, path, query string, body io.Reader, accept string) (*http.Response, error) {
	if !domain.ValidHubRepo(cfg.Repo) || !domain.ValidHubBranch(cfg.Branch) {
		return nil, fmt.Errorf("the repository or branch is not valid: %w", domain.ErrInvalid)
	}
	pub, err := url.Parse("https://" + Host + path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", err, domain.ErrInvalid)
	}
	pub.RawQuery = query
	if !allowed(method, pub) {
		return nil, fmt.Errorf("%s %s is not on the allowlist: %w", method, pub.Path, domain.ErrForbidden)
	}
	target := c.baseURL + pub.EscapedPath()
	if query != "" {
		target += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	req.Header.Set("User-Agent", c.agent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL holds no secret, but keep errors short
		}
		return nil, fmt.Errorf("GitHub could not be reached: %w: %w", err, domain.ErrUnavailable)
	}
	return resp, nil
}

// statusError is GitHub's answer as an error: its status and message (never a header).
func statusError(resp *http.Response) error {
	var e struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxError)).Decode(&e)
	msg := strings.TrimSpace(e.Message)
	if len(msg) > 200 {
		msg = msg[:200]
	}
	text := "GitHub answered HTTP " + strconv.Itoa(resp.StatusCode)
	if msg != "" {
		text += ": " + msg
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("%s (the token was refused): %w", text, domain.ErrForbidden)
	case http.StatusForbidden:
		return fmt.Errorf("%s (the token may not write to this repository, or a rate limit): %w", text, domain.ErrForbidden)
	case http.StatusNotFound:
		return fmt.Errorf("%s (no such repository or branch, or the token cannot see it): %w", text, domain.ErrNotFound)
	}
	return fmt.Errorf("%s: %w", text, domain.ErrUnavailable)
}
