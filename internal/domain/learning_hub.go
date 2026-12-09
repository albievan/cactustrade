package domain

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The learning hub (PLAN R109; owner, 2026-12-08: "commit learnings to github so that any one
// who has the system can download the learnings and watch lists … when uploading learnings i
// must not over write any of the other learnings … click a sync learning button and add all
// the new learnings from other systems"). A GitHub repository holds one file per upload,
// under learnings/<system>/<time>-<hash>.json: a system only ever creates new files, so no
// upload replaces another one (the adapter also never sends GitHub a file's sha, which GitHub
// needs to update a file). A sync imports every file not imported yet.
//
// What is shared: an account's track records as R-multiples (never money: SumNet stays home)
// and its watchlist shares (no account name, no themes, no id of anything but instruments).
// What is imported is shown, and its shares are offered to the watchlist through the usual
// eToro check; it never sizes, skips or ranks an order (D77: only cactusTrade's own closed
// trades may), so it is kept apart from the account's own records.

// LearningBundleFormat names the file format; another format is refused on sync.
const LearningBundleFormat = "cactustrade-learnings/1"

// Bounds of a learning bundle.
const (
	MaxBundleBytes   = 1 << 20 // 1 MiB per file
	MaxBundleRecords = 5_000
	MaxBundleShares  = 1_000
	// HubDir is the folder of the repository that holds the uploads.
	HubDir = "learnings"
)

var (
	hubSystemRE = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	hubPathRE   = regexp.MustCompile(`^learnings/([a-z0-9]{8,32})/(\d{8}T\d{6}Z)-([0-9a-f]{12})\.json$`)
	hubRepoRE   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	hubBranchRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	hubSymbolRE = regexp.MustCompile(`^[A-Za-z0-9.\-_/ ]{0,32}$`)
)

// SharedRecord is one track record in a bundle: its scope and key, the share's symbol for an
// instrument record, the closed trades, the wins and the R sum in basis points. No money.
type SharedRecord struct {
	Scope  RecordScope `json:"scope"`
	Key    string      `json:"key"`
	Symbol string      `json:"symbol,omitempty"`
	N      int64       `json:"n"`
	Wins   int64       `json:"wins"`
	SumRbp int64       `json:"sumRbp"`
}

// Score is the record's shrunk mean R-multiple in basis points, as for a TrackRecord.
func (r SharedRecord) Score() BasisPoints {
	return TrackRecord{Scope: r.Scope, Key: r.Key, N: r.N, Wins: r.Wins, SumRbp: r.SumRbp}.Score()
}

// SharedShare is one watchlist share in a bundle.
type SharedShare struct {
	Instrument InstrumentID `json:"instrumentId"`
	Symbol     string       `json:"symbol"`
	Market     string       `json:"market"`
}

// LearningBundle is one uploaded file.
type LearningBundle struct {
	Format     string         `json:"format"`
	System     string         `json:"system"`
	UploadedAt time.Time      `json:"uploadedAt"`
	AppVersion string         `json:"appVersion"`
	Platform   Platform       `json:"platform"`
	Records    []SharedRecord `json:"records"`
	Watchlist  []SharedShare  `json:"watchlist"`
}

// ValidHubSystem reports whether id may name a system in the hub (8–32 lower-case letters
// and digits).
func ValidHubSystem(id string) bool { return hubSystemRE.MatchString(id) }

// ValidHubRepo reports whether repo is a GitHub "owner/name".
func ValidHubRepo(repo string) bool { return hubRepoRE.MatchString(repo) }

// ValidHubBranch reports whether b is a branch name the hub may use: letters, digits, ".", "_"
// and "-" (no "/": the branch is one segment of GitHub's tree path), no "..", not ".lock".
func ValidHubBranch(b string) bool {
	return hubBranchRE.MatchString(b) && !strings.Contains(b, "..") && !strings.HasPrefix(b, ".") && !strings.HasSuffix(b, ".lock")
}

// ParseHubPath checks a path in the hub and returns the system that uploaded it; false for
// any other file (it is not read).
func ParseHubPath(p string) (system string, ok bool) {
	m := hubPathRE.FindStringSubmatch(p)
	if m == nil {
		return "", false
	}
	if _, err := time.Parse("20060102T150405Z", m[2]); err != nil {
		return "", false
	}
	return m[1], true
}

// Validate checks a bundle before it is uploaded or after it is read.
// Fingerprint identifies what a bundle shares: its platform, records and watchlist, without
// its system, time or app version. Two uploads with the same fingerprint share the same
// learnings, so the automatic upload (R110) skips a bundle whose fingerprint did not change.
func (b LearningBundle) Fingerprint() string {
	recs := append([]SharedRecord{}, b.Records...)
	slices.SortFunc(recs, func(x, y SharedRecord) int { return cmp.Or(cmp.Compare(x.Scope, y.Scope), cmp.Compare(x.Key, y.Key)) })
	shares := append([]SharedShare{}, b.Watchlist...)
	slices.SortFunc(shares, func(x, y SharedShare) int { return cmp.Compare(x.Instrument, y.Instrument) })
	data, err := json.Marshal(struct {
		Platform  Platform       `json:"platform"`
		Records   []SharedRecord `json:"records"`
		Watchlist []SharedShare  `json:"watchlist"`
	}{b.Platform, recs, shares})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (b LearningBundle) Validate() error {
	switch {
	case b.Format != LearningBundleFormat:
		return Invalid("format", "must be "+LearningBundleFormat)
	case !ValidHubSystem(b.System):
		return Invalid("system", "8 to 32 lower-case letters and digits")
	case b.UploadedAt.IsZero():
		return Invalid("uploadedAt", "is required")
	case len(b.AppVersion) > 32:
		return Invalid("appVersion", "at most 32 bytes")
	case len(b.Records) > MaxBundleRecords:
		return Invalid("records", "too many")
	case len(b.Watchlist) > MaxBundleShares:
		return Invalid("watchlist", "too many")
	case b.Platform != "" && !validPlatform(b.Platform):
		return Invalid("platform", "unknown platform")
	}
	seen := map[RecordRef]bool{}
	for _, r := range b.Records {
		tr := TrackRecord{Scope: r.Scope, Key: r.Key, N: r.N, Wins: r.Wins, SumRbp: r.SumRbp}
		if err := tr.Validate(); err != nil {
			return err
		}
		if seen[tr.Ref()] {
			return Invalid("records", "record "+string(r.Scope)+" "+r.Key+" twice")
		}
		seen[tr.Ref()] = true
		if !hubSymbolRE.MatchString(r.Symbol) || r.N > 1_000_000 || r.SumRbp > r.N*int64(OutcomeMaxRbp) || r.SumRbp < r.N*int64(OutcomeMinRbp) {
			return Invalid("records", "record "+string(r.Scope)+" "+r.Key+" is out of range")
		}
	}
	ids := map[InstrumentID]bool{}
	for _, s := range b.Watchlist {
		if s.Instrument <= 0 || ids[s.Instrument] {
			return Invalid("watchlist", "instrument ids must be positive and unique")
		}
		ids[s.Instrument] = true
		if !hubSymbolRE.MatchString(s.Symbol) || len(s.Market) > 32 {
			return Invalid("watchlist", "share "+s.Symbol+" is not valid")
		}
	}
	return nil
}

// BundleOf is the bundle of an account's records and watchlist: the records lose their money
// (SumNet), the shares keep instrument, symbol and market. symbols names the instrument
// records' shares (missing = no symbol).
func BundleOf(system, appVersion string, platform Platform, at time.Time, records []TrackRecord, symbols map[InstrumentID]string, shares []SharedShare) LearningBundle {
	b := LearningBundle{
		Format: LearningBundleFormat, System: system, UploadedAt: at.UTC().Truncate(time.Second), AppVersion: appVersion,
		Platform: platform, Records: make([]SharedRecord, 0, len(records)), Watchlist: append([]SharedShare{}, shares...),
	}
	for _, r := range records {
		sr := SharedRecord{Scope: r.Scope, Key: r.Key, N: r.N, Wins: r.Wins, SumRbp: r.SumRbp}
		if r.Scope == ScopeInstrument {
			if id, ok := instrumentKey(r.Key); ok {
				sr.Symbol = symbols[id]
			}
		}
		b.Records = append(b.Records, sr)
	}
	slices.SortFunc(b.Records, func(x, y SharedRecord) int { return cmp.Or(cmp.Compare(x.Scope, y.Scope), cmp.Compare(x.Key, y.Key)) })
	slices.SortFunc(b.Watchlist, func(x, y SharedShare) int { return cmp.Compare(x.Instrument, y.Instrument) })
	return b
}

func instrumentKey(k string) (InstrumentID, bool) {
	var id int64
	for _, c := range k {
		if c < '0' || c > '9' || id > 1e15 {
			return 0, false
		}
		id = id*10 + int64(c-'0')
	}
	return InstrumentID(id), id > 0
}

// EncodeBundle validates b and returns its file and the path it is uploaded at: the system's
// folder, the upload time and the first 12 hex digits of the file's SHA-256. The path is new
// for every different content, so an upload never names another system's file.
func EncodeBundle(b LearningBundle) (path string, data []byte, err error) {
	if err := b.Validate(); err != nil {
		return "", nil, err
	}
	data, err = json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", nil, err
	}
	if len(data) > MaxBundleBytes {
		return "", nil, Invalid("bundle", "larger than 1 MiB")
	}
	sum := sha256.Sum256(data)
	return HubDir + "/" + b.System + "/" + b.UploadedAt.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(sum[:6]) + ".json", data, nil
}

// DecodeBundle reads a file of the hub at path: at most MaxBundleBytes, a valid bundle whose
// system is the folder it was found in.
func DecodeBundle(path string, data []byte) (LearningBundle, error) {
	system, ok := ParseHubPath(path)
	if !ok {
		return LearningBundle{}, Invalid("path", "not a learning file")
	}
	if len(data) > MaxBundleBytes {
		return LearningBundle{}, Invalid("bundle", "larger than 1 MiB")
	}
	var b LearningBundle
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&b); err != nil {
		return LearningBundle{}, Invalid("bundle", "not a learning file: "+err.Error())
	}
	if err := b.Validate(); err != nil {
		return LearningBundle{}, err
	}
	if b.System != system {
		return LearningBundle{}, Invalid("system", "the file names another system than its folder")
	}
	return b, nil
}

// SharedLearning is a bundle this system uploaded or imported, as stored.
type SharedLearning struct {
	ID         string
	Path       string
	System     string
	Own        bool // uploaded by this system
	AccountID  string
	UploadedAt time.Time
	ImportedAt time.Time
	Records    int
	Shares     int
	Body       []byte // the file as read or uploaded
}

// Validate checks a shared learning before it is stored.
func (s SharedLearning) Validate() error {
	switch {
	case s.ID == "" || len(s.ID) > 64:
		return Invalid("id", "1 to 64 bytes")
	case len(s.Path) > 255:
		return Invalid("path", "at most 255 bytes")
	case s.UploadedAt.IsZero() || s.ImportedAt.IsZero():
		return Invalid("uploadedAt", "is required")
	case len(s.Body) == 0 || len(s.Body) > MaxBundleBytes:
		return Invalid("body", "1 byte to 1 MiB")
	case len(s.AccountID) > 64:
		return Invalid("accountId", "at most 64 bytes")
	}
	if sys, ok := ParseHubPath(s.Path); !ok || sys != s.System {
		return Invalid("path", "not a learning file of system "+s.System)
	}
	return nil
}

// CombinedRecord is the learnings of other systems on one scope and key, added up.
type CombinedRecord struct {
	SharedRecord
	Systems int
}

// CombineShared adds up the records of other systems per scope and key, most closed trades
// first. A system's records are cumulative, so only its latest bundle (by upload time) of each
// platform counts; own bundles are left out (they are this system's own records).
func CombineShared(bundles []LearningBundle, own string) []CombinedRecord {
	type src struct {
		system   string
		platform Platform
	}
	latest := map[src]LearningBundle{}
	for _, b := range bundles {
		k := src{b.System, b.Platform}
		if cur, ok := latest[k]; b.System != own && (!ok || b.UploadedAt.After(cur.UploadedAt)) {
			latest[k] = b
		}
	}
	by := map[RecordRef]*CombinedRecord{}
	for _, b := range latest {
		for _, r := range b.Records {
			ref := RecordRef{r.Scope, r.Key}
			c := by[ref]
			if c == nil {
				c = &CombinedRecord{SharedRecord: SharedRecord{Scope: r.Scope, Key: r.Key}}
				by[ref] = c
			}
			c.N += r.N
			c.Wins += r.Wins
			c.SumRbp += r.SumRbp
			c.Symbol = cmp.Or(c.Symbol, r.Symbol)
			c.Systems++
		}
	}
	out := make([]CombinedRecord, 0, len(by))
	for _, c := range by {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(x, y CombinedRecord) int {
		return cmp.Or(cmp.Compare(y.N, x.N), cmp.Compare(x.Scope, y.Scope), cmp.Compare(x.Key, y.Key))
	})
	return out
}

func validPlatform(p Platform) bool {
	_, err := ParsePlatform(string(p))
	return err == nil
}
