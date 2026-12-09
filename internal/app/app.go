// Package app holds cactusTrade's use cases. Every exported method that acts for someone
// takes a Principal and checks its permission first; nothing here knows about HTTP or SQL.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
	"github.com/albievan/cactustrade/internal/strategy"
)

// Via says how a principal authenticated.
type Via string

// Authentication methods.
const (
	ViaSession Via = "session"
	ViaAPIKey  Via = "apikey"
)

// Principal is an authenticated caller.
type Principal struct {
	UserID   string
	Username string
	Role     domain.Role // for an API key: the key's role (never above its owner's)
	Via      Via
	APIKeyID string
	RemoteIP string
	// MustChangePassword: the account still has the default password, so every use case
	// except Me, ChangePassword and sign-out is refused (domain.ErrPasswordChangeRequired).
	MustChangePassword bool
}

// Can reports whether the principal has permission p.
func (p Principal) Can(perm domain.Permission) bool { return p.UserID != "" && p.Role.Allows(perm) }

// Deps are the ports the use cases need.
type Deps struct {
	Store   ports.Store
	Secrets ports.SecretStore
	Hasher  ports.PasswordHasher
	Random  ports.Random
	Clock   ports.Clock
	Log     *slog.Logger
	// Broker, Market and Calendar are the eToro adapter and the market calendar (phase 2).
	// When nil, the features that need them answer "unavailable".
	Broker   ports.Broker
	Market   ports.MarketData
	Calendar ports.MarketCalendar
	// Holdings are the read-only sources for platforms cactusTrade shows but does not trade
	// (Trading 212, Saxo, Tiger). eToro holdings come from Broker. A missing platform =
	// "unavailable". Connectors are the browser sign-ins of those that have one (Saxo).
	Holdings   map[domain.Platform]ports.Holdings
	Connectors map[domain.Platform]ports.OAuthConnector
	// T212 is the Trading 212 adapter for practice accounts (PLAN R45): the catalogue, the
	// account and, from R45.6, its orders. nil = Trading 212 trading is not available.
	T212 ports.T212Broker
	// LLM is the LLM reviewer: the agent's review of a trade, the scanner, the admin's test
	// and the model list. Every review is logged with its trace (PLAN 5.5). nil = not
	// available (with reviewing on, the agent then rejects every trade).
	LLM ports.Reviewer
	// Puller downloads Ollama models from the LLM reviewer page (R57; nil = not available).
	Puller   ports.ModelPuller
	Research ports.Research // industries and the screen for the scanner (nil = not available)
	// Watchlists reads the user's eToro watchlists for the import (R46; nil = not available).
	Watchlists ports.PlatformWatchlists
	// Researcher is web research for the watchlist (PLAN R29): an LLM whose only tool is its
	// provider's built-in web search. It only returns data; nil = not available.
	Researcher ports.Researcher
	// Summarizer writes the AI summaries of new knowledge notes (85.12, D81): an LLM without
	// tools whose answer is plain text shown as data. nil = no summaries.
	Summarizer ports.Summarizer
	// Sources reads the public sources and the IR feeds after the close (85.10/85.11, D80):
	// GET only, public data only, no broker. nil = not available (nothing is read).
	Sources ports.PublicSources
	// Hub is the GitHub repository of shared learnings (PLAN R109): create, list and read
	// files only. nil = not available (upload and sync answer "unavailable").
	Hub ports.LearningHub
	// Logs is the server's newest log lines in memory, for the Logs page (R82; nil = not kept).
	Logs ports.LogSource
	// Reload re-reads settings that live outside the database (credentials from the
	// environment / secret files). Restart asks the process to restart gracefully. Both are
	// supplied by cmd/cactustrade; nil = not supported.
	Reload  func(ctx context.Context) error
	Restart func()
	// Upgrader replaces the program with a newer release (R84); nil = not supported.
	Upgrader ports.Upgrader
	// Mailer sends e-mail (nil = no e-mail). MailFallback is the deployment's mail server
	// (CACTUSTRADE_SMTP_* and the smtp_password secret), used while none is switched on in
	// the app; ok=false when there is none.
	Mailer       ports.Mailer
	MailFallback func() (fallback FallbackMail, ok bool)
	// Statements renders trading statements (R30: PDF). nil = no statements (preview and
	// sending answer "unavailable"; the schedule loop does nothing).
	Statements ports.StatementRenderer
	// Analysis renders the analysis page as a one-page PDF (R31). nil = no PDF export (the
	// analysis itself still works; the export answers "unavailable").
	Analysis ports.AnalysisRenderer
	// Backups is the backup folder of scheduled and manual backups (R48). nil = backups from
	// the app are unavailable (the Backups page says so; the scheduler does nothing).
	Backups ports.Backups
	// Bus carries live events to the dashboard stream (PLAN 6.6b): every stored event, every
	// stored order transition, agent state writes and the supervisor's portfolio reads. It is
	// a view only: nothing decides on it, and Publish must never block (a full subscriber
	// drops). nil = no bus.
	Bus ports.EventBus
	// Sleep waits for d or until ctx ends (the executor's polls and back-offs, the
	// supervisor's loop). nil = a real timer; tests pass one that advances their fake clock.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Config holds use-case settings.
type Config struct {
	Sessions domain.SessionPolicy
	Version  string
	Build    string
	// PublicURL is the address users open the app at (https://host:port), for links in
	// e-mails; "" switches password reset by e-mail off.
	PublicURL string
	// LeaseHolder names this process for the single-writer lease (D22); "" = a random id
	// chosen on first use. Two processes must never share one.
	LeaseHolder string
	// RealTrading is the deployment's opt-in to real-money entries (OD28, the second key:
	// CACTUSTRADE_REAL_TRADING=on; false by default). Without it no real-money entry is ever
	// made, however the account's gate stands. Exits on real accounts never depend on it.
	RealTrading bool
	// TimeZone is the deployment's IANA time zone (its TZ), the default zone of the backup
	// schedule (R48); "" = UTC.
	TimeZone string
	// BackupRecipients are the deployment's age public keys for backups
	// (CACTUSTRADE_BACKUP_RECIPIENT[_FILE]): read-only here, used while none is entered in
	// the app (R48).
	BackupRecipients []string
}

// Service implements the use cases.
type Service struct {
	d         Deps
	cfg       Config
	startedAt time.Time
	dummyHash string // verified against when a username is unknown (equal timing)
	oauth     *oauthStates
	// learnPageSize replaces learnPage in tests (0 = learnPage): paging with many rows
	// sharing one close time.
	learnPageSize int
	// evalOverride replaces the strategy in scanner tests.
	evalOverride func(domain.InstrumentID, []domain.Candle) strategy.Decision
	// evalConfigOverride replaces the strategy in tests that look at the account's strategy
	// configuration (R28); it wins over evalOverride.
	evalConfigOverride func(domain.InstrumentID, []domain.Candle, strategy.Config) strategy.Decision
	// rt is the in-memory execution state: reconciliation flags, supervisor bookkeeping.
	rt *runtimeState
	// loop is whether this process's agent loop runs (PLAN 6.13; loopStarting until
	// SetAgentLoop is called): no agent may be started while it does not.
	loop atomic.Int32
	// health is the bookkeeping behind TradingHealth (PLAN 7.5): supervisor ticks and passes,
	// LLM call counts.
	health *healthLog
	// gates latches the disarms asked for in this process (PLAN 7.13).
	gates *gateLatch
	// consentFor is the owner's written consent for a real account (domain.RealConsentFor;
	// tests replace it for their generated account ids).
	consentFor func(accountID string) (string, bool)
	// termsVerified says whether a public source's terms were verified (D80;
	// domain.SourceTermsVerified; tests replace it to cover a source not verified yet).
	termsVerified func(domain.NoteSource) (string, bool)
	// research serialises web research's stored state and marks running runs (PLAN R29).
	research *researchLocks
	asks     *askJobs
	copies   *copyJobs
	// fx caches the eToro instruments of the currency pairs costs are converted with.
	fx *fxIDs
	// backups serialises backup runs (R48).
	backups *backupState
	// prefs serialises the read-merge-write of users' view preferences (R50).
	prefs sync.Mutex
	// bg tracks the work handed off after answering a request (C25); WaitBackground waits
	// for it. acctMail serialises that work's check-then-queue of account mails, so the
	// hourly limits hold within this process.
	bg       sync.WaitGroup
	acctMail sync.Mutex
	// pull is the Ollama model download of this process (R57): one at a time.
	pull llmPull
	// upgrade is this process's upgrade to a newer release (R84): one at a time.
	upgrade upgradeState
	// kfetch is this process's reading of the public sources (85.11): one at a time.
	kfetch knowledgeFetchState
	// hubMu serialises the learning hub's uploads and syncs (R109, R110): the buttons and
	// the automatic run never overlap.
	hubMu sync.Mutex
}

// New builds the service.
func New(d Deps, cfg Config) (*Service, error) {
	if d.Store == nil || d.Secrets == nil || d.Hasher == nil || d.Random == nil || d.Clock == nil {
		return nil, errors.New("app.New: missing dependency")
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Sessions.Absolute == 0 {
		cfg.Sessions = domain.DefaultSessionPolicy
	}
	dummy, err := d.Hasher.Hash(d.Random.Token())
	if err != nil {
		return nil, fmt.Errorf("app.New: %w", err)
	}
	if d.Sleep == nil {
		d.Sleep = sleepCtx
	}
	return &Service{d: d, cfg: cfg, startedAt: d.Clock.Now(), dummyHash: dummy, rt: newRuntimeState(), oauth: newOAuthStates(), health: newHealthLog(), gates: newGateLatch(), consentFor: domain.RealConsentFor, termsVerified: domain.SourceTermsVerified, research: newResearchLocks(), asks: newAskJobs(), copies: newCopyJobs(), fx: newFXIDs(), backups: &backupState{}}, nil
}

// sleepCtx waits for d with a real timer, or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Service) authorize(p Principal, perm domain.Permission) error {
	if p.UserID == "" {
		return domain.ErrUnauthenticated
	}
	if p.MustChangePassword {
		return domain.ErrPasswordChangeRequired
	}
	if !p.Can(perm) {
		return domain.ErrForbidden
	}
	return nil
}

// audit records an action. A failed audit write is logged, never silently dropped.
func (s *Service) audit(ctx context.Context, p Principal, action, target, details string) {
	actor := p.Username
	if actor == "" {
		actor = "system"
	}
	e := domain.AuditEntry{
		At: s.d.Clock.Now().UTC(), ActorID: p.UserID, Actor: actor, Action: action,
		Target: target, Details: details, RemoteIP: p.RemoteIP,
	}
	if err := s.d.Store.Audit().Append(ctx, e); err != nil {
		s.d.Log.ErrorContext(ctx, "audit write failed", "action", action, "target", target, "err", err)
	}
}

// hashToken is the stored form of a session token or API key secret.
func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}
