package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Upgrading the single binary from the app (R84, owner 2026-12-03: "i want to be able to
// upgrade the platform if it's a single binary … i want the same process for all the different
// OS platforms"). A release is the GitHub release v<version>: one program per system
// (ReleaseAsset), SHA256SUMS and its signature SHA256SUMS.sig (ssh-keygen -Y sign, namespace
// ReleaseNamespace, OD31). Nothing is installed unless the signature is the built-in release
// key's, the program's checksum is in SHA256SUMS, it runs here and it is newer.

// ReleaseNamespace is the signature namespace of SHA256SUMS (OD31).
const ReleaseNamespace = "cactustrade-release"

// Release files besides the programs.
const (
	ReleaseSums = "SHA256SUMS"
	ReleaseSig  = "SHA256SUMS.sig"
)

// Bounds of what an upgrade reads.
const (
	MaxReleaseBinary = 256 << 20 // a release program is ~30 MiB
	MaxReleaseSmall  = 64 << 10  // SHA256SUMS and its signature
)

// releaseSystems are the systems a release has a program for (make dist).
var releaseSystems = map[string]bool{
	"linux/amd64": true, "linux/arm64": true, "darwin/amd64": true, "darwin/arm64": true,
	"windows/amd64": true, "windows/arm64": true,
}

// ReleaseAsset is the release file of the program for goos/goarch, and whether a release has
// one: cactustrade-<os>-<arch>, with .exe on Windows.
func ReleaseAsset(goos, goarch string) (string, bool) {
	n := "cactustrade-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n, releaseSystems[goos+"/"+goarch]
}

var versionRE = regexp.MustCompile(`^(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})$`)

// ValidVersion reports whether v is a release version: MAJOR.MINOR.PATCH.
func ValidVersion(v string) bool { return versionRE.MatchString(v) }

// NewerVersion reports whether a is a later release than b. An invalid version is never newer,
// and nothing is newer than an invalid one (a development build is upgraded by building it).
func NewerVersion(a, b string) bool {
	pa, pb := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return false
}

var programVersionRE = regexp.MustCompile(`^(\S+) \(build (\S+)\)$`)

// ParseProgramVersion reads what `cactustrade version` prints: "0.7.0 (build 156)".
func ParseProgramVersion(out string) (version, build string, err error) {
	m := programVersionRE.FindStringSubmatch(strings.TrimSpace(out))
	if m == nil || !ValidVersion(m[1]) {
		s := strings.TrimSpace(out)
		if len(s) > 80 {
			s = s[:80]
		}
		return "", "", fmt.Errorf("it is not a cactustrade release: it says %q", s)
	}
	return m[1], m[2], nil
}

var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SumFor finds name's SHA-256 in the text of a SHA256SUMS file ("<hex>  <name>", or
// "<hex> *<name>" in binary mode).
func SumFor(sums, name string) (string, error) {
	for _, l := range strings.Split(sums, "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			h := strings.ToLower(f[0])
			if !sha256RE.MatchString(h) {
				return "", fmt.Errorf("%s has no valid checksum for %s", ReleaseSums, name)
			}
			return h, nil
		}
	}
	return "", fmt.Errorf("%s has no checksum for %s", ReleaseSums, name)
}

// Upgrade job states, in order; failed can follow any of them.
const (
	UpgradeDownloading = "downloading"
	UpgradeChecking    = "checking"
	UpgradeBackingUp   = "backing_up"
	UpgradeInstalling  = "installing"
	UpgradeRestarting  = "restarting"
	UpgradeFailed      = "failed"
)

// UpgradeJob is the one upgrade of this process, as the System page shows it.
type UpgradeJob struct {
	State     string
	From, To  string // versions; To is empty until known (an upload)
	Done      int64  // bytes downloaded so far
	Total     int64  // the program's size (0 = unknown)
	Error     string // when failed
	Backup    string // the database backup taken first
	Previous  string // where the previous program is kept
	By        string
	StartedAt time.Time
}

// Active reports whether the job still runs (only a failed one makes room for another).
func (j UpgradeJob) Active() bool { return j.State != "" && j.State != UpgradeFailed }
