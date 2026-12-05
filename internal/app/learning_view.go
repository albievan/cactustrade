package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// The Knowledge page (PLAN 85.9, D76–D83): what an account learnt after the close, its
// learning mode, "learn now", the reset, the versions and the outcomes. Who may do what:
//   - viewing needs access to the account (any level);
//   - the mode, "learn now" and the reset need the account's owner or an admin, in a web
//     session (never an API key);
//   - apply on a real-money account, and resetting a real-money account's records, need an
//     admin (D76: on a real account only an admin switches apply on; a reset removes the
//     skips and shrinks the records apply, so it is held to the same rule);
//   - every change is audited and announced as an event.
// A track record describes past trades only; it is not a forecast.

// Paging of the knowledge lists.
const (
	knowledgeVersionsDefault = 50
	knowledgeVersionsMax     = 200
	knowledgeOutcomesDefault = 100
	knowledgeOutcomesMax     = 500
	// knowledgeLastLearnScan is how many versions are read to find the latest one that
	// learnt (not a reset).
	knowledgeLastLearnScan = 50
)

// Refusals worded for people.
const (
	msgKnowledgeNotSession = "the learning mode, learn now and the reset are changed in the web UI, not with an API key"
	msgKnowledgeNotOwner   = "only the account's owner or an admin can change its learning"
	msgKnowledgeRealApply  = "on a real-money account only an admin can switch learning to apply (D76)"
	msgKnowledgeRealReset  = "on a real-money account only an admin can reset the track records"
)

// KnowledgeResetPhrase is what is typed to reset an account's track records (D83).
func KnowledgeResetPhrase(accountName string) string { return "RESET KNOWLEDGE " + accountName }

// RecordActionKind names what one record would do to an entry on its own.
type RecordActionKind string

// Record actions as the Knowledge page shows them.
const (
	RecordNone    RecordActionKind = "none"
	RecordSkip    RecordActionKind = "skip"
	RecordShrink  RecordActionKind = "shrink"
	RecordEnlarge RecordActionKind = "enlarge"
)

// RecordView is one track record with what it would do on its own (domain.RecordAction).
type RecordView struct {
	domain.TrackRecord
	// Label is the share's symbol for an instrument record (else the key).
	Label    string
	Action   RecordActionKind
	FactorBp domain.BasisPoints
	Score    domain.BasisPoints
	// MeanRbp is the plain average R-multiple (SumRbp / N, truncated; 0 with no trades).
	MeanRbp int64
}

// KnowledgeVersionView is a version with the name of the user who started it ("" = the
// scheduled learning).
type KnowledgeVersionView struct {
	domain.KnowledgeVersion
	ByName string
}

// KnowledgeView is what the Knowledge page shows for one account.
type KnowledgeView struct {
	Account  domain.AccountView
	Settings domain.KnowledgeSettings
	// Version is the latest version (nil = none yet); Records are its records.
	Version *KnowledgeVersionView
	Records []RecordView
	// LastLearnedAt is the latest version that learnt, not a reset (zero = never).
	LastLearnedAt time.Time
	// LearnNowWhy says why LearnNow would be refused now ("" = it would run).
	LearnNowWhy string
	// CanSetMode: the caller may change the mode; CanApply: also to apply; CanReset: may
	// reset the records.
	CanSetMode, CanApply, CanReset bool
	ResetPhrase                    string
	// FOMCDatesUntil is the last decision day of the FOMC table (D82); FOMCNeedsUpdate is
	// true when it is no more than 60 days ahead ("FOMC dates need updating").
	FOMCDatesUntil  time.Time
	FOMCNeedsUpdate bool
	// CryptoNote says that learning is off for crypto (R96; eToro accounts only, "" on
	// Trading 212, which has no crypto).
	CryptoNote string
}

// recordView is r with its action and label.
func recordView(r domain.TrackRecord, label string) RecordView {
	a := domain.RecordAction(r)
	v := RecordView{TrackRecord: r, Label: label, FactorBp: a.FactorBp, Score: a.Score, Action: RecordNone}
	if v.Label == "" {
		v.Label = r.Key
	}
	if r.N > 0 {
		v.MeanRbp = r.SumRbp / r.N
	}
	switch {
	case a.Skip:
		v.Action = RecordSkip
	case a.FactorBp < domain.FullSize:
		v.Action = RecordShrink
	case a.FactorBp > domain.FullSize:
		v.Action = RecordEnlarge
	}
	return v
}

// knowledgeAccount resolves an account whose learning the caller views: any access, an
// eToro account or a Trading 212 practice account (both agents read their records).
func (s *Service) knowledgeAccount(ctx context.Context, p Principal, accountID string) (domain.AccountView, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return domain.AccountView{}, err
	}
	if accountID == "" {
		return domain.AccountView{}, domain.Invalid("accountId", "required")
	}
	return s.agentAccount(ctx, p, accountID, domain.AccessView)
}

// knowledgeChangeBlocked says why p may not change account v's learning ("" = it may): a web
// session, the account's owner or an admin.
func knowledgeChangeBlocked(p Principal, v domain.AccountView) string {
	switch {
	case p.Via != ViaSession:
		return msgKnowledgeNotSession
	case v.Access != domain.AccessOwner && p.Role != domain.RoleAdmin:
		return msgKnowledgeNotOwner
	}
	return ""
}

// knowledgeAdminOnly says whether changes that may enlarge or un-shrink entries need an
// admin on v: a real-money account (D76).
func knowledgeAdminOnly(p Principal, v domain.AccountView) bool {
	return v.Mode == domain.ModeReal && p.Role != domain.RoleAdmin
}

// Knowledge is the account's learning for the Knowledge page (view access).
func (s *Service) Knowledge(ctx context.Context, p Principal, accountID string) (KnowledgeView, error) {
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return KnowledgeView{}, err
	}
	return s.knowledgeView(ctx, p, v)
}

func (s *Service) knowledgeView(ctx context.Context, p Principal, v domain.AccountView) (KnowledgeView, error) {
	set, err := s.d.Store.Knowledge().Settings(ctx, v.ID)
	if err != nil {
		return KnowledgeView{}, fmt.Errorf("app.Knowledge: reading the learning setting: %w", err)
	}
	out := KnowledgeView{
		Account: v, Settings: set, ResetPhrase: KnowledgeResetPhrase(v.Name),
		FOMCDatesUntil: domain.FOMCDatesUntil(), FOMCNeedsUpdate: domain.FOMCNeedsUpdate(s.d.Clock.Now()),
	}
	if v.OnPlatform() != domain.PlatformTrading212 {
		out.CryptoNote = msgCryptoLearning
	}
	names := s.userNames(ctx)
	latest, has, err := s.latestKnowledge(ctx, v.ID)
	if err != nil {
		return KnowledgeView{}, fmt.Errorf("app.Knowledge: %w", err)
	}
	if has {
		out.Version = &KnowledgeVersionView{KnowledgeVersion: latest, ByName: names(latest.By)}
		recs, err := s.d.Store.Knowledge().Records(ctx, v.ID, latest.ID)
		if err != nil {
			return KnowledgeView{}, fmt.Errorf("app.Knowledge: reading the track records: %w", err)
		}
		syms := s.symbols(ctx)
		out.Records = make([]RecordView, 0, len(recs))
		for _, r := range recs {
			label := ""
			if r.Scope == domain.ScopeInstrument {
				if id, err := strconv.ParseInt(r.Key, 10, 64); err == nil {
					label = syms(domain.InstrumentID(id))
				}
			}
			out.Records = append(out.Records, recordView(r, label))
		}
		vs, err := s.d.Store.Knowledge().Versions(ctx, v.ID, 0, knowledgeLastLearnScan)
		if err != nil {
			return KnowledgeView{}, fmt.Errorf("app.Knowledge: reading the versions: %w", err)
		}
		for _, x := range vs {
			if !x.Reset {
				out.LastLearnedAt = x.CreatedAt
				break
			}
		}
	}
	if why := knowledgeChangeBlocked(p, v); why != "" {
		out.LearnNowWhy = why
	} else {
		out.CanSetMode = true
		out.CanApply = !knowledgeAdminOnly(p, v)
		out.CanReset = out.CanApply
		why, err := s.learnNowBlocked(ctx, v, set.Mode, s.d.Clock.Now().UTC().Truncate(time.Microsecond))
		if err != nil {
			// The page still shows; learn now is not offered (LearnNow checks again).
			why = "it cannot be told now whether learning may run: " + err.Error()
		}
		out.LearnNowWhy = why
	}
	return out, nil
}

// userNames maps user ids to usernames, each read once ("" stays "", an unknown id stays the
// id).
func (s *Service) userNames(ctx context.Context) func(string) string {
	seen := map[string]string{}
	return func(id string) string {
		if id == "" {
			return ""
		}
		if n, ok := seen[id]; ok {
			return n
		}
		n := id
		if u, err := s.d.Store.Users().Get(ctx, id); err == nil {
			n = u.Username
		}
		seen[id] = n
		return n
	}
}

// learnNowStatic says why account v cannot learn now whatever the markets ("" = it can).
func (s *Service) learnNowStatic(ctx context.Context, v domain.AccountView, mode domain.LearnMode) string {
	switch {
	case s.learnPlatform(v.Account) != "":
		return s.learnPlatform(v.Account)
	case !mode.Learns():
		return "learning is off: switch it to observe or apply first"
	case s.rt.resetting.Load():
		return msgResetting
	case v.Tradable() && s.d.Broker == nil:
		return "the eToro client is not configured"
	case !s.hasKeys(ctx, v.Account):
		return "the account has no " + v.OnPlatform().Label() + " keys"
	}
	return ""
}

// learnNowBlocked says why "learn now" would be refused at now ("" = it would run): the
// static reasons, then Learn's own due test (learnDue) without its "already learnt after the
// latest close" — a person may learn again after the close.
func (s *Service) learnNowBlocked(ctx context.Context, v domain.AccountView, mode domain.LearnMode, now time.Time) (string, error) {
	if why := s.learnNowStatic(ctx, v, mode); why != "" {
		return why, nil
	}
	return s.learnDue(ctx, v.Account, now, domain.KnowledgeVersion{}, false)
}

// LearnNow learns from the account's closed trades now (the account's owner or an admin, web
// session): what Learn does after the close, also when the account has learnt since the
// latest close. Refused (domain.ErrConflict, with the reason) while a market it trades is
// open or closed less than LearnAfterClose ago, a position or order of ours is open, learning
// is off or already running, or for an account that does not learn (learnPlatform).
// Read-only towards the broker; audited with the user as the actor, with an event.
func (s *Service) LearnNow(ctx context.Context, p Principal, accountID string) (LearnRun, error) {
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return LearnRun{}, err
	}
	if why := knowledgeChangeBlocked(p, v); why != "" {
		return LearnRun{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	set, err := s.d.Store.Knowledge().Settings(ctx, v.ID)
	if err != nil {
		return LearnRun{}, fmt.Errorf("app.LearnNow: reading the learning setting: %w", err)
	}
	run := LearnRun{AccountID: v.ID, Mode: set.Mode}
	if why := s.learnNowStatic(ctx, v, set.Mode); why != "" {
		return run, fmt.Errorf("learn now: %s: %w", why, domain.ErrConflict)
	}
	if why := s.rt.claimLearn(v.ID); why != "" {
		return run, fmt.Errorf("learn now: %s: %w", why, domain.ErrConflict)
	}
	defer s.rt.releaseLearn(v.ID)
	ctx, cancel := context.WithTimeout(ports.WithAccount(ctx, v.Account), learnTimeout)
	defer cancel()
	latest, has, err := s.latestKnowledge(ctx, v.ID)
	if err != nil {
		return run, fmt.Errorf("app.LearnNow: %w", err)
	}
	now := s.d.Clock.Now().UTC().Truncate(time.Microsecond)
	why, err := s.learnDue(ctx, v.Account, now, domain.KnowledgeVersion{}, false)
	if err != nil {
		return run, fmt.Errorf("app.LearnNow: %w", err)
	}
	if why != "" {
		return run, fmt.Errorf("learn now: %s: %w", why, domain.ErrConflict)
	}
	if v.Tradable() {
		if run.Sync, err = s.SyncTrades(ctx, v.ID); err != nil {
			return run, fmt.Errorf("app.LearnNow: syncing the closed trades first: %w", err)
		}
	}
	run, err = s.learnFrom(ctx, v.Account, now, latest, has, run, p)
	if err != nil {
		return run, fmt.Errorf("app.LearnNow: %w", err)
	}
	return run, nil
}

// SetLearnMode sets how the account uses what it learnt (D76): the account's owner or an
// admin, in a web session; apply on a real-money account by an admin only (switching it away
// from apply is open to the owner too). The same mode again changes nothing. Audited, with
// an event (a warning when apply is switched on).
func (s *Service) SetLearnMode(ctx context.Context, p Principal, accountID string, mode domain.LearnMode) (KnowledgeView, error) {
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return KnowledgeView{}, err
	}
	if why := knowledgeChangeBlocked(p, v); why != "" {
		return KnowledgeView{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	if !mode.Valid() {
		return KnowledgeView{}, domain.Invalid("mode", "off, observe or apply")
	}
	if mode.Applies() && knowledgeAdminOnly(p, v) {
		return KnowledgeView{}, fmt.Errorf("%s: %w", msgKnowledgeRealApply, domain.ErrForbidden)
	}
	old, err := s.d.Store.Knowledge().Settings(ctx, v.ID)
	if err != nil {
		return KnowledgeView{}, fmt.Errorf("app.SetLearnMode: reading the learning setting: %w", err)
	}
	if old.Mode != mode {
		next := domain.KnowledgeSettings{AccountID: v.ID, Mode: mode, UpdatedAt: s.d.Clock.Now().UTC(), UpdatedBy: p.UserID}
		if err := s.d.Store.Knowledge().PutSettings(ctx, next); err != nil {
			return KnowledgeView{}, fmt.Errorf("app.SetLearnMode: %w", err)
		}
		s.audit(ctx, p, "knowledge.mode_changed", v.ID, fmt.Sprintf("old=%s new=%s", old.Mode, mode))
		sev := domain.SeverityInfo
		if mode.Applies() {
			sev = domain.SeverityWarning
		}
		s.emitFor(ctx, v.ID, p.Username, "knowledge.mode_changed", sev, "Learning on "+v.Name+" is now "+string(mode),
			fmt.Sprintf("%s → %s. %s", old.Mode, mode, learnModeText(mode)))
	}
	return s.knowledgeView(ctx, p, v)
}

// learnModeText explains a mode in one sentence.
func learnModeText(m domain.LearnMode) string {
	switch m {
	case domain.LearnOff:
		return "The account neither learns after the close nor uses its track records."
	case domain.LearnApply:
		return "The track records may rank, skip and size entries (50–150 %) inside every risk limit."
	}
	return "The account learns after the close and shows what its track records would do, without changing an order."
}

// ResetKnowledge forgets the account's track records (D83): a new, empty version marked as a
// reset; the earlier versions and the outcomes are kept for the audit. The account's owner or
// an admin, in a web session, an admin on a real-money account; confirm must be
// KnowledgeResetPhrase(name). Refused while learning runs for the account. Audited, with an
// event.
func (s *Service) ResetKnowledge(ctx context.Context, p Principal, accountID, confirm string) (KnowledgeView, error) {
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return KnowledgeView{}, err
	}
	if why := knowledgeChangeBlocked(p, v); why != "" {
		return KnowledgeView{}, fmt.Errorf("%s: %w", why, domain.ErrForbidden)
	}
	if knowledgeAdminOnly(p, v) {
		return KnowledgeView{}, fmt.Errorf("%s: %w", msgKnowledgeRealReset, domain.ErrForbidden)
	}
	if phrase := KnowledgeResetPhrase(v.Name); strings.TrimSpace(confirm) != phrase {
		return KnowledgeView{}, domain.Invalid("confirm", fmt.Sprintf("type %q to confirm", phrase))
	}
	if why := s.rt.claimLearn(v.ID); why != "" {
		return KnowledgeView{}, fmt.Errorf("the track records cannot be reset now: %s: %w", why, domain.ErrConflict)
	}
	ver, err := func() (domain.KnowledgeVersion, error) {
		defer s.rt.releaseLearn(v.ID)
		now := s.d.Clock.Now().UTC().Truncate(time.Microsecond)
		return s.d.Store.Knowledge().CreateVersion(ctx, domain.KnowledgeVersion{
			ID: s.d.Random.ID(), AccountID: v.ID, CreatedAt: now, Reset: true, By: p.UserID,
			Note: "reset by " + p.Username + ": the track records start again from the next closed trade",
		}, nil)
	}()
	if err != nil {
		return KnowledgeView{}, fmt.Errorf("app.ResetKnowledge: %w", err)
	}
	s.audit(ctx, p, "knowledge.reset", v.ID, fmt.Sprintf("version %d (%s): empty; earlier versions and outcomes kept", ver.Seq, ver.ID))
	s.emitFor(ctx, v.ID, p.Username, "knowledge.reset", domain.SeverityWarning, "Track records reset on "+v.Name,
		fmt.Sprintf("Knowledge version %d is empty: the track records start again from the next closed trade. Earlier versions are kept.", ver.Seq))
	return s.knowledgeView(ctx, p, v)
}

// KnowledgeVersions lists the account's versions numbered below beforeSeq (0 = from the
// newest), newest first, at most limit (0 = 50, up to 200; view access).
func (s *Service) KnowledgeVersions(ctx context.Context, p Principal, accountID string, beforeSeq int64, limit int) ([]KnowledgeVersionView, error) {
	switch {
	case limit == 0:
		limit = knowledgeVersionsDefault
	case limit < 1 || limit > knowledgeVersionsMax:
		return nil, domain.Invalid("limit", "must be 1–200")
	}
	if beforeSeq < 0 {
		return nil, domain.Invalid("beforeSeq", "must be positive")
	}
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return nil, err
	}
	vs, err := s.d.Store.Knowledge().Versions(ctx, v.ID, beforeSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("app.KnowledgeVersions: %w", err)
	}
	names := s.userNames(ctx)
	out := make([]KnowledgeVersionView, 0, len(vs))
	for _, x := range vs {
		out = append(out, KnowledgeVersionView{KnowledgeVersion: x, ByName: names(x.By)})
	}
	return out, nil
}

// KnowledgeOutcomes lists the outcomes learnt from the account's closed trades after the
// keyset (before, beforePosition) (zero = from the newest; ports.KnowledgeRepo.Outcomes),
// newest close first, at most limit (0 = 100, up to 500; view access).
func (s *Service) KnowledgeOutcomes(ctx context.Context, p Principal, accountID string, before time.Time, beforePosition int64, limit int) ([]domain.TradeOutcome, error) {
	switch {
	case limit == 0:
		limit = knowledgeOutcomesDefault
	case limit < 1 || limit > knowledgeOutcomesMax:
		return nil, domain.Invalid("limit", "must be 1–500")
	}
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return nil, err
	}
	if beforePosition < 0 || (beforePosition > 0 && before.IsZero()) {
		return nil, domain.Invalid("beforePositionId", "a positive position id, with before")
	}
	os, err := s.d.Store.Knowledge().Outcomes(ctx, v.ID, before, beforePosition, limit)
	if err != nil {
		return nil, fmt.Errorf("app.KnowledgeOutcomes: %w", err)
	}
	return os, nil
}
