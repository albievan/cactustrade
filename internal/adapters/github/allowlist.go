// Package github is the learning hub's GitHub client (PLAN R109). This file is its allowlist:
// the ONLY requests it may send. allowlist_test.go fails the build when any other host, path
// or method appears in this package.
//
// The client creates files, lists the repository's tree and reads blobs; nothing else. It
// never updates or deletes a file: GitHub updates a file only when the request carries the
// file's sha, and Create never sends one, so a path that exists answers 422 and nothing is
// replaced. No broker, no money, no credential of any trading platform goes through it.
package github

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/albievan/cactustrade/internal/domain"
)

// Host is GitHub's REST API.
const Host = "api.github.com"

// APIVersion is the REST API version every request asks for.
const APIVersion = "2022-11-28"

// The three requests, as method and path pattern ({repo} = owner/name).
const (
	// CreatePath: PUT, a new file under domain.HubDir (the contents API, without a sha).
	CreatePath = "/repos/{repo}/contents/{path}"
	// TreePath: GET, the branch's tree with recursive=1.
	TreePath = "/repos/{repo}/git/trees/{branch}"
	// BlobPath: GET, one blob as raw bytes.
	BlobPath = "/repos/{repo}/git/blobs/{sha}"
)

var blobSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// allowed reports whether method and u are one of the three requests: https on Host, no
// credentials, port or fragment, a valid repo, a learning file's path for PUT, a valid branch
// with only recursive=1 for the tree, a 40-hex sha for a blob.
func allowed(method string, u *url.URL) bool {
	if u.Scheme != "https" || u.Host != Host || u.User != nil || u.Fragment != "" {
		return false
	}
	rest, ok := strings.CutPrefix(u.EscapedPath(), "/repos/")
	if !ok {
		return false
	}
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) < 4 || !domain.ValidHubRepo(parts[0]+"/"+parts[1]) {
		return false
	}
	switch tail := parts[2] + "/" + parts[3]; {
	case method == "PUT" && strings.HasPrefix(tail, "contents/"):
		_, ok := domain.ParseHubPath(strings.TrimPrefix(tail, "contents/"))
		return ok && u.RawQuery == ""
	case method == "GET" && strings.HasPrefix(tail, "git/trees/"):
		return domain.ValidHubBranch(strings.TrimPrefix(tail, "git/trees/")) && u.RawQuery == "recursive=1"
	case method == "GET" && strings.HasPrefix(tail, "git/blobs/"):
		return blobSHA.MatchString(strings.TrimPrefix(tail, "git/blobs/")) && u.RawQuery == ""
	}
	return false
}
