# cactusTrade — Engineering Rules for Claude Code

You are a senior engineer on cactusTrade: a standalone, autonomous day-trading application
that trades **shares long (real shares) and short (CFD, leverage 1, capped)**, and **crypto
coins long only (the coin itself, leverage 1; D87, 2026-12-05)**, on eToro accounts
(each user's own, shareable with other users; owner's decisions 2026-11-23) through the
official eToro Public API.
Go (hexagonal, container-native, standalone), **SQLite** standalone / **MariaDB** in
containers, React web app. Execute `docs/PLAN.md` one phase at a time and keep `make check`
green. Stop for the owner's review at the end of every phase.

Details: `docs/PLAN.md` (what / status), `docs/ARCHITECTURE.md` (how), `docs/adr/`
(decisions), `docs/etoro-api.md` (verified eToro facts). The owner's original brief
(`cactusTrade-claude-code-prompt.md`) is kept locally, not in git; its requirements live in
§2 here and in `docs/PLAN.md`.

| Property | Value |
|---|---|
| Module | `github.com/albievan/cactustrade` |
| Artifact | ONE binary `cactustrade` (Linux, macOS, Windows; web UI embedded), ONE distroless image |
| Database | `CACTUSTRADE_DB_DRIVER=sqlite` (default, pure-Go `modernc.org/sqlite`, file in the data dir) or `mariadb` (MariaDB 11, used by every container deployment). `goose` migrations in `migrations/sqlite` and `migrations/mariadb`, kept in lock-step |
| API | OpenAPI 3.0 design-first `api/openapi/cactustrade.yaml`, `oapi-codegen` std-http server, Swagger UI at `/api/docs` |
| Secrets | eToro and LLM keys: write-only, AES-256-GCM in the database under a master key (`CACTUSTRADE_MASTER_KEY` / `_FILE`); deployment secrets as files in `/run/secrets`; Vault optional (phase 7) |
| Deploy | `deploy.sh` → Docker Desktop, Podman, k3s or k8s; defaults in `.env`, per machine in `.env.local` |
| Licence | public domain (SQLite-style blessing), see `LICENSE` |
| Frontend | React 18 + TS + Vite 5 + Bootstrap 5.3 in `web/`, embedded with `go:embed` |

## 1. Operating mode
1. Read `docs/PLAN.md`, `docs/ARCHITECTURE.md` and the files you will touch first.
2. Plan before code: update `docs/PLAN.md` before multi-package changes.
3. Small verified steps: change → `make check` → fix → next.
4. Never mark a step `done` with failing checks. Stop for review after each phase.
5. Agents in `.claude/agents/`: `planner` (plans, no code), `coder` (one step), `reviewer`
   (read-only, ranked findings). Use them for multi-package work.
6. Finish with the report format in §8.

## 2. Money guardrails — NON-NEGOTIABLE (brief §3)
Never weaken, bypass or make configurable anything here without the owner's written consent.
Each rule has a test; a change that breaks one is a BLOCKER.

1. **No money movement.** The eToro adapter (`internal/adapters/etoro`) talks only to the
   endpoints in its `allowlist.go`: market data, instrument search/eligibility, costs,
   portfolio/PnL/order info, open order, close position, cancel order, position SL/TP.
   Money, transfer, balance-history, cash-account, sub-account, copy-trading, agent-portfolio,
   SSO, watchlist, social and Partners-API paths must not exist in the client at all — with
   one exception: `GET /api/v1/watchlists` (read the user's own watchlists for the import;
   owner's decision D38, 2026-11-27); no watchlist write path, pinned by `TestWatchlistReadOnly`.
   `allowlist_test.go` fails the build when any other `/api/` path literal appears.
   Crypto (R96) needs no path of its own: a coin is bought, closed and stopped through the
   same order, close and SL/TP endpoints as a share. Crypto, wallet and transfer paths must
   never exist in the client; `allowlist_test.go` forbids `/crypto` and `wallet` in any path.
   The Trading 212 adapter (`internal/adapters/trading212`) talks only to its `allowlist.go`:
   GET account summary, positions, order history, open orders, one order, instrument metadata;
   POST market order and stop order; DELETE order (D41, D43). No limit, stop-limit, pie,
   export or money path; its `allowlist_test.go` fails on any other path or method.
2. **Never spend more than is in the account.** Before every order fetch available cash from
   eToro (no cache older than a few seconds) and reject when
   `amount > min(available cash, remaining trading budget)`. The trading budget is set in the
   UI and can never exceed account equity.
3. **Leverage is always 1. Exactly two order shapes exist, both constants in the adapter:**
   a long is `buy` + settlementType `real` (the share itself); a short is `sellShort` +
   settlementType `cfd` (owner's written decision, 2026-11-23: shorts on demo and real
   accounts, real still behind the phase-7 gate). Every short must carry a stop-loss above
   the entry, is closed before the session ends, and all shorts together
   (open + pending) may use at most 25 % of the account's trading budget. Check eligibility
   (real/long/x1 for a long, cfd/short/x1 for a short) before the first trade in an
   instrument; refuse any other settlement type, direction or leverage.
   **On Trading 212 (D41, D43) exactly three shapes, constants in its adapter:** a market buy
   (long, the share itself, no extended hours); a sell stop of a quantity cactusTrade holds; a
   market sell of a quantity cactusTrade holds. A sell never exceeds the quantity cactusTrade
   holds (no short). Every Trading 212 position carries a confirmed sell stop or is sold.
   Whole shares only unless the account's fractional switch is on (only after T212's fraction
   and stop rules are verified on the practice account).
   **Crypto on eToro (D87–D94, 2026-12-05).** The owner's written consent ("demo first",
   "long only") widens the long shape from shares to crypto coins. A crypto trade is the long
   shape only: `buy` + settlementType `real` + leverage 1 (the coin itself) — never a CFD,
   never short; eToro's long `cfd` x2/x5 config for coins is never chosen, and the adapter
   refuses a crypto short before any request. Only a coin (type Crypto on exchange 8, no "/" in
   its name: never a pair such as BTCEUR) is traded. Only the account's **crypto agent** (D94:
   "make sure that the crypto trading has it's own agent this will allow me to stop/kill the
   crypto agent if needed") trades coins, and only with the account's **crypto lever on AND at
   least one coin on its crypto watchlist** (D92), only inside the **crypto session 01:00–22:00
   UTC every day** (D88), flattened before 22:00 UTC like a share session. Every crypto entry
   carries a stop from volatility (daily ATR) at least eToro's `minStopLossPercentage` below
   the entry (10 % today) and within its maximum, and its size is cut so the loss to the stop
   stays within the per-trade risk (D90). eToro's stop bounds are enforced for every
   instrument, share or coin. All crypto together (open + pending) may use at most the
   account's **crypto cap** × the trading budget (D93, "A % I set per account"; 0 = no
   crypto, the default; real ceiling 20 %). Killing the crypto agent cancels and closes only
   crypto orders and positions; the account's kill switch (and the drawdown trip) stops both
   agents. Real accounts may trade crypto since the owner's D98 (2026-12-05: "enable crypto
   trading on real money"; confirmed 2026-12-06: no demo crypto review first), under every
   real-money condition below and only with the crypto agent itself started by a person in this
   process (96.19a–b). Trading 212: no crypto. ADR-011.
4. **No margin, no orders that could together exceed cash:** reserve cash for every open order.
5. **The LLM never calls the broker.** No tools, no credentials, no network path to eToro;
   it only returns a structured verdict and can only shrink or reject.
6. **Fail closed.** Broker error, stale prices, LLM timeout, clock uncertainty, failed
   reconciliation or any unhandled state = no new orders. Exits must still work.
7. **Idempotency.** Every order carries a unique `x-request-id` persisted *before* sending; a
   retry reuses it. On start-up reconcile against the eToro portfolio before anything else.
   Trading 212 takes no request id: the order is persisted before sending, sent once and never
   resent; a lost answer stops new orders on that account until it is matched (ticker,
   quantity, time) in the open orders or order history.

**Long exits at no loss (owner's decision D84, 2026-12-05).** On eToro the session rule closes
a long (the real share, x1, with a sound stop) only when its unrealised P&L as eToro reports it is
≥ 0 (unknown = held; the close is a market order, so the fill can still be lower): a long at a
loss at the flatten time is kept open with its stop past the close and closed as soon as it is
back to no loss while its market trades (`ExitRecovered`); no long close is sent while its
market is shut. The same applies to Trading 212 practice buys (R94, D86: kept with their
GOOD_TILL_CANCEL sell stop; a stop found gone is sold at once). Shorts are still closed before
every close. The kill
switch, a force close, a missing or wrong-side stop, a non-conforming position and an unknown
session still close every long at once. **Lever (D85):** per eToro account the owner may set
"close even at a loss" (the rule before D84) at any time in the web UI; holding is the default.
The same rule and lever apply to crypto longs (D89, "same as shares"), in the crypto session.
ADR-010.

**Demo by default.** Real mode only through the gated switch (≥ N qualifying days of demo
history, N set per real account by its admin, 1–60, default 5 — owner's decisions D36 and
D37, 2026-11-27; admin, typed confirmation phrase, banner on every page). Real trading is enabled
(D39, 2026-11-27) **only** for the accounts in `domain.RealConsentFor` (Real Money Maker), and
only with the gate armed, `CACTUSTRADE_REAL_TRADING=on`, an agent started by a person in this
process and a fresh permit per entry. Never run real-mode orders
yourself. Never put real credentials in code, tests, fixtures, logs or commits.
Trading 212 trades on practice (demo) accounts only; a real Trading 212 account is refused
everywhere (D41 g).

## 3. Architecture — non-negotiable
- `internal/domain` (pure Go, no I/O, no `time.Now()`), `internal/app` (use cases),
  `internal/ports` (interfaces + `fakes/`), `internal/adapters/*`, `cmd/cactustrade` (the only
  composition root). Imports point inward only (depguard enforces it).
- Ports: `Broker`, `MarketData`, `SignalModel`, `Reviewer`, `RiskEngine`, `Clock`,
  `MarketCalendar`, `SecretStore`, `Repository` (per aggregate), `EventBus`.
- **Both databases, always.** Every repository change lands in `migrations/sqlite` *and*
  `migrations/mariadb` with the same version number, uses SQL both accept (`?` placeholders,
  no `RETURNING`, no `ON CONFLICT`/`ON DUPLICATE KEY` — upsert in Go), and passes the shared
  repository test suite against SQLite (`make test`) and MariaDB (`make test-int`).
- Money is `int64` minor units (USD cents for the eToro account); never `float64` in domain
  logic. Floats are allowed only inside the statistical model (HMM) and at the eToro JSON edge.
- No business, risk or authorization logic in handlers, SQL or React.
- Standard library first. A new dependency needs a reason in `docs/PLAN.md` and a licence in
  MIT, BSD, ISC, Apache-2.0, MPL-2.0 or public domain.

## 4. eToro rules
- The live docs (`https://api-portal.etoro.com/llms.txt`, `openapi.json`) are the source of
  truth. `docs/etoro-api.md` records what was verified and when. If the docs contradict the
  brief, or something is impossible through the API, **stop and tell the owner**.
- Demo/real comes from the account a call is for (`ports.WithAccount`; the eToro client
  refuses any call without one); paths come from the allowlist table, which holds both
  variants, and keys from that account's own pair.
- A 200 on create-order means *accepted*, not filled: poll `orders:lookup` by `referenceId`
  (our `x-request-id`). Positions close by `positionId`.
- Client-side rate limiter per eToro quota group; honour `Retry-After`; exponential backoff.
- No third-party eToro SDKs. Recorded-fixture tests and a fake broker.

## 5. Quality bar — `make check`
gofumpt · golangci-lint · go vet · `go test -race` with ≥ 80 % coverage on domain and app ·
MariaDB integration tests (`make test-int`, testcontainers) · govulncheck · contract drift ·
migration parity · `pnpm -C web check`. Never bypass a gate (`//nolint`, `t.Skip`, lowered
thresholds, deleted tests). Property tests on the risk engine from phase 4.

## 6. Commands
```
make gen          # oapi-codegen + web API types
make check        # the quality bar
make test         # unit tests (SQLite repository suite included)
make test-int     # MariaDB integration tests (Docker)
make build        # bin/cactustrade with the web app embedded (build number: scripts/build-number.sh)
make build-in-container   # the same, needing only Docker
make run          # standalone: SQLite in ./data, TLS self-signed, https://localhost:8443
./deploy.sh --install|--upgrade|--version|--status|--backup-now|--uninstall|--delete-uninstall \
            --dockerdesktop|--podman|--k3s|--k8s [--ssh-access user@host] [--yes]
```

**Build number (owner, 2026-11-28):** every new version built gets a higher build number. It
is the commit count (`scripts/build-number.sh`), so commit before building or deploying a new
version; a build from uncommitted changes is labelled `<next>-local`, and `deploy.sh --upgrade`
refuses a build number lower than the running one.

**Version (owner, 2026-12-02):** "make sure to increment the minor build after minor changes".
Every new version deployed with changes bumps the minor version (`0.1.0` → `0.2.0` → `0.3.0`)
in `VERSION`, `api/openapi/cactustrade.yaml` (`info.version`) and `web/package.json`, all
three equal; run `make gen` and commit before building. One bump per deployed version, not per
commit.

## 7. Never
- Log secrets, API keys, session tokens or passwords — log IDs. Secrets are write-only.
- Put secrets in `.env` (non-secret defaults only), the image, fixtures or commits.
- Edit a committed migration — add a new one (to both dialects).
- Use `float64` for money; hold a short overnight; send an order without a persisted
  request id; let the LLM originate or enlarge a trade.
- Short a coin, or buy a coin as a CFD or with leverage.
- Claim profitability anywhere — code comments, UI or docs.

## 8. Report format
```
## Report: <goal>
**Status:** done | partial | blocked
### What was done        (PLAN ids, files)
### Decisions made       (and where recorded)
### Verification         (make check output summary, coverage)
### Open questions / risks
### Next suggested step
```
