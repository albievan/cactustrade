package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The learning hub (PLAN R109; owner, 2026-12-08: "commit learnings to github so that any one
// who has the system can download the learnings and watch lists … when uploading learnings i
// must not over write any of the other learnings … a sync learning button and add all the new
// learnings from other systems who uploaded their learnings").
//
// Upload writes the current account's latest track records (R-multiples, no money) and its
// watchlist shares as a NEW file in the hub repository: its path is this system's folder, the
// time and the content's hash, and the GitHub client never sends a sha, so GitHub refuses to
// replace any file. Sync reads every file not imported yet, keeps it (shown on the Knowledge
// page) and adds its shares to the current account's watchlist through the usual eToro check.
// What is imported never sizes, skips or ranks an order (D77: only cactusTrade's own closed
// trades may): it is stored apart from the account's records, which no sync touches.

const (
	// settingHub is the hub's repository, branch and this system's id (JSON).
	settingHub = "learnhub"
	// settingHubSync is the last sync: its time and summary (JSON).
	settingHubSync = "learnhub.last_sync"
	// settingHubAuto is the last automatic run (R110): its time and summary (JSON).
	settingHubAuto = "learnhub.auto"
	// credHubToken is the GitHub token (write-only, encrypted like every secret).
	credHubToken = domain.CredentialName("learnhub.github_token")
	// hubMaxFilesPerSync and hubMaxChecksPerSync bound one sync: the files read, and the
	// shares that need eToro's check (the rest are imported by the next sync).
	hubMaxFilesPerSync  = 200
	hubMaxChecksPerSync = 100
	hubMaxTokenLen      = 255
	hubDefaultBranch    = "main"
	// HubDefaultRepo is the learning hub every system uses until an admin sets another
	// (owner, 2026-12-09: "the default repo must be albievan/cactustrade-learnings"). It is
	// public: syncing needs no token; uploading needs the owner's write access (D103).
	HubDefaultRepo = "albievan/cactustrade-learnings"
)

// HubAutoEvery is how often the automatic sync and upload runs (R110), and LearnHubTick how
// often the process asks whether it is due.
const (
	HubAutoEvery = time.Hour
	LearnHubTick = 5 * time.Minute
)

type hubJSON struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	System string `json:"system"`
	// Auto: upload and sync automatically every HubAutoEvery, with AutoAccount's learnings
	// and into its watchlist (R110).
	Auto        bool   `json:"auto,omitempty"`
	AutoAccount string `json:"autoAccount,omitempty"`
}

type hubAutoJSON struct {
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Failed  bool      `json:"failed"`
}

type hubSyncJSON struct {
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
}

// LearningHubSetup is the hub's settings as the UI shows them (the token never: only whether
// one is set).
type LearningHubSetup struct {
	Available bool // the deployment has the GitHub client
	Repo      string
	Branch    string
	System    string // this system's folder in the hub
	TokenSet  bool
	// Auto: the automatic sync and upload is on, for AutoAccount (R110). AutoAt, AutoSummary
	// and AutoFailed are its last run (zero: none yet).
	Auto        bool
	AutoAccount string
	AutoAt      time.Time
	AutoSummary string
	AutoFailed  bool
}

// Configured reports whether a repository is set.
func (h LearningHubSetup) Configured() bool { return h.Repo != "" }

func (s *Service) hubSettings(ctx context.Context) (hubJSON, error) {
	v, err := s.d.Store.Settings().Get(ctx, settingHub)
	if errors.Is(err, domain.ErrNotFound) {
		return hubJSON{Repo: HubDefaultRepo, Branch: hubDefaultBranch}, nil
	}
	if err != nil {
		return hubJSON{}, err
	}
	var h hubJSON
	if err := json.Unmarshal([]byte(v), &h); err != nil {
		return hubJSON{}, fmt.Errorf("the learning hub setting is unreadable: %w", err)
	}
	h.Branch = cmp.Or(h.Branch, hubDefaultBranch)
	return h, nil
}

func (s *Service) hubToken(ctx context.Context) (string, error) {
	t, err := s.d.Secrets.Get(ctx, credHubToken)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	return t, err
}

// LearningHub returns the hub's settings (viewer).
func (s *Service) LearningHub(ctx context.Context, p Principal) (LearningHubSetup, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return LearningHubSetup{}, err
	}
	h, err := s.hubSettings(ctx)
	if err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.LearningHub: %w", err)
	}
	tok, err := s.hubToken(ctx)
	if err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.LearningHub: %w", err)
	}
	out := LearningHubSetup{
		Available: s.d.Hub != nil, Repo: h.Repo, Branch: h.Branch, System: h.System, TokenSet: tok != "",
		Auto: h.Auto, AutoAccount: h.AutoAccount,
	}
	if st, ok := s.hubAutoState(ctx); ok {
		out.AutoAt, out.AutoSummary, out.AutoFailed = st.At, st.Summary, st.Failed
	}
	return out, nil
}

func (s *Service) hubAutoState(ctx context.Context) (hubAutoJSON, bool) {
	v, err := s.d.Store.Settings().Get(ctx, settingHubAuto)
	if err != nil {
		return hubAutoJSON{}, false
	}
	var st hubAutoJSON
	if json.Unmarshal([]byte(v), &st) != nil {
		return hubAutoJSON{}, false
	}
	return st, true
}

func (s *Service) putHubAutoState(ctx context.Context, st hubAutoJSON) {
	b, err := json.Marshal(st)
	if err == nil {
		err = s.d.Store.Settings().Set(ctx, settingHubAuto, string(b), s.d.Clock.Now().UTC())
	}
	if err != nil {
		s.d.Log.ErrorContext(ctx, "learning hub: the automatic run is not recorded", "err", err)
	}
}

// SetLearningHub stores the hub's repository and branch, and the token when token is not nil
// ("" removes it). Admin, web UI only. The token is write-only: it is never returned.
func (s *Service) SetLearningHub(ctx context.Context, p Principal, repo, branch string, token *string) (LearningHubSetup, error) {
	if err := s.llmAdmin(p); err != nil {
		return LearningHubSetup{}, err
	}
	if err := s.authorize(p, domain.PermManageSecrets); err != nil && token != nil {
		return LearningHubSetup{}, err
	}
	repo, branch = strings.TrimSpace(repo), cmp.Or(strings.TrimSpace(branch), hubDefaultBranch)
	if repo != "" && !domain.ValidHubRepo(repo) {
		return LearningHubSetup{}, domain.Invalid("repo", "a GitHub repository as owner/name")
	}
	if !domain.ValidHubBranch(branch) {
		return LearningHubSetup{}, domain.Invalid("branch", "letters, digits, '.', '_' and '-' (no '/')")
	}
	if token != nil {
		t := strings.TrimSpace(*token)
		if len(t) > hubMaxTokenLen || strings.ContainsAny(t, " \r\n\t") {
			return LearningHubSetup{}, domain.Invalid("token", "one GitHub token, at most 255 characters")
		}
		if t == "" {
			if err := s.d.Secrets.Delete(ctx, credHubToken); err != nil && !errors.Is(err, domain.ErrNotFound) {
				return LearningHubSetup{}, fmt.Errorf("app.SetLearningHub: %w", err)
			}
		} else if err := s.d.Secrets.Put(ctx, credHubToken, t); err != nil {
			return LearningHubSetup{}, fmt.Errorf("app.SetLearningHub: %w", err)
		}
	}
	h, err := s.hubSettings(ctx)
	if err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.SetLearningHub: %w", err)
	}
	h.Repo, h.Branch = repo, branch
	if repo == "" {
		h.Auto, h.AutoAccount = false, "" // no hub, nothing to run automatically
	}
	if err := s.putHubSettings(ctx, h); err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.SetLearningHub: %w", err)
	}
	detail := "repository " + cmp.Or(repo, "(none)") + ", branch " + branch
	if token != nil {
		detail += ", token changed"
	}
	s.audit(ctx, p, "learnhub.settings", "learnhub", detail)
	return s.LearningHub(ctx, p)
}

func (s *Service) putHubSettings(ctx context.Context, h hubJSON) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return s.d.Store.Settings().Set(ctx, settingHub, string(b), s.d.Clock.Now().UTC())
}

// SetLearningHubAuto switches the automatic sync and upload on or off (R110; owner,
// 2026-12-09: "add functionality to auto sync and upload learnings, this must be a switch on
// the learning hub tile"). On, every HubAutoEvery it uploads the account's learnings when they
// changed since its last upload and syncs the other systems' new files into its watchlist,
// exactly as the buttons do. Admin with trade access to the account, web UI only; audited.
func (s *Service) SetLearningHubAuto(ctx context.Context, p Principal, accountID string, on bool) (LearningHubSetup, error) {
	if err := s.llmAdmin(p); err != nil {
		return LearningHubSetup{}, err
	}
	h, err := s.hubSettings(ctx)
	if err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.SetLearningHubAuto: %w", err)
	}
	target := "learnhub"
	if on {
		v, err := s.agentAccount(ctx, p, accountID, domain.AccessTrade)
		if err != nil {
			return LearningHubSetup{}, err
		}
		if s.d.Hub == nil {
			return LearningHubSetup{}, fmt.Errorf("the learning hub is not available in this deployment: %w", domain.ErrUnavailable)
		}
		if h.Repo == "" {
			return LearningHubSetup{}, domain.Invalid("repo", "set the learning hub's GitHub repository first")
		}
		h.Auto, h.AutoAccount, target = true, v.ID, v.ID
	} else {
		h.Auto = false
	}
	if err := s.putHubSettings(ctx, h); err != nil {
		return LearningHubSetup{}, fmt.Errorf("app.SetLearningHubAuto: %w", err)
	}
	detail := "automatic sync and upload off"
	if on {
		detail = "automatic sync and upload on, every " + HubAutoEvery.String()
	}
	s.audit(ctx, p, "learnhub.auto", target, detail)
	return s.LearningHub(ctx, p)
}

// hubSystem is this system's id in the hub, made on first use: 16 hex digits of the SHA-256
// of a random token. It names the folder this system uploads to; it says nothing about the owner.
func (s *Service) hubSystem(ctx context.Context, h *hubJSON) error {
	if domain.ValidHubSystem(h.System) {
		return nil
	}
	id := s.d.Random.Token()
	if len(id) < 16 {
		return fmt.Errorf("no random id: %w", domain.ErrUnavailable)
	}
	sum := sha256.Sum256([]byte(id))
	h.System = hex.EncodeToString(sum[:8])
	return s.putHubSettings(ctx, *h)
}

// hubReady returns the hub's config, or why it cannot be used.
func (s *Service) hubReady(ctx context.Context, needToken bool) (hubJSON, ports.HubConfig, error) {
	if s.d.Hub == nil {
		return hubJSON{}, ports.HubConfig{}, fmt.Errorf("the learning hub is not available in this deployment: %w", domain.ErrUnavailable)
	}
	h, err := s.hubSettings(ctx)
	if err != nil {
		return hubJSON{}, ports.HubConfig{}, err
	}
	if h.Repo == "" {
		return hubJSON{}, ports.HubConfig{}, domain.Invalid("repo", "an admin sets the learning hub's GitHub repository first (Knowledge page)")
	}
	tok, err := s.hubToken(ctx)
	if err != nil {
		return hubJSON{}, ports.HubConfig{}, err
	}
	if needToken && tok == "" {
		return hubJSON{}, ports.HubConfig{}, domain.Invalid("token", "an admin sets a GitHub token that may write to "+h.Repo+" first (Knowledge page)")
	}
	if err := s.hubSystem(ctx, &h); err != nil {
		return hubJSON{}, ports.HubConfig{}, err
	}
	return h, ports.HubConfig{Repo: h.Repo, Branch: h.Branch, Token: tok}, nil
}

// LearningUpload is what an upload sent.
type LearningUpload struct {
	Path    string
	Records int
	Shares  int
	// Already: the same file was uploaded before (GitHub refused to replace it).
	Already bool
}

// UploadLearnings uploads the account's latest track records and its watchlist
// shares as a new file of the hub (trade access to the account, web UI only). It never
// replaces a file: an existing path answers "already uploaded".
func (s *Service) UploadLearnings(ctx context.Context, p Principal, accountID string) (LearningUpload, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return LearningUpload{}, err
	}
	if p.Via != ViaSession {
		return LearningUpload{}, fmt.Errorf("uploading learnings is only possible from the web UI: %w", domain.ErrForbidden)
	}
	up, _, err := s.uploadLearnings(ctx, v, p, false)
	return up, err
}

// uploadLearnings uploads v's learnings as a new hub file. onlyIfChanged (the automatic run):
// skip, reporting unchanged, when v has nothing to share or shares the same learnings as its
// last upload.
func (s *Service) uploadLearnings(ctx context.Context, v domain.AccountView, p Principal, onlyIfChanged bool) (LearningUpload, bool, error) {
	s.hubMu.Lock()
	defer s.hubMu.Unlock()
	h, cfg, err := s.hubReady(ctx, true)
	if err != nil {
		return LearningUpload{}, false, err
	}
	var records []domain.TrackRecord
	latest, err := s.d.Store.Knowledge().LatestVersion(ctx, v.ID)
	switch {
	case err == nil:
		if records, err = s.d.Store.Knowledge().Records(ctx, v.ID, latest.ID); err != nil {
			return LearningUpload{}, false, fmt.Errorf("app.UploadLearnings: %w", err)
		}
	case !errors.Is(err, domain.ErrNotFound):
		return LearningUpload{}, false, fmt.Errorf("app.UploadLearnings: %w", err)
	}
	items, err := s.d.Store.Watchlist().List(ctx, v.ID)
	if err != nil {
		return LearningUpload{}, false, fmt.Errorf("app.UploadLearnings: %w", err)
	}
	if len(records) == 0 && len(items) == 0 {
		if onlyIfChanged {
			return LearningUpload{}, true, nil
		}
		return LearningUpload{}, false, domain.Invalid("learnings", v.Name+" has learnt nothing yet and its watchlist is empty: nothing to upload")
	}
	symbols := map[domain.InstrumentID]string{}
	shares := make([]domain.SharedShare, 0, len(items))
	for _, it := range items {
		symbols[it.Instrument.ID] = it.Instrument.Symbol
		shares = append(shares, domain.SharedShare{Instrument: it.Instrument.ID, Symbol: it.Instrument.Symbol, Market: string(it.Instrument.Market)})
	}
	for _, r := range records {
		if r.Scope != domain.ScopeInstrument {
			continue
		}
		id, perr := strconv.ParseInt(r.Key, 10, 64)
		if perr != nil || symbols[domain.InstrumentID(id)] != "" {
			continue
		}
		if in, _, gerr := s.d.Store.Instruments().Get(ctx, domain.InstrumentID(id)); gerr == nil {
			symbols[in.ID] = in.Symbol
		}
	}
	now := s.d.Clock.Now().UTC()
	b := domain.BundleOf(h.System, s.cfg.Version, v.OnPlatform(), now, records, symbols, shares)
	if onlyIfChanged && s.lastUploadFingerprint(ctx, v.ID) == b.Fingerprint() {
		return LearningUpload{}, true, nil
	}
	path, data, err := domain.EncodeBundle(b)
	if err != nil {
		return LearningUpload{}, false, err
	}
	msg := fmt.Sprintf("cactusTrade learnings from %s: %d records, %d watchlist shares", h.System, len(b.Records), len(b.Watchlist))
	up := LearningUpload{Path: path, Records: len(b.Records), Shares: len(b.Watchlist)}
	if err := s.d.Hub.Create(ctx, cfg, path, data, msg); errors.Is(err, domain.ErrConflict) {
		up.Already = true
	} else if err != nil {
		return LearningUpload{}, false, fmt.Errorf("app.UploadLearnings: %w", err)
	}
	if _, err := s.d.Store.Knowledge().AddSharedLearning(ctx, domain.SharedLearning{
		ID: s.d.Random.ID(), Path: path, System: h.System, Own: true, AccountID: v.ID, UploadedAt: b.UploadedAt,
		ImportedAt: now, Records: up.Records, Shares: up.Shares, Body: data,
	}); err != nil {
		// The file is in the hub; only this system's list of its uploads misses it.
		s.d.Log.ErrorContext(ctx, "learning hub: the upload is not recorded", "path", path, "err", err)
	}
	s.audit(ctx, p, "learnhub.upload", v.ID, fmt.Sprintf("%s to %s: %d records, %d shares", path, h.Repo, up.Records, up.Shares))
	s.emitFor(ctx, v.ID, p.Username, "learnhub.uploaded", domain.SeverityInfo, "Learnings of "+v.Name+" uploaded",
		fmt.Sprintf("%d track records and %d watchlist shares to %s (%s).", up.Records, up.Shares, h.Repo, path))
	return up, false, nil
}

// lastUploadFingerprint is the fingerprint of the account's latest upload ("" when none).
func (s *Service) lastUploadFingerprint(ctx context.Context, accountID string) string {
	all, err := s.d.Store.Knowledge().SharedLearnings(ctx, 0)
	if err != nil {
		return ""
	}
	var last domain.SharedLearning
	for _, l := range all {
		if l.Own && l.AccountID == accountID && l.UploadedAt.After(last.UploadedAt) {
			last = l
		}
	}
	if last.Path == "" {
		return ""
	}
	b, err := domain.DecodeBundle(last.Path, last.Body)
	if err != nil {
		return ""
	}
	return b.Fingerprint()
}

// LearningSync is what a sync did.
type LearningSync struct {
	Files    int // new files imported
	Skipped  []ImportSkip
	Systems  int // other systems whose files were imported
	Records  int // records in the imported files
	Shares   ImportResult
	More     bool // more files wait for the next sync
	Summary  string
	Upstream int // learning files in the hub
}

// SyncLearnings imports every hub file not imported yet (trade access to the account, web
// UI only): it stores each file (shown on the Knowledge page, never used to size
// an order) and adds its watchlist shares to the current account through the usual check
// (shares already there are kept, none is removed, themes are not touched). A file that is not
// a valid learning file is skipped and reported.
func (s *Service) SyncLearnings(ctx context.Context, p Principal, accountID string) (LearningSync, error) {
	v, err := s.agentAccount(ctx, p, accountID, domain.AccessTrade)
	if err != nil {
		return LearningSync{}, err
	}
	if p.Via != ViaSession {
		return LearningSync{}, fmt.Errorf("syncing learnings is only possible from the web UI: %w", domain.ErrForbidden)
	}
	return s.syncLearnings(ctx, v, p, false)
}

// syncLearnings imports the hub's new files into v. quiet (the automatic run): a sync that
// imported no file is neither audited nor announced.
func (s *Service) syncLearnings(ctx context.Context, v domain.AccountView, p Principal, quiet bool) (LearningSync, error) {
	s.hubMu.Lock()
	defer s.hubMu.Unlock()
	h, cfg, err := s.hubReady(ctx, false)
	if err != nil {
		return LearningSync{}, err
	}
	files, err := s.d.Hub.List(ctx, cfg)
	if err != nil {
		return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
	}
	have, err := s.d.Store.Knowledge().SharedLearningPaths(ctx)
	if err != nil {
		return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
	}
	known := map[string]bool{}
	for _, x := range have {
		known[x] = true
	}
	var fresh []ports.HubFile
	for _, f := range files {
		if sys, ok := domain.ParseHubPath(f.Path); ok && sys != h.System && !known[f.Path] {
			fresh = append(fresh, f)
		}
	}
	slices.SortFunc(fresh, func(a, b ports.HubFile) int { return cmp.Compare(a.Path, b.Path) })
	res := LearningSync{
		Upstream: len(files), Skipped: []ImportSkip{},
		Shares: ImportResult{
			Added: []string{}, Already: []string{}, Skipped: []ImportSkip{}, ThemesCreated: []string{}, ThemesUpdated: []string{},
			ThemesUnchanged: []string{}, ThemesSkipped: []ImportSkip{}, Notes: []string{},
		},
	}
	onList, err := s.watchlistIDs(ctx, v.ID)
	if err != nil {
		return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
	}
	systems, checks := map[string]bool{}, 0
	for i, f := range fresh {
		if i >= hubMaxFilesPerSync || checks >= hubMaxChecksPerSync {
			res.More = true
			break
		}
		data, err := s.d.Hub.Read(ctx, cfg, f)
		if err != nil && !errors.Is(err, domain.ErrInvalid) {
			return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
		}
		var b domain.LearningBundle
		if err == nil {
			b, err = domain.DecodeBundle(f.Path, data)
		}
		if err != nil {
			res.Skipped = append(res.Skipped, ImportSkip{Name: f.Path, Reason: reasonOf(err)})
			continue
		}
		var add []domain.FileShare
		for _, sh := range b.Watchlist {
			if !onList[sh.Instrument] {
				add = append(add, domain.FileShare(sh))
			}
		}
		checks += len(add)
		if err := s.importShares(ctx, v, p.Username, add, true, &res.Shares); err != nil {
			return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
		}
		for _, sh := range add {
			onList[sh.Instrument] = true
		}
		if _, err := s.d.Store.Knowledge().AddSharedLearning(ctx, domain.SharedLearning{
			ID: s.d.Random.ID(), Path: f.Path, System: b.System, UploadedAt: b.UploadedAt, ImportedAt: s.d.Clock.Now().UTC(),
			Records: len(b.Records), Shares: len(b.Watchlist), Body: data,
		}); err != nil {
			return LearningSync{}, fmt.Errorf("app.SyncLearnings: %w", err)
		}
		res.Files++
		res.Records += len(b.Records)
		systems[b.System] = true
	}
	res.Systems = len(systems)
	res.Summary = fmt.Sprintf("%d new files from %d systems (%d records); watchlist: %d added, %d already there, %d refused; %d files skipped",
		res.Files, res.Systems, res.Records, len(res.Shares.Added), len(res.Shares.Already), len(res.Shares.Skipped), len(res.Skipped))
	if res.More {
		res.Summary += "; more files wait: sync again"
	}
	if b, err := json.Marshal(hubSyncJSON{At: s.d.Clock.Now().UTC(), Summary: res.Summary}); err == nil {
		if err := s.d.Store.Settings().Set(ctx, settingHubSync, string(b), s.d.Clock.Now().UTC()); err != nil {
			s.d.Log.ErrorContext(ctx, "learning hub: the last sync is not recorded", "err", err)
		}
	}
	if quiet && res.Files == 0 {
		return res, nil
	}
	s.audit(ctx, p, "learnhub.sync", v.ID, res.Summary)
	s.emitFor(ctx, v.ID, p.Username, "learnhub.synced", domain.SeverityInfo, "Learnings synced into "+v.Name, res.Summary+".")
	return res, nil
}

// AutoLearningHub runs the automatic sync and upload when it is on and due (R110; every
// HubAutoEvery): it uploads the chosen account's learnings when they changed since its last
// upload (a token is needed), then syncs the other systems' new files into its watchlist.
// Both do exactly what the buttons do; nothing here trades or reads an order. A failure is
// recorded and logged, and the next run comes HubAutoEvery later.
func (s *Service) AutoLearningHub(ctx context.Context) {
	if s.d.Hub == nil {
		return
	}
	h, err := s.hubSettings(ctx)
	if err != nil || !h.Auto || h.Repo == "" || h.AutoAccount == "" {
		return
	}
	now := s.d.Clock.Now().UTC()
	if st, ok := s.hubAutoState(ctx); ok && now.Sub(st.At) < HubAutoEvery {
		return
	}
	run := hubAutoJSON{At: now}
	a, err := s.d.Store.Accounts().Get(ctx, h.AutoAccount)
	if err != nil {
		run.Failed, run.Summary = true, "the account is gone: "+reasonOf(err)
		s.putHubAutoState(ctx, run)
		s.d.Log.WarnContext(ctx, "learning hub: automatic run refused", "account", h.AutoAccount, "err", err)
		return
	}
	v := domain.AccountView{Account: a, Access: domain.AccessOwner}
	sys := Principal{Username: "system"}
	var parts []string
	tok, err := s.hubToken(ctx)
	switch {
	case err != nil:
		run.Failed = true
		parts = append(parts, "upload failed: "+reasonOf(err))
	case tok == "":
		parts = append(parts, "upload skipped: no token")
	default:
		up, unchanged, err := s.uploadLearnings(ctx, v, sys, true)
		switch {
		case err != nil:
			run.Failed = true
			parts = append(parts, "upload failed: "+reasonOf(err))
		case unchanged:
			parts = append(parts, "nothing new to upload")
		case up.Already:
			parts = append(parts, "upload already in the hub")
		default:
			parts = append(parts, fmt.Sprintf("uploaded %d records and %d shares (%s)", up.Records, up.Shares, up.Path))
		}
	}
	res, err := s.syncLearnings(ctx, v, sys, true)
	if err != nil {
		run.Failed = true
		parts = append(parts, "sync failed: "+reasonOf(err))
	} else {
		parts = append(parts, "sync: "+res.Summary)
	}
	run.Summary = strings.Join(parts, "; ")
	s.putHubAutoState(ctx, run)
	actx := ports.WithAccount(ctx, a)
	if run.Failed {
		s.d.Log.WarnContext(actx, "learning hub: automatic run failed", "account", a.ID, "summary", run.Summary)
		return
	}
	s.d.Log.InfoContext(actx, "learning hub: automatic run", "account", a.ID, "summary", run.Summary)
}

// watchlistIDs is the set of shares on an account's watchlist.
func (s *Service) watchlistIDs(ctx context.Context, accountID string) (map[domain.InstrumentID]bool, error) {
	items, err := s.d.Store.Watchlist().List(ctx, accountID)
	if err != nil {
		return nil, err
	}
	on := make(map[domain.InstrumentID]bool, len(items))
	for _, it := range items {
		on[it.Instrument.ID] = true
	}
	return on, nil
}

// reasonOf is an invalid file's reason for people.
func reasonOf(err error) string {
	var ve *domain.ValidationError
	if errors.As(err, &ve) {
		return ve.Field + ": " + ve.Reason
	}
	return err.Error()
}

// SharedLearningRow is one uploaded or imported file.
type SharedLearningRow struct {
	Path       string
	System     string
	Own        bool
	AccountID  string
	UploadedAt time.Time
	ImportedAt time.Time
	Records    int
	Shares     int
}

// LearningHubView is the Knowledge page's learning hub card.
type LearningHubView struct {
	Setup    LearningHubSetup
	Uploads  []SharedLearningRow // this system's, newest first
	Imported []SharedLearningRow // other systems', newest first
	Systems  int                 // other systems imported
	// Combined is other systems' latest records added up, most trades first (at most 100).
	Combined []domain.CombinedRecord
	LastSync time.Time
	Summary  string
}

// hubViewRows bounds the rows of each list in the view.
const hubViewRows = 50

// LearningHubView returns the hub's settings, the files uploaded and imported, and the other
// systems' records added up (viewer). Read-only; no order path reads any of it.
func (s *Service) LearningHubView(ctx context.Context, p Principal) (LearningHubView, error) {
	setup, err := s.LearningHub(ctx, p)
	if err != nil {
		return LearningHubView{}, err
	}
	all, err := s.d.Store.Knowledge().SharedLearnings(ctx, 0)
	if err != nil {
		return LearningHubView{}, fmt.Errorf("app.LearningHubView: %w", err)
	}
	out := LearningHubView{Setup: setup, Uploads: []SharedLearningRow{}, Imported: []SharedLearningRow{}, Combined: []domain.CombinedRecord{}}
	var bundles []domain.LearningBundle
	systems := map[string]bool{}
	for _, l := range all {
		row := SharedLearningRow{Path: l.Path, System: l.System, Own: l.Own, UploadedAt: l.UploadedAt, ImportedAt: l.ImportedAt, Records: l.Records, Shares: l.Shares}
		if l.Own {
			row.AccountID = l.AccountID
			if len(out.Uploads) < hubViewRows {
				out.Uploads = append(out.Uploads, row)
			}
			continue
		}
		systems[l.System] = true
		if len(out.Imported) < hubViewRows {
			out.Imported = append(out.Imported, row)
		}
		if b, err := domain.DecodeBundle(l.Path, l.Body); err == nil {
			bundles = append(bundles, b)
		}
	}
	out.Systems = len(systems)
	own := setup.System
	if own == "" {
		own = "-" // no system id yet: every stored file is another system's
	}
	out.Combined = domain.CombineShared(bundles, own)
	if len(out.Combined) > 2*hubViewRows {
		out.Combined = out.Combined[:2*hubViewRows]
	}
	if v, err := s.d.Store.Settings().Get(ctx, settingHubSync); err == nil {
		var j hubSyncJSON
		if json.Unmarshal([]byte(v), &j) == nil {
			out.LastSync, out.Summary = j.At, j.Summary
		}
	}
	return out, nil
}
