package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

func currentAccountKey(userID string) string { return "user." + userID + ".account" }

// effective caps an account access level by the principal's role: a viewer only ever views,
// and trading needs the agent.control permission.
func effective(p Principal, a domain.AccountAccess) domain.AccountAccess {
	if a.AtLeast(domain.AccessTrade) && !p.Can(domain.PermAgentControl) {
		return domain.AccessView
	}
	return a
}

// Accounts lists the accounts the caller owns or was given, with the caller's access.
func (s *Service) Accounts(ctx context.Context, p Principal) ([]domain.AccountView, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return nil, err
	}
	vs, err := s.d.Store.Accounts().ForUser(ctx, p.UserID)
	if err != nil {
		return nil, fmt.Errorf("app.Accounts: %w", err)
	}
	for i := range vs {
		vs[i].Access = effective(p, vs[i].Access)
	}
	return vs, nil
}

// MsgNoAccount explains domain.ErrNoAccount to people.
const MsgNoAccount = "You have no eToro account yet: add one under Platform accounts, or ask an account owner to share theirs"

// account resolves an account the caller trades or works on (agent, scanner, watchlist,
// themes, limits, portfolio, orders) and checks the access it needs. id "" means the
// caller's current account. An account the caller cannot see is "not found"; an account on a
// view-only platform (Trading 212) is refused with domain.ErrViewOnly. This is the one place
// that keeps view-only accounts out of every trading path.
func (s *Service) account(ctx context.Context, p Principal, id string, need domain.AccountAccess) (domain.AccountView, error) {
	v, err := s.anyAccount(ctx, p, id, need)
	if err != nil {
		return domain.AccountView{}, err
	}
	if !v.Tradable() {
		return domain.AccountView{}, fmt.Errorf("%s: %w", v.Name, domain.ErrViewOnly)
	}
	return v, nil
}

// anyAccount resolves an account on any platform for managing it (rename, keys, sharing,
// delete) or viewing it in the overview. id "" means the caller's current account.
func (s *Service) anyAccount(ctx context.Context, p Principal, id string, need domain.AccountAccess) (domain.AccountView, error) {
	vs, err := s.Accounts(ctx, p)
	if err != nil {
		return domain.AccountView{}, err
	}
	if id == "" {
		id = s.currentAccountID(ctx, p, vs)
		if id == "" {
			return domain.AccountView{}, &domain.MissingError{
				What: domain.MissingAccount, Msg: MsgNoAccount, CanFix: s.canFix(p, domain.AccountView{}, domain.MissingAccount), Err: domain.ErrNoAccount,
			}
		}
	}
	i := slices.IndexFunc(vs, func(v domain.AccountView) bool { return v.ID == id })
	if i < 0 {
		return domain.AccountView{}, fmt.Errorf("account: %w", domain.ErrNotFound)
	}
	if !vs[i].Access.AtLeast(need) {
		return domain.AccountView{}, fmt.Errorf("you need %s access to %s: %w", need, vs[i].Name, domain.ErrForbidden)
	}
	ports.NoteAccount(ctx, vs[i].Account) // the request log names it (PLAN 7.2)
	return vs[i], nil
}

// currentAccountID is the caller's chosen account, else the first eToro account they own,
// else the first shared with them. A chosen account may be an eToro account or a Trading 212
// practice account (Agentable, T212-c: chosen with SetCurrentAccount); without a choice only
// eToro accounts are picked, so nothing changes for a user who never chose a Trading 212
// account. Every other account is shown in the overview only.
func (s *Service) currentAccountID(ctx context.Context, p Principal, vs []domain.AccountView) string {
	if v, err := s.d.Store.Settings().Get(ctx, currentAccountKey(p.UserID)); err == nil {
		if slices.ContainsFunc(vs, func(a domain.AccountView) bool { return a.ID == v && a.Agentable() }) {
			return v
		}
	}
	vs = slices.DeleteFunc(slices.Clone(vs), func(v domain.AccountView) bool { return !v.Tradable() })
	for _, v := range vs { // owned first, then shared
		if v.Access == domain.AccessOwner {
			return v.ID
		}
	}
	if len(vs) > 0 {
		return vs[0].ID
	}
	return ""
}

// CurrentAccount is the account the caller is working on ("" view when there is none).
func (s *Service) CurrentAccount(ctx context.Context, p Principal) (domain.AccountView, error) {
	// A Trading 212 practice account chosen as current is current (review of R45.2–R45.5).
	return s.agentAccount(ctx, p, "", domain.AccessView)
}

// SetCurrentAccount switches the caller's current account: an eToro account or a Trading 212
// practice account (T212-c).
func (s *Service) SetCurrentAccount(ctx context.Context, p Principal, id string) (domain.AccountView, error) {
	v, err := s.agentAccount(ctx, p, id, domain.AccessView)
	if err != nil {
		return domain.AccountView{}, err
	}
	if err := s.d.Store.Settings().Set(ctx, currentAccountKey(p.UserID), v.ID, s.d.Clock.Now().UTC()); err != nil {
		return domain.AccountView{}, fmt.Errorf("app.SetCurrentAccount: %w", err)
	}
	return v, nil
}

// brokerCtx is ctx carrying the account for the eToro adapter.
func brokerCtx(ctx context.Context, a domain.AccountView) context.Context {
	return ports.WithAccount(ctx, a.Account)
}

// CreateAccount adds an eToro account owned by the caller (operator or admin). A real
// account can be added and its keys stored, but it trades only after the phase-7 gate.
func (s *Service) CreateAccount(ctx context.Context, p Principal, name string, mode domain.TradingMode) (domain.AccountView, error) {
	return s.CreateAccountOn(ctx, p, domain.PlatformEtoro, name, mode)
}

// platformLabel names a platform for people.
func platformLabel(pl domain.Platform) string { return pl.Label() }

// CreateAccountOn adds an account on a platform ("" = eToro) owned by the caller (operator or
// admin). A Trading 212, Saxo or Tiger account is view-only: it appears in the overview and
// nowhere else.
func (s *Service) CreateAccountOn(ctx context.Context, p Principal, platform domain.Platform, name string, mode domain.TradingMode) (domain.AccountView, error) {
	if err := s.authorize(p, domain.PermAgentControl); err != nil {
		return domain.AccountView{}, err
	}
	name, err := domain.ValidateAccountName(name)
	if err != nil {
		return domain.AccountView{}, err
	}
	if mode != domain.ModeDemo && mode != domain.ModeReal {
		return domain.AccountView{}, domain.Invalid("mode", "demo or real")
	}
	if platform, err = domain.ParsePlatform(string(platform)); err != nil {
		return domain.AccountView{}, err
	}
	now := s.d.Clock.Now().UTC()
	a := domain.Account{ID: s.d.Random.ID(), Name: name, OwnerID: p.UserID, OwnerName: p.Username, Mode: mode, Platform: platform, CreatedAt: now, UpdatedAt: now}
	if err := s.d.Store.Accounts().Create(ctx, a); err != nil {
		return domain.AccountView{}, fmt.Errorf("app.CreateAccount: %w", err)
	}
	s.audit(ctx, p, "account.create", a.ID, "name="+name+" mode="+string(mode)+" platform="+string(platform))
	s.emitFor(ctx, a.ID, p.Username, "account.created", domain.SeverityInfo, platformLabel(platform)+" account "+name+" added ("+string(mode)+")", "")
	return domain.AccountView{Account: a, Access: domain.AccessOwner}, nil
}

// RenameAccount changes an account's name (owner).
func (s *Service) RenameAccount(ctx context.Context, p Principal, id, name string) (domain.AccountView, error) {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return domain.AccountView{}, err
	}
	if v.Name, err = domain.ValidateAccountName(name); err != nil {
		return domain.AccountView{}, err
	}
	v.UpdatedAt = s.d.Clock.Now().UTC()
	if err := s.d.Store.Accounts().Update(ctx, v.Account); err != nil {
		return domain.AccountView{}, fmt.Errorf("app.RenameAccount: %w", err)
	}
	s.audit(ctx, p, "account.rename", v.ID, "name="+v.Name)
	return v, nil
}

// DeleteAccount removes an account, its keys, shares and watchlist (owner, web session),
// only while it is quiescent (PLAN 7.1.2): agent stopped, no open agent position, no order
// that is not final. The account owner's password confirms it (R107; owner, 2026-12-06:
// "the account owner password will confirm deletion of account"): it is checked before
// anything else is looked at, and a wrong one is audited (account.delete_refused) and
// refused with domain.ErrWrongPassword. The environment account comes back on the next
// start while its variables are set.
func (s *Service) DeleteAccount(ctx context.Context, p Principal, id, password string) error {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return err
	}
	if p.Via != ViaSession {
		return fmt.Errorf("only from the web UI: %w", domain.ErrForbidden)
	}
	if v.OwnerID != p.UserID {
		return fmt.Errorf("only %s's owner can delete it: %w", v.Name, domain.ErrForbidden)
	}
	if err := s.checkUserPassword(ctx, p, v.OwnerID, password, v.ID, "account.delete_refused"); err != nil {
		return err
	}
	locks := s.rt.agent(v.ID)
	locks.ctl.Lock()
	defer locks.ctl.Unlock()
	if err := s.quiescent(ctx, p, v, "deleting it"); err != nil {
		return fmt.Errorf("app.DeleteAccount: %w", err)
	}
	if !v.EnvKeys {
		for _, c := range domain.PlatformCredentials(v.OnPlatform()) {
			n, _ := domain.AccountCredentialName(v.Account, c.Key)
			if err := s.d.Secrets.Delete(ctx, n); err != nil && !errors.Is(err, domain.ErrNotFound) {
				return fmt.Errorf("app.DeleteAccount: %w", err)
			}
		}
	}
	if err := s.d.Store.Accounts().Delete(ctx, v.ID); err != nil {
		return fmt.Errorf("app.DeleteAccount: %w", err)
	}
	s.audit(ctx, p, "account.delete", v.ID, "name="+v.Name)
	s.emit(ctx, p.Username, "account.deleted", domain.SeverityWarning, platformLabel(v.OnPlatform())+" account "+v.Name+" deleted", "")
	return nil
}

// quiescent says why an account may not be deleted or have its keys changed now (nil = it
// may; PLAN 7.1.2, 7.1.3): its agent must be stopped (a killed agent needs the kill reset
// first), and no position cactusTrade opened may be open and no order of ours not final —
// the supervisor still has work on them (exits continue whatever the agent state, D21). A
// read error refuses (fail closed). The caller holds the account's ctl lock, so the agent
// cannot be started in between.
func (s *Service) quiescent(ctx context.Context, p Principal, v domain.AccountView, what string) error {
	switch killed, err := s.isKilled(ctx, v.ID); {
	case err != nil:
		return fmt.Errorf("reading the kill switch: %w: %w", err, domain.ErrUnavailable)
	case killed:
		return s.fixable(p, v, domain.MissingSetup(domain.MissingKillReset,
			"The kill switch of "+v.Name+" is on: an admin must reset it, and its positions must be closed, before "+what, domain.ErrConflict))
	}
	switch st, err := s.d.Store.Settings().Get(ctx, agentStateKey(v.ID)); {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return fmt.Errorf("reading the agent state: %w: %w", err, domain.ErrUnavailable)
	case domain.AgentState(st) != domain.AgentStopped:
		return fmt.Errorf("the agent of %s is %s: stop it before %s: %w", v.Name, st, what, domain.ErrConflict)
	}
	switch st, err := s.d.Store.Settings().Get(ctx, agentStateKeyOf(v.ID, domain.AgentCrypto)); {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return fmt.Errorf("reading the crypto agent state: %w: %w", err, domain.ErrUnavailable)
	case domain.AgentState(st) != domain.AgentStopped:
		return fmt.Errorf("the crypto agent of %s is %s: stop it (or reset its kill) before %s: %w", v.Name, st, what, domain.ErrConflict)
	}
	pos, err := s.d.Store.AgentPositions().ListOpen(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("reading the open positions: %w: %w", err, domain.ErrUnavailable)
	}
	ords, err := s.d.Store.Orders().ListOpen(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("reading the open orders: %w: %w", err, domain.ErrUnavailable)
	}
	if len(pos) > 0 || len(ords) > 0 {
		return fmt.Errorf("%s has %d open position(s) and %d order(s) in flight opened by cactusTrade: wait until they are closed (a long at a loss may be kept open for days: Force close closes it now) before %s: %w",
			v.Name, len(pos), len(ords), what, domain.ErrConflict)
	}
	return nil
}

// AccountKeys says which of an account's credentials are set and where from — never their
// values. APIKeySet and UserKeySet are the platform's first two credentials (the older API).
type AccountKeys struct {
	APIKeySet, UserKeySet bool
	FromEnvironment       bool
	// Complete: enough is set to read the account (domain.CredentialsComplete).
	Complete    bool
	Credentials []AccountCredential
	// ConnectRedirectURI is the address to register with a platform that signs in through
	// the browser (Saxo), "" when the platform has none or CACTUSTRADE_PUBLIC_URL is not set.
	// Connectable says the platform has such a sign-in.
	ConnectRedirectURI string
	Connectable        bool
}

// AccountCredential is one credential of an account: its description, whether it is set and
// when it last changed (zero when unknown, e.g. from the environment).
type AccountCredential struct {
	domain.CredentialSpec
	Set       bool
	UpdatedAt time.Time
}

// AccountKeysStatus reports the state of an account's credentials (view).
func (s *Service) AccountKeysStatus(ctx context.Context, p Principal, id string) (AccountKeys, error) {
	v, err := s.anyAccount(ctx, p, id, domain.AccessView)
	if err != nil {
		return AccountKeys{}, err
	}
	st, err := s.d.Secrets.Status(ctx)
	if err != nil {
		return AccountKeys{}, fmt.Errorf("app.AccountKeysStatus: %w", err)
	}
	pl := v.OnPlatform()
	var out AccountKeys
	set := map[string]bool{}
	for i, c := range domain.PlatformCredentials(pl) {
		n, _ := domain.AccountCredentialName(v.Account, c.Key)
		meta, ok := st[n]
		set[c.Key] = ok
		out.Credentials = append(out.Credentials, AccountCredential{CredentialSpec: c, Set: ok, UpdatedAt: meta.UpdatedAt})
		out.FromEnvironment = out.FromEnvironment || (ok && meta.Source == ports.SourceEnv)
		switch i {
		case 0:
			out.APIKeySet = ok
		case 1:
			out.UserKeySet = ok
		}
	}
	out.Complete = domain.CredentialsComplete(pl, func(k string) bool { return set[k] })
	if _, ok := s.d.Connectors[pl]; ok {
		out.Connectable = true
		out.ConnectRedirectURI = s.redirectURI(pl)
	}
	return out, nil
}

// SetAccountKeys stores an account's first two credentials, write-only (owner, web session):
// for eToro the API key and the user key, for Trading 212 the API key and the API secret, for
// Saxo the app key and secret, for Tiger the Tiger ID and account number. Either value may be
// empty to keep the stored one.
func (s *Service) SetAccountKeys(ctx context.Context, p Principal, id, apiKey, userKey string) error {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return err
	}
	specs := domain.PlatformCredentials(v.OnPlatform())
	return s.SetAccountCredentials(ctx, p, id, map[string]string{specs[0].Key: apiKey, specs[1].Key: userKey})
}

// SetAccountCredentials stores any of an account's credentials by key (domain.CredentialSpec.Key),
// write-only, encrypted (owner, web session). An empty value keeps the stored one. A key the
// platform does not have, or one only its sign-in sets (Saxo's refresh token), is refused and
// nothing is stored.
func (s *Service) SetAccountCredentials(ctx context.Context, p Principal, id string, values map[string]string) error {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return err
	}
	if p.Via != ViaSession {
		return fmt.Errorf("keys can only be set in the web UI: %w", domain.ErrForbidden)
	}
	tradable := v.Tradable()
	if tradable && slices.ContainsFunc(domain.PlatformCredentials(v.OnPlatform()), func(c domain.CredentialSpec) bool { return values[c.Key] != "" }) {
		// eToro keys name the eToro account behind this one: never swap them under the
		// supervisor (PLAN 7.1.3).
		locks := s.rt.agent(v.ID)
		locks.ctl.Lock()
		defer locks.ctl.Unlock()
		if err := s.quiescent(ctx, p, v, "changing its keys"); err != nil {
			return fmt.Errorf("app.SetAccountCredentials: %w", err)
		}
	}
	type put struct {
		name domain.CredentialName
		val  string
	}
	var puts []put
	for _, c := range domain.PlatformCredentials(v.OnPlatform()) { // in spec order: stable
		raw, ok := values[c.Key]
		if !ok || raw == "" {
			continue
		}
		if c.SetByFlow {
			return domain.Invalid(c.Key, "is set by connecting to "+platformLabel(v.OnPlatform()))
		}
		val, err := domain.NormalizeCredentialFor(c, raw)
		if err != nil {
			if ve, ok := errors.AsType[*domain.ValidationError](err); ok {
				return domain.Invalid(c.Key, ve.Reason)
			}
			return err
		}
		n, _ := domain.AccountCredentialName(v.Account, c.Key)
		puts = append(puts, put{n, val})
	}
	for k := range values {
		if _, ok := domain.CredentialSpecFor(v.OnPlatform(), k); !ok {
			return domain.Invalid("key", "unknown credential for "+platformLabel(v.OnPlatform()))
		}
	}
	if len(puts) > 0 && tradable {
		// Before the first write (review MAJOR): a change that fails part-way may already
		// have replaced one key, so the account is unreconciled and its gate disarmed
		// whatever happens below. The ctl lock is held and the agent is quiescent.
		s.unreconcile(v.ID, "the account's keys changed: reconcile again")
		s.disarmIfArmed(ctx, v.Account, p, domain.DisarmKeys) // OD24
	}
	for _, x := range puts {
		if err := s.d.Secrets.Put(ctx, x.name, x.val); err != nil {
			return fmt.Errorf("app.SetAccountCredentials: %w", err)
		}
	}
	if len(puts) > 0 {
		s.audit(ctx, p, "account.keys_set", v.ID, fmt.Sprintf("credentials=%d", len(puts))) // never the values
		if tradable && v.OnPlatform() == domain.PlatformEtoro && s.needBroker() == nil {
			// New keys (a new account): check the platform's trade minimums against the limits
			// at once (PLAN R38). It only proposes; a failure is logged, the keys stay stored.
			if _, err := s.checkMinimums(ctx, v, p.Username); err != nil {
				s.d.Log.WarnContext(ctx, "checking the trade minimums after new keys failed", "account", v.ID, "err", err)
			}
		}
	}
	return nil
}

// AccountShares lists who an account is shared with (owner).
func (s *Service) AccountShares(ctx context.Context, p Principal, id string) ([]domain.AccountShare, error) {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return nil, err
	}
	return s.d.Store.Accounts().Shares(ctx, v.ID)
}

// ShareAccount gives another user view or trade access (owner, web session).
func (s *Service) ShareAccount(ctx context.Context, p Principal, id, username string, access domain.AccountAccess) error {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return err
	}
	if p.Via != ViaSession {
		return fmt.Errorf("only from the web UI: %w", domain.ErrForbidden)
	}
	if !access.Shareable() {
		return domain.Invalid("access", "view or trade")
	}
	u, err := s.d.Store.Users().GetByUsername(ctx, domain.NormalizeUsername(username))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Invalid("username", "no such user")
	}
	if err != nil {
		return fmt.Errorf("app.ShareAccount: %w", err)
	}
	if u.ID == v.OwnerID {
		return domain.Invalid("username", "the owner already has full access")
	}
	if err := s.d.Store.Accounts().SetShare(ctx, domain.AccountShare{AccountID: v.ID, UserID: u.ID, Access: access, CreatedAt: s.d.Clock.Now().UTC()}); err != nil {
		return fmt.Errorf("app.ShareAccount: %w", err)
	}
	s.audit(ctx, p, "account.share", v.ID, "user="+u.Username+" access="+string(access))
	s.emitFor(ctx, v.ID, p.Username, "account.shared", domain.SeverityInfo, v.Name+" shared with "+u.Username+" ("+string(access)+")", "")
	return nil
}

// UnshareAccount removes a user's access (owner, web session).
func (s *Service) UnshareAccount(ctx context.Context, p Principal, id, userID string) error {
	v, err := s.anyAccount(ctx, p, id, domain.AccessOwner)
	if err != nil {
		return err
	}
	if p.Via != ViaSession {
		return fmt.Errorf("only from the web UI: %w", domain.ErrForbidden)
	}
	if err := s.d.Store.Accounts().RemoveShare(ctx, v.ID, userID); err != nil {
		return fmt.Errorf("app.UnshareAccount: %w", err)
	}
	s.audit(ctx, p, "account.unshare", v.ID, "user="+userID)
	return nil
}

// EnsureEnvAccount creates the "Demo (environment)" account, owned by the first
// administrator, when the deployment provides demo keys (ETORO_DEMO_PUB / _PK or the
// stored legacy pair) and the account does not exist yet. Called at start-up.
func (s *Service) EnsureEnvAccount(ctx context.Context) (bool, error) {
	if _, err := s.d.Store.Accounts().Get(ctx, domain.EnvAccountID); err == nil {
		return false, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return false, fmt.Errorf("app.EnsureEnvAccount: %w", err)
	}
	st, err := s.d.Secrets.Status(ctx)
	if err != nil {
		return false, fmt.Errorf("app.EnsureEnvAccount: %w", err)
	}
	if _, ok := st[domain.CredEtoroDemoAPIKey]; !ok {
		return false, nil
	}
	if _, ok := st[domain.CredEtoroDemoUserKey]; !ok {
		return false, nil
	}
	users, err := s.d.Store.Users().List(ctx)
	if err != nil {
		return false, fmt.Errorf("app.EnsureEnvAccount: %w", err)
	}
	var owner *domain.User
	for i, u := range users {
		if u.Role == domain.RoleAdmin && (owner == nil || u.CreatedAt.Before(owner.CreatedAt)) {
			owner = &users[i]
		}
	}
	if owner == nil {
		return false, nil
	}
	now := s.d.Clock.Now().UTC()
	a := domain.Account{ID: domain.EnvAccountID, Name: "Demo (environment)", OwnerID: owner.ID, Mode: domain.ModeDemo, EnvKeys: true, CreatedAt: now, UpdatedAt: now}
	if err := s.d.Store.Accounts().Create(ctx, a); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return false, nil
		}
		return false, fmt.Errorf("app.EnsureEnvAccount: %w", err)
	}
	s.audit(ctx, Principal{}, "account.create", a.ID, "from the environment keys, owner="+owner.Username)
	return true, nil
}
