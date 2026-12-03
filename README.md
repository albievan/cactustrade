# cactusTrade

An autonomous share day-trading agent for **eToro accounts** (each user's own, shareable): long
real shares and, within a capped budget, short CFDs at leverage 1 — through the
official eToro Public API. One Go binary with the React web app embedded. Standalone it needs
nothing else (SQLite); in containers it runs with MariaDB on Docker Desktop, Podman, k3s or
Kubernetes using the same `deploy.sh` as the other cactus apps.

> **Risk warning.** cactusTrade is software, not financial advice. Trading shares can lose
> money, including all of the money you let it trade. Nothing in this project claims or
> implies that it is profitable. It runs in **demo mode by default**. Real money needs a
> deliberate, gated switch, and you use it entirely at your own risk (see `LICENSE`).

**Status: phases 1–2 done, phase 3 done except its live check (3.6), phases 4 and 5 done except the owner's live runs (4.17, 5.8), phase 6 done and awaiting the owner's review, of 7.** Sign-in,
roles, API keys, the encrypted write-only credential store, deployment, the eToro client,
market sessions (LSE, NYSE/NASDAQ, ASX), watchlists, the regime model, playbooks and
walk-forward backtester (`cactustrade backtest --instrument ID`), and now **demo execution**:
the risk engine, the agent (entries at each 5-minute bar close), the supervisor (exits), the
kill switch, reconciliation with eToro and the Orders page, plus the **decision log** (every
idea the agent had, what the LLM reviewer and the risk engine said, and the order it led to,
with the reviewer's prompt and answer) and the LLM usage and cost per profile, from prices you
enter (unknown without them). On the LLM reviewer page, **Test connection** checks a profile as typed before you save it and shows the whole request and answer; the **Review prompt** card shows exactly what the reviewer is told and lets an admin change its instructions (the answer rules stay fixed, and a verdict can still only shrink or reject a trade). For an Ollama profile, **Download model** asks that Ollama server to download a model, picked from a list with sizes or typed by name (e.g. `llama3.2`), and shows its progress; in Docker the address of Ollama on the same machine is `http://host.docker.internal:11434/v1`. The **trading light** next to the mode in the header says on every page whether cactusTrade is trading now (*Trading*: an agent's latest round looked at shares whose market is open; *Waiting*: running but its rounds are skipped or its markets closed, with the reason; *Not trading*; *Kill switch on*); click it for each account's latest round, latest order and open positions. Phase 6 adds the **live dashboard** and the **History** page
with CSV exports (see below). **Demo accounts only:** a real-money
account is refused in five places until the phase-7 gate. The execution code has been tested
against a simulated eToro account; it has **not yet run against eToro's demo** (PLAN 4.17,
the owner's run) and several eToro behaviours are still unverified
([`docs/etoro-api.md`](docs/etoro-api.md), U1–U11). Backtests describe the past only; they are
not a forecast and not advice. See [`docs/PLAN.md`](docs/PLAN.md).

> **Before you start the agent.** On a demo account the agent opens and closes positions by
> itself. It can lose the account's demo money; the limits only bound how fast. The
> supervisor also watches the account's whole equity: a fall of the drawdown limit (default
> 10 %) — including from positions you opened yourself, or a withdrawal — trips the kill
> switch, which stops entries and closes the positions **cactusTrade** opened (never yours).
> Shorts are CFDs: their loss is not capped by the amount invested, and they carry overnight
> fees and margin; each has a stop above the entry and every position is closed before the
> session ends. A position eToro has not stopped out keeps its eToro-side stop when
> cactusTrade is stopped or shut down; nothing closes it until cactusTrade runs again.

## Money guardrails (enforced in code, covered by tests)

- **No money movement.** The eToro client may call only the endpoints in
  [`allowlist.go`](internal/adapters/etoro/allowlist.go): market data, eligibility, costs,
  portfolio, order info, open, cancel, close and SL/TP. It has no transfer, deposit, withdrawal,
  balance-history, sub-account, copy-trading or social endpoints. A test parses the package
  source and fails the build if any other `/api/` path appears.
- **Leverage 1, exactly two order shapes.** A long is `buy` + `settlementType: real` (the
  share); a short is `sellShort` + `cfd`, with a stop above the entry, all shorts together at
  most 25 % of the trading budget. These are constants, not parameters.
- **Never spend more than is in the account.** Orders are capped at `min(available cash,
  remaining trading budget)`, using fresh balances, with cash reserved for pending orders.
- **The LLM can only approve, shrink or reject.** It has no tools and no path to the broker
  (depguard enforces this). It fails closed, exits always work, and orders are idempotent
  through request ids stored before they are sent. Start-up reconciles with eToro before
  anything trades.
- **No order without its reason.** Each candidate's decision (and the LLM call that reviewed
  it) is stored before the order row; if that write fails, nothing is sent. Decisions and LLM
  calls, prompts and answers included, are kept 400 days.

The full list is in [`CLAUDE.md` §2](CLAUDE.md).

## Live dashboard and history

- **Dashboard.** The current account's figures arrive over a live stream (server-sent events,
  `GET /api/v1/live`): equity, cash left after reservations, trading budget used and left, the
  day's P&L, the distance to every risk limit as a bar, the open positions (cactusTrade's own
  and the others, with stop, target and the time cactusTrade closes its own), an orders and
  fills feed, the latest regime per watchlist share and the agent's state. A **stale** badge
  shows when nothing arrived for 30 seconds. If the stream fails, the page refreshes every
  15 seconds instead and keeps retrying; the kill switch and the agent's buttons never depend
  on the stream. Nothing on the dashboard places an order.
- **Collapsible tiles.** Every card has a small chevron on its top edge: collapse it to its
  title, expand it again. Your choice is kept per page, in every browser you sign in with.
- **Version and build.** The header, the footer and the System page show the version and build
  of the cactusTrade running in your page (the build is the commit count, higher for every new
  version). If cactusTrade is upgraded while a page is open, a strip says so with a **Reload**
  button, and the page keeps showing its own build until you reload.
- **Open exchanges.** The top bar shows a green label for each exchange open for trade now
  (LSE, NYSE — also NASDAQ — and ASX) with its closing time in your own time zone ("LSE open ·
  until 16:30"; the tooltip says how long is left), or a grey "Markets closed" whose tooltip
  names the next openings. On a phone the header takes two rows, with the trading light and these labels on
  the second.
- **Watchlist search.** A search looks on London, New York and Sydney at once: "BHP" also
  finds BHP.L and BHP.ASX, "CBA.ASX" also finds CBA. The results stay after **Add**, so more
  listings can be added; a share already on the watchlist is labelled **on the watchlist** and
  shows its theme picker. **+ New theme…** in any theme picker puts the share into the theme of
  that name, creating it (holding that share) when there is none.
- **Sub-themes.** On the Themes page, **Under** puts a theme inside another, up to 5 levels deep
  (e.g. Tech › AI › Chips › Memory › HBM). Theme pickers and the watchlist's filter chips show the
  tree; filtering by a theme also shows the shares of its sub-themes. Deleting a theme moves its
  sub-themes up a level. The watchlist JSON file carries each theme's parent by name.
- **Removing a share** from the watchlist asks for confirmation first, and is refused while the
  share is in use: cactusTrade holds an open position in it or has an order in it in flight
  (the lock icon says why). Your own holdings in a share do not block it.
- **Ask in plain words.** Type a question such as "the top 10 electric automotive companies"
  and press **Ask**: the web research profile (LLM page) searches the web and names shares,
  each looked up on eToro on London, New York or Sydney and shown with its reason and sources.
  It is a paid LLM call; nothing is added until you click **Add**. The question runs in the
  background: you can leave the page, and the answer appears in the bell and on the Watchlist. One question at a time, at
  most 50 a day per account; it needs research switched on (more than 0 runs a day).
- **History** (Trading → History). Closed trades are read from eToro every 15 minutes
  (read-only; the first read covers 90 days). The page shows neutral counts and sums of the
  trades of positions cactusTrade opened (trades, wins / losses / breakeven, win rate, fees,
  realised P&L, maximum drawdown), the figures per risk day, the equity curve with its
  drawdowns and the trades table (cactusTrade's or all, by date, paged). Fees eToro did not
  report are shown as *unknown*, never as 0. Figures describe past results only; they do not
  predict future results.
- **CSV exports** of trades, daily figures, equity snapshots, orders and decisions (viewers and
  API keys may export): UTC times, exact dollar amounts, and any cell a spreadsheet could take
  for a formula prefixed with `'`. At most 50 000 rows; a larger export is refused, never cut.

## Quick start: standalone (SQLite)

```sh
make build                 # needs Go 1.26 + Node 22/pnpm, or: make build-in-container
./bin/cactustrade          # https://localhost:8443 (self-signed certificate)
```

Or install a published release (Linux, macOS, Windows; amd64 or arm64) into the current
folder. The setup scripts install only a release whose `SHA256SUMS` carries the release
signature (`ssh-keygen -Y`, OpenSSH 8.1+) and lists the program's checksum; they keep the
previous program as `cactustrade.old`. *No release key is published yet: until the owner
publishes one (docs/RUNBOOK.md, "Releases"), both scripts refuse and you build from source.*

```sh
curl -fsSL https://raw.githubusercontent.com/albievan/cactustrade/main/setup.sh | sh        # Linux, macOS
irm https://raw.githubusercontent.com/albievan/cactustrade/main/setup.ps1 | iex             # Windows PowerShell
```

### Upgrading the standalone program

The program upgrades itself, the same way on Linux, macOS and Windows (R84, as cactusDB):

- **System → Upgrade cactusTrade** (admin): *Check for updates* asks GitHub for the newest
  release; **Upgrade to X** downloads the program for this computer
  (`cactustrade-<os>-<arch>[.exe]`), checks the signature of `SHA256SUMS` with the release key
  built into the program (in Go: no `ssh-keygen` needed) and the program's checksum, runs it
  to check it is a newer cactusTrade, **backs the database up**, keeps the running program as
  `cactustrade.old` (`cactustrade.old.exe`) and restarts with the new one. On Linux and macOS
  the new version takes over the same process (same terminal, systemd or launchd service); on
  Windows it starts as a new process in the same console. If the system refuses to start
  it, the previous program is put back and started; a new version that starts and then fails
  is not rolled back by itself (docs/RUNBOOK.md, "An upgrade went wrong"). The page reloads by itself.
- **No internet on that computer?** Under the same card, send the three release files
  (the program, `SHA256SUMS`, `SHA256SUMS.sig`) from the browser: they are checked the same way.
- **From a terminal** (a stopped program, or a service): `cactustrade upgrade` (newest),
  `--version 1.2.0`, `--from DIR` (a folder with the three files), `--check` (only look). It
  replaces the file; restart cactusTrade afterwards.

An upgrade is refused while an account is trading or an order is in flight (stop the agents,
or upgrade after the markets close), without backups set up (a backup key), in a container
(use `./deploy.sh --upgrade`), and — until the owner publishes the release key — always.

On first start, the data folder (`./data`) gets:

| File | What it is |
|---|---|
| `cactustrade.db` | The SQLite database |
| `master.key` | The AES-256 key that encrypts your eToro/LLM keys. **Back it up off the machine.** |
| `tls/` | A self-signed certificate. Set `CACTUSTRADE_TLS_CERT` / `CACTUSTRADE_TLS_KEY` to use your own. |
| `locks/` | A lock file while the server runs (a restore refuses then), removed when it stops. |

Open the page (`http://` is redirected to `https://`), accept the certificate warning, and sign
in as **`admin` / `admin`**. You must choose a new password (12+ characters) before anything
else works.

## Quick start: containers (MariaDB)

```sh
export ETORO_DEMO_PUB=…    # optional: eToro demo "Public API Key"
export ETORO_DEMO_PK=…     # optional: eToro demo "User Key"
./deploy.sh --install --dockerdesktop      # or --podman, --k3s, --k8s, plus --ssh-access user@host
```

`deploy.sh` builds the image (everything is built inside containers) and starts MariaDB 11
and the app. It generates the database passwords, the master key and the metrics
token into `SECRETS_DIR` (k8s: secret `cactustrade-secrets`), then prints the URL. Sign in
as `admin` / `admin` and choose a new password. Other actions:

```
./deploy.sh --version|--status|--backup-now|--upgrade [--to REF]|--uninstall|--delete-uninstall  --<target>
./deploy.sh --restore FILE [--identity FILE] [--dry-run]  --<target>
```

`--upgrade` waits for trading to be idle: it asks the running version first
(`./deploy.sh --trading-check --<target>` shows the answer) and changes nothing while an order is
in flight, or while an agent runs and a market of its watchlist is open or it holds a position.
Stop the agents, or upgrade after the markets close with no positions open. A running version
too old to answer needs `--skip-trading-check`, after you have checked the trading light in the
app.

`.env` holds non-secret defaults. Put per-machine overrides in `.env.local`, for example
`HTTPS_PORT=8453` when port 8443 is taken. On k3s/k8s the pod speaks HTTP behind the cluster's
ingress, and HTTPS terminates at Traefik (`K8S_HTTPS=true`, the default): the app's Service is
then `ClusterIP`, reachable only through the ingress. `K8S_HTTPS=false` publishes plain HTTP on
`K8S_NODE_PORT` of every node instead (a trusted lab network only; `deploy.sh` warns).
`./deploy.sh --render --k3s` prints the manifest `--install` would apply, without touching a
cluster.

Network and container hardening (PLAN 7.1.16): on k3s/k8s two NetworkPolicies let MariaDB
take connections on 3306 only from the app pod, and the app only from the ingress controller's
pods (`K8S_INGRESS_NAMESPACE`, `K8S_INGRESS_POD_SELECTOR`; k3s: Traefik in `kube-system`). They
need a network plugin that enforces NetworkPolicy (k3s's built-in one does). Only the
addresses in `K8S_TRUSTED_PROXIES` may set `X-Forwarded-For`; the default is nobody
(`deploy.sh` warns) — set it to the ingress controller's pod addresses as described in
[`docs/RUNBOOK.md`](docs/RUNBOOK.md) ("Trusted proxies on k3s/k8s"). MariaDB runs as its own
user (999) with no capabilities, no privilege gain and a read-only root file system in k8s and
compose; compose's `volume-init` hands it `MARIADB_DATA_DIR`.

## Backups and restore

Backups are encrypted with [age](https://age-encryption.org) to a public key you choose; the
private key (the *identity*) belongs off this machine. A backup never contains the master key:
keep a copy of `master.key` / `SECRETS_DIR/master_key` apart as well, or the stored eToro and
LLM keys cannot be read after a restore. Create a key pair once, with the `age-keygen` tool
or any age implementation, and keep the identity file safe:

```sh
age-keygen -o backup.agekey     # prints "Public key: age1…"
```

**Backups from the app (Setup → Backups, admins).** cactusTrade can back itself up on a
schedule — off, hourly, every N hours (on the hour, counted from local midnight) or daily at
HH:MM, in a time zone you pick (default the deployment's `TZ`) — keep the newest N files, and
back up at once with *Back up now*. Files are always age-encrypted to the public keys entered
on the page (or `CACTUSTRADE_BACKUP_RECIPIENT`): without one there is no schedule and no
*Back up now*. The page can make a key pair **in your browser**: the private key is shown once
for you to save and never reaches the server. The folder is fixed at deploy time
(`CACTUSTRADE_BACKUP_DIR`; standalone `<data dir>/backups`; Docker/Podman `BACKUP_DIR/app` on
the host, files readable by your user's group; k3s/k8s the `backups` volume, size
`K8S_BACKUP_STORAGE`) and the page only shows it. Each file can be downloaded from the page
(web session only). A standalone file is `cactustrade-<UTC>.db.age` (restore with
`cactustrade restore`), a container file `cactustrade-<UTC>.sql.gz.age` (restore with
`deploy.sh --restore`, below). A failed backup raises a warning event; trading carries on. A
slot missed while the app was stopped runs once at the next start.

**Which schedule to choose.** Both can run side by side and write to different folders. The
app's schedule needs nothing on the host, works the same on every target (on k3s/k8s it is
the simplest: files leave the cluster by the page's download) and is managed in the browser;
it runs only while cactusTrade runs. `deploy.sh --backup-schedule` (below) runs on the host
even when the app is down, can write to any folder (an external disk, a synced folder) and
is the one to use for off-machine copies on Docker/Podman. A `--backup-dir` change needs
`./deploy.sh --upgrade` to move the app's mount.

**Scheduled backups (containers).** `deploy.sh` can back up on a schedule on the machine that
runs cactusTrade (macOS: a launchd job; Linux: one crontab line), into any folder you choose
(an external disk or a synced folder too), keeping the newest N:

```sh
./deploy.sh --backup-schedule "daily 02:30" --backup-dir ~/cactustrade-backups --backup-keep 14 --dockerdesktop
./deploy.sh --backup-schedule "every 6h" --dockerdesktop     # or "hourly"; the folder and N are remembered
./deploy.sh --backup-schedule off --dockerdesktop             # stop
./deploy.sh --status --dockerdesktop                          # shows the schedule, folder and newest backup
```

Each run is `--backup-now` (encrypted as below), logged to `backup-schedule.log` in the folder;
times are the machine's local time, and a Mac must be awake and logged in. The folder, `N` and
the schedule are saved in `.env.local` (`BACKUP_DIR`, `BACKUP_KEEP`, `BACKUP_SCHEDULE`);
`--backup-prune` applies `N` now. Only cactusTrade's own `cactustrade-<time>.sql.gz[.age]` files
are ever removed. On macOS a folder under Documents, Desktop or an external disk may need
*Full Disk Access* for `/bin/bash` (System Settings → Privacy & Security).

**Standalone (SQLite).** The server may keep running while you back up:

```sh
CACTUSTRADE_BACKUP_RECIPIENT=age1… ./bin/cactustrade backup --out cactustrade-2026-11-24.db.age
```

Without a recipient nothing is written. To restore, stop the server first (a restore refuses
while one uses the data folder or holds an account lease), then:

```sh
./bin/cactustrade restore --in cactustrade-2026-11-24.db.age --identity backup.agekey --yes
```

The file must decrypt with the identity, be a cactusTrade database that passes SQLite's
integrity check, and have a schema this version knows (an older one is migrated up). The
replaced database stays beside it as `cactustrade.db.pre-restore-<time>`. Everyone signs in
again, and on the next start cactusTrade reconciles every account with eToro before any agent
or exit loop runs.

**Containers (MariaDB).** Put the public key in `.env.local` as
`CACTUSTRADE_BACKUP_RECIPIENT=age1…` (or a recipients file in
`CACTUSTRADE_BACKUP_RECIPIENT_FILE`). `./deploy.sh --backup-now --<target>` then writes
`BACKUP_DIR/cactustrade-<time>.sql.gz.age`; without a recipient it writes a plain
`.sql.gz` (mode 600) and warns. `--upgrade` takes one first.

```sh
./deploy.sh --restore backups/cactustrade-20261124T120000Z.sql.gz.age --identity backup.agekey --dry-run --dockerdesktop
./deploy.sh --restore backups/cactustrade-20261124T120000Z.sql.gz.age --identity backup.agekey --dockerdesktop
```

`--dry-run` only checks that the file decrypts, decompresses and is a cactusTrade dump this
version can restore. Without it, `--restore` asks you to type `restore`, takes a backup of the
current database, stops the app, waits for any account lease to expire, loads the dump into a
scratch database, checks its schema and swaps it in (the replaced tables stay in
`<database>_prerestore` until the next restore), signs everyone out and starts the app, which
reconciles with eToro first. Decryption uses `bin/cactustrade` or `age` on this machine when
present, else the app's own image; the identity is passed over stdin, never as a file,
argument or variable inside a container. With `--ssh-access`, copy the backup to the host and
run `--restore` there.

### Reset all trading data

System → **Reset all trading data** (admin, in the web app) starts every account's trading
record afresh: orders, the positions cactusTrade opened, trade history, decisions, LLM calls,
equity history, events and reviews of all accounts are deleted (the watchlists too, only if
you tick the box). Users, accounts, keys, settings, limits, kill switches, full autonomy's
lowered aggressiveness after a loss-limit day and the audit log stay: a reset never makes an
account trade more aggressively. It is refused while an agent runs or is paused, a real-money gate is armed, an account
is not reconciled, cactusTrade has a position or an order open, or an order is younger than
15 minutes. An encrypted backup is taken first (a backup recipient must be set under Setup →
Backups); restore it with `cactustrade restore` or `deploy.sh --restore` to undo the reset.
**A reset deletes the demo history real trading is armed on:** a real-money account needs
its required qualifying demo days again (default 5) before it can be armed. Every admin and
account owner gets an e-mail.

## Real money

> **Real money is behind two keys** (the owner's written consent, D39, enabled the build:
> PLAN 7.19–7.23). An entry on a real-money eToro account is made only while **all** of these
> hold: (1) the account's real-trading gate is **armed** on its *Real trading* page (Setup) by
> an admin who owns it, with the password and the phrase `ENABLE REAL TRADING <account name>`,
> after the qualifying demo trading days on a linked demo account (the admin's number, 1–60,
> default 5, in the last 60 risk days) and with limits within the real-money ceilings; (2) the
> deployment allows it: **`CACTUSTRADE_REAL_TRADING=on`** (off by default; `.env` keeps it off,
> `deploy.sh` never sets it — put it in `.env.local` or the environment yourself); (3) the
> account is reconciled, its agent was started by hand (a real agent never resumes by itself
> after a restart), and each entry takes a fresh permit. Exits — closing what cactusTrade
> opened before the session ends, the kill switch, force close — work on a real account
> whatever the gate. Anyone with trade access can **disarm** at any time (also with an API
> key); a kill-switch trip, a key change, raising a limit, a restore and 30 days each disarm by
> themselves. Trading real money can lose it; demo results describe the past and do not
> predict real ones.

## eToro API keys

1. In eToro: **Settings → Trading → API Key Management → Create New Key**.
2. Choose the environment (**Demo** first; a key works in exactly one environment) and the
   permissions, then verify by SMS. Optionally restrict the key to your server's IP address.
3. Copy the **Public API Key** (sent as `x-api-key`) and the **User Key** (sent as `x-user-key`).
4. Give them to cactusTrade in one of two ways:
   - **Web UI → Platform accounts → your account → Keys.** The account's owner, and
     write-only: a key is never shown, logged or returned again. Keys change only while the
     account's agent is stopped with no position or order of cactusTrade's open; the account
     is then reconciled again before the agent can start.
   - **Environment (demo only).** Set `ETORO_DEMO_PUB` and `ETORO_DEMO_PK`, or the `_FILE`
     variants that name a file. Credentials set this way are read-only in the UI.

Even if a key allows more (transfers, copy trading…), cactusTrade cannot use those endpoints:
the client contains only the allowlisted paths. A real-money key sends orders only under the
two keys of *Real money* above (entries) or to close and cancel what cactusTrade opened (exits);
it needs eToro's **Write** permission for that.

## Trading 212 accounts (practice accounts traded, real accounts view-only)

cactusTrade **shows** every Trading 212 account next to your eToro accounts on the *Overview*
page (cash, equity, unrealised P&L, open positions and an equity chart). Since R45 it can also
**trade a Trading 212 practice (demo) account**, long only, under rules the owner agreed in
writing (D41–D44, ADR-008): every order is stored before it is sent and sent once (Trading 212
takes no request id), each buy is protected at once by a sell stop at Trading 212, only what
cactusTrade bought is ever sold, nothing is held past the close, and signals and prices come
from one of your eToro demo accounts (Trading 212 publishes none). **A real-money Trading 212
account is never traded**: it stays view-only everywhere. Amounts stay in the account's own
currency (often GBP); different currencies are never added up.

> **Risk note (Trading 212).** The Trading 212 API is a beta. A lost answer can leave an order
> unknown until it is matched (entries wait meanwhile); a stop is a market order once triggered
> and can fill below its price; a wrong instrument match is caught only by your confirmation and
> the fill check. Use a practice account, watch the first runs, and keep the kill switch at hand.

To trade a practice account: create a **practice** key with the read permissions (account,
portfolio, metadata, orders read, history orders) and **Orders execute**; add the account
(platform *Trading 212*, environment *demo*) with its key and secret; on its card choose the
**eToro demo account** whose prices feed it and **Refresh** the instrument list; switch to it,
add London or New York shares to its watchlist and **confirm** each match; set its risk limits
(budget, **minimum order value**); then start the agent. `docs/RUNBOOK.md` has the practice-run
checklist.

To create a read-only key (a real account, or a practice account you only want to see):

1. In the Trading 212 app: **Settings → API (Beta) → Generate API key**.
2. Give it **only read permissions**: account, portfolio, history. Restricting it to your
   server's IP address is optional. A key works in one environment: a demo (practice) key for a
   demo account, a live key for a real one.
3. In cactusTrade: **Trading Platform Accounts → New account**, platform *Trading 212*, then
   paste the **API key** and the **API secret** (write-only, encrypted, never shown again).

The overview reads every account when you open it; equity snapshots are recorded every 15
minutes and kept 400 days. See `docs/trading212-api.md` for the verified API facts.

## Saxo and Tiger Brokers accounts (view-only)

Like Trading 212, Saxo and Tiger Brokers accounts are **shown, never traded**: they appear on
the *Overview* page (cash, total value, open positions, equity chart) and every trading,
agent, scanner, watchlist and theme path refuses them. Each client has its own allowlist and
a test that fails the build on anything else: Saxo may only GET `/port/v1/balances/me` and
`/port/v1/positions/me` (plus the sign-in host's `/token`); Tiger may only call the
`prime_assets`, `assets` and `positions` methods. Amounts stay in the account's own currency
(JPY and KRW in whole units). A position whose value the platform does not report in the
account currency is shown as *unknown*, never converted or guessed.

**Saxo** (`docs/saxo-api.md`):

1. On developer.saxo create a **Code Flow** app: a SIM app for a demo account, a Live app for a
   real one (Live apps need Saxo's approval).
2. Set `CACTUSTRADE_PUBLIC_URL` and register the redirect address shown on the account card:
   `<CACTUSTRADE_PUBLIC_URL>/api/v1/oauth/saxo/callback`.
3. **Trading Platform Accounts → New account**, platform *Saxo*: paste the **app key** and
   **app secret**, then press **Connect to Saxo** and sign in at Saxo. The refresh token is
   stored encrypted and renewed automatically (every 15-minute snapshot keeps it alive); if it
   lapses, the account says *Reconnect to Saxo*.
4. Alternatively, for a SIM account only: paste a **24-hour developer token** (it stops working
   after 24 hours; the card shows its age).

**Tiger Brokers** (`docs/tiger-api.md`):

1. In the Tiger developer console (Open API) note your **tiger_id** and **account number**.
2. Generate an RSA key pair, upload the **public** key in the console.
3. **Trading Platform Accounts → New account**, platform *Tiger Brokers*: paste the Tiger ID,
   the account number and the **private key** (PEM, multi-line; write-only). A paper account
   number for a demo account. Tiger paper accounts have no Australian market.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `CACTUSTRADE_DB_DRIVER` | `sqlite` | `sqlite` (standalone) or `mariadb` (containers) |
| `CACTUSTRADE_DATA_DIR` | `./data` (`/data` in the image) | Database, master key, certificate |
| `CACTUSTRADE_ADDR` | `:8443`, or `:8080` with TLS off | Listen address |
| `CACTUSTRADE_TLS` | `auto` | `auto` = your certificate or a self-signed one (plain HTTP on the same port redirects to HTTPS); `off` = behind a TLS proxy |
| `CACTUSTRADE_TLS_CERT` / `_KEY` | — | PEM certificate and key |
| `CACTUSTRADE_MASTER_KEY` / `_FILE` | generated (standalone only) | 64 hex characters |
| `CACTUSTRADE_SECRETS_DIR` | — | Folder holding `db_password`, `master_key`, `metrics_token` |
| `CACTUSTRADE_DB_HOST`, `_NAME`, `_USER`, `_PASSWORD[_FILE]` | `localhost`, `cactustrade`, `cactustrade` | MariaDB connection |
| `CACTUSTRADE_METRICS_TOKEN[_FILE]` | generated into `<data>/metrics.token` | Bearer token that `/metrics` always requires (generated on first start when unset; read it from the file) |
| `CACTUSTRADE_COOKIE_SECURE` | `true` | Secure session cookie `__Host-cactustrade_session` (keep it on; `false` names it `cactustrade_session` for a plain-HTTP test) |
| `CACTUSTRADE_TRUSTED_PROXIES` | — | CIDRs allowed to set `X-Forwarded-For` |
| `CACTUSTRADE_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` (JSON logs) |
| `ETORO_DEMO_PUB` / `ETORO_DEMO_PK` (`_FILE`) | — | eToro demo key pair |
| `CACTUSTRADE_PUBLIC_URL` | Docker: `https://<LAN address>:${HTTPS_PORT}` | The address users open the app at, used in e-mailed links (password reset, username reminder, invitation) and Saxo's sign-in redirect. Set it in `.env.local` when anyone opens cactusTrade by another name or from outside the LAN. Empty = no account e-mails and no "Connect to Saxo" |
| `CACTUSTRADE_SMTP_HOST`, `_PORT`, `_TLS`, `_USER`, `_FROM` | Docker: `mailpit`, `1025`, `none` | The fallback mail server, used while none is switched on under *Setup → E-mail*; empty host = none |
| `CACTUSTRADE_SMTP_PASSWORD` / `_FILE` | `${SECRETS_DIR}/smtp_password` | Its password (never in `.env`) |
| `CACTUSTRADE_BACKUP_RECIPIENT` / `_RECIPIENT_FILE` | — | age public key(s) backups are encrypted to (see *Backups and restore*); none = no app backup, and a plain gzip with a warning from `deploy.sh` |
| `CACTUSTRADE_BACKUP_DIR` | `<data dir>/backups` (containers: `/backups`) | The folder of the app's own backups (*Setup → Backups*); set at deploy time, shown in the app, never changed by it |
| `CACTUSTRADE_BACKUP_GROUP_READ` | `false` (compose: `1`) | Backup files 0640 instead of 0600 (the host user's group reads the encrypted files) |
| `K8S_BACKUP_STORAGE` | `5Gi` | k3s/k8s: the size of the `backups` volume |
| `CACTUSTRADE_BACKUP_IDENTITY_FILE` | — | The age identity (private key) a restore decrypts with, instead of `--identity` |
| `COMPOSE_PROFILES`, `MAILPIT_PORT` | `mailpit`, `8035` | Docker: the Mailpit test mailbox at `http://localhost:8035` (this machine only, no sign-in) |
| `CACTUSTRADE_SMTP_TEST_MAILBOX_RESETS` | `false` | While the only mail server is the Mailpit test mailbox (host `mailpit`), the account e-mails (password reset, username reminder, invitation) are off: Mailpit never reaches the user. `true` sends them there anyway (a single-machine trial only; never for real users) |
| `CACTUSTRADE_SECRETS` | `db` | Where the eToro, LLM, mail and Saxo credentials are kept: `db` (encrypted in the database under the master key) or `vault` (see *Vault*) |
| `CACTUSTRADE_VAULT_ADDR`, `_MOUNT`, `_PREFIX`, `_NAMESPACE` | —, `secret`, `cactustrade`, — | Vault's address (`https://`; `http://` only to this machine), the KV v2 mount, the folder under it, a Vault Enterprise namespace |
| `CACTUSTRADE_VAULT_TOKEN_FILE` | `${SECRETS_DIR}/vault_token` when it exists | A file holding the Vault token (Vault Agent's sink, or your own) |
| `CACTUSTRADE_VAULT_K8S_ROLE`, `_K8S_MOUNT`, `_K8S_JWT_FILE` | —, `kubernetes`, the pod's service-account token | Vault's Kubernetes auth instead of a token file |
| `CACTUSTRADE_VAULT_CA_FILE` | — | PEM certificates trusted for Vault besides the system's |
| `K8S_INGRESS_NAMESPACE`, `K8S_INGRESS_POD_SELECTOR` | `kube-system`, `app.kubernetes.io/name=traefik` | k3s/k8s: the ingress controller whose pods alone may reach the app (NetworkPolicy) |
| `K8S_TRUSTED_PROXIES` | — (nobody) | k3s/k8s: the ingress controller's pod addresses / CIDRs, written into `CACTUSTRADE_TRUSTED_PROXIES` (RUNBOOK) |

### Vault (optional)

By default the credentials are encrypted in the database. With `CACTUSTRADE_SECRETS=vault`
they live in HashiCorp Vault's KV version 2 engine instead, one secret per credential at
`<mount>/<prefix>/<name>` holding `{"value": …}` (ADR-003). cactusTrade needs a policy with
`create`, `read`, `update`, `delete` and `list` on `<mount>/data/<prefix>/*` and
`<mount>/metadata/<prefix>/*`, nothing else. It renews its token before it expires and never
follows a redirect (point the address at the active node or its load balancer). Move existing
credentials once, with the server stopped or running:

```sh
CACTUSTRADE_VAULT_ADDR=https://vault.example:8200 CACTUSTRADE_VAULT_TOKEN_FILE=./vault_token \
  ./cactustrade secrets migrate --to vault --dry-run     # lists the names; then without --dry-run
```

It copies every stored credential (reading each one back), prints only the names, and leaves
the database copies in place; then set `CACTUSTRADE_SECRETS=vault` and restart. The master key
is not needed while Vault holds the credentials. If Vault is down when cactusTrade starts, it
starts without keys (nothing trades, the kill switch and web UI work); a running server keeps
the keys it has already read. The k8s manifest has no service-account token in the pod; for
Kubernetes auth add a projected token volume and point `CACTUSTRADE_VAULT_K8S_JWT_FILE` at it.

### E-mail

Set the real mail server in the app under **Setup → E-mail** (Gmail by default: turn on
2-Step Verification, create an *app password*, paste it; the page has a step-by-step guide
for Gmail, Microsoft 365 and other providers, and a test button). Until then, Docker installs
send through the bundled Mailpit test mailbox, so nothing leaves the machine — and the
account e-mails (password reset, username reminder, invitation) are off meanwhile, since a
link in Mailpit never reaches the user (PLAN 7.1.15, R54; the sign-in page then says to ask an
administrator, and the Users and E-mail pages tell the admin why;
`CACTUSTRADE_SMTP_TEST_MAILBOX_RESETS=true` overrides it for a single-machine trial). The
account e-mails also need `CACTUSTRADE_PUBLIC_URL`, the address users open the app at
(`deploy.sh` uses `https://<LAN address>:${HTTPS_PORT}` when it is empty). Each user chooses
what to be e-mailed about (trades, watchlist changes, alerts) under **Your account**, and how
often: updates come as **one summary e-mail** (a clear HTML layout, with plain text for mail
apps without HTML) at most every 5 minutes by default, or 1 minute to 1 day as chosen; nothing
is sent when nothing happened. Password-reset links, invitations, statements and two safety
notices (a real-money gate armed or disarmed, a data reset) still go at once. Tick **Send alerts at once**
to get each alert in its own e-mail straight away instead of in the summary. Mail waits
in an outbox and is retried; the outbox is on the E-mail page (envelopes only: a mail with a
link has its body blanked once sent).

**Users and sign-in help** (*Users*, admins; ADR-006). A user has a username, first and last
name, a role and an e-mail address. Add a user with an e-mail while account e-mail is on and
they get an invitation instead of a password: a one-time link (72 hours) to `/activate`, where
they choose their password; until then they show as *invited, waiting* and cannot sign in.
*Resend invitation* sends a new link (at most 3 per address per hour). Without an e-mail, or
with account e-mail off, you set a password and give it to the user yourself (the page says
why). Changing another user's e-mail tells the old address and cancels their open links; your
own address is changed under **Your account** with your password. On the sign-in page
**Forgot password or username?** is always shown: *I forgot my password* (by username; a link
valid 30 minutes) or *I forgot my username* (by e-mail; one mail listing every username on that
address). The answer is the same whether or not anyone matched. When account e-mail is off the
page says to ask an administrator.

**Owner checklist for account e-mails** (PLAN R54.10):
1. *Setup → E-mail*: switch on a real mail server (e.g. the Gmail preset with an app password,
   or your provider's SMTP) and **Send test e-mail**; it must arrive in a real inbox.
2. Public address: if anyone opens cactusTrade by another name than
   `https://<LAN address>:${HTTPS_PORT}` or from outside the LAN, set
   `CACTUSTRADE_PUBLIC_URL=https://<that address>` in `.env.local` and run
   `./deploy.sh --upgrade`.
3. The Users page and *Setup → E-mail* show account e-mails as on.
4. Give your own user an e-mail (*Your account*), then in a private window try Forgot username
   and Forgot password; create a test user with a second address, open the invitation, sign
   in, and delete the user.

Do not set `CACTUSTRADE_SMTP_TEST_MAILBOX_RESETS=true` for real users: Mailpit never reaches
them.

**Trading statements** (*Setup → System → Trading statements*): schedules that e-mail a PDF
statement daily (Monday to Friday, 22:30 UTC), weekly (Saturday 06:00 UTC) or monthly (the
1st, 06:00 UTC) to up to 10 addresses — the combined statement of the accounts you own and,
as you choose, one per account and one per exchange, attached to one e-mail per recipient.
Each statement opens with a summary written from its figures (no LLM) and shows equity per
currency (never added across currencies), cactusTrade's closed trades, open positions at the
end, drawdown, risk events, agent activity and LLM use. *Preview* downloads a PDF without
e-mailing it; *Send now* e-mails the last complete period. Each period is sent once, also
across restarts. Statements describe past records only.

## API

The API is OpenAPI-first ([`api/openapi/cactustrade.yaml`](api/openapi/cactustrade.yaml)).
Swagger UI is at `/api/docs` and the contract at `/api/openapi.yaml`. Programs use API keys
(`Authorization: Bearer ctk_…`) created on the *API keys* page. A key's role never exceeds its
owner's. Roles: `viewer` (read-only), `operator` (also start/stop/kill switch), `admin`.
Health and monitoring endpoints: `/healthz`, `/readyz`, `/metrics` (Prometheus, always
behind the metrics token) and `GET /api/v1/system/health` (admin: 503 when a trading loop
is not alive, naming the account). Alert rules: [`docs/RUNBOOK.md`](docs/RUNBOOK.md).

Every `/api/` route is rate-limited per user or API key and per address: reads 600/min,
other methods 60/min, CSV exports 10/min, live-stream connects 30/min; over a limit the
answer is 429 with `Retry-After`. **Pause, stop and the kill switch are never rate-limited.**
Request bodies are capped at 1 MiB (JSON bodies at 64 KiB; more is 413). Every log line about
an account names its `account_id` and `mode` (`demo` / `real`).

> **The first start after upgrading to the `__Host-` cookie (PLAN 7.4) signs everyone out
> once.** The session cookie is now called `__Host-cactustrade_session` (the browser then
> only accepts it over HTTPS, for the whole site, from this host only). The old
> `cactustrade_session` cookie is no longer accepted and is cleared; sign in again.

## Development

```sh
make check          # gofumpt, golangci-lint (incl. layering), vet, tests + coverage gates,
                    # MariaDB integration tests, govulncheck, contract drift, web checks
make test           # unit tests (the SQLite repository suite and the allowlist guardrail)
make test-int       # the same repository suite against MariaDB 11 (Docker)
make check-in-container   # lint, tests and image build with only Docker installed
make etoro-spec     # re-download eToro's OpenAPI spec and check the allowlist against it
```

Rules for contributors and coding agents are in [`CLAUDE.md`](CLAUDE.md) and
[`.claude/agents/`](.claude/agents). Architecture: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).
Verified eToro facts: [`docs/etoro-api.md`](docs/etoro-api.md).

## Licence

Public domain, on the same terms as SQLite (see [`LICENSE`](LICENSE)). Third-party modules
keep their own licences.
