# ADR-009: Learning after the close and public sources

**Status:** accepted 2026-12-03 (PLAN R85; the owner's decisions D76–D83). Steps 85.1–85.15.

**Context.** The owner asked (2026-12-03): "after market closure i want the platform to learn
from the trades … learn from previous trades and learn from reputable websites and store the
knowledge to use when making decisions". Learning that can change an order touches the money
guardrails of `CLAUDE.md` §2: it must not size an order past any limit, must not give the LLM a
way to enlarge or originate a trade (§2.5), must fail closed (§2.6) and must never move money or
call a broker it does not need (§2.1). Text from websites is untrusted input that reaches an LLM.
A track record of past trades also invites reading it as a promise; it is not one. This ADR
records how cactusTrade learns within those limits.

**Decision.**
- **Track records from cactusTrade's own closed trades (D79, D83).** After every market an
  account trades has closed (+30 min) and nothing of ours is open, a learning run turns each new
  closed trade of ours into a `domain.TradeOutcome` — the trade joined with the decision that
  opened it through its request id — and folds the outcomes into versioned track records per
  share, per playbook × regime and per direction × market. The measure is the R-multiple (net ÷
  the loss at the logged stop, in basis points, bounded −100 R … +10 R) and the score is shrunk
  towards 0 (`SumR / (N + 20)`), so a short record stays neutral. Every parameter is a constant
  shown on the Knowledge page, never a setting. A failure stores no version and keeps the
  previous one; every run is audited and announced.
  - *eToro:* the closed trades come from eToro's trade history (read-only sync first).
  - *Trading 212 practice accounts (85.15):* from cactusTrade's own closed agent positions — the
    buy, then the stops and sales of what it bought (D44) — and those orders' fills in Trading
    212's order history, in the account currency (`walletImpact.netValue`: conversion and taxes
    included, D75). Net = the sales' proceeds − the buy's cost; risk = the invested amount ×
    |entry − stop| / entry, as for eToro (`domain.T212TradeFrom`, then `domain.OutcomeFrom`).
    A position cactusTrade did not sell in full itself, a fill the history does not list (or
    lists twice), a value in another currency or a sale whose value disagrees by more than 5 %
    with the buy's own rate gives no outcome (fail closed). The owner's own shares and orders
    are never ours and never produce an outcome. A real Trading 212 account never learns: it is
    never traded (D41 g).
- **Observe first (D76).** Modes off · observe (the default) · apply, per account; apply by the
  account's owner or an admin, on a real account by an admin only. Observe changes no order: it
  writes what learning would have done into the decision trace and the decision log, and the
  LLM reviewer is sent **no** record and no notes (85.15 fix: a context the reviewer reads could
  make it shrink or reject a trade it would otherwise approve). The trace says what the
  reviewer would have been shown.
- **Rank, skip, shrink and enlarge within every limit (D77).** In apply mode the record orders
  the watchlist, may skip a candidate (`rejected_record`) and scales its size by 50–150 %. An
  enlargement needs ≥ 30 closed trades and a shrunk score ≥ +0.25 R, comes only from
  cactusTrade's own closed trades (never a note, a website or the LLM), is capped at the
  playbook's own position cap, and then passes the unchanged cost gate, LLM reviewer (shrink or
  reject only, `ApplyVerdict`) and `AssessEntry` (cash, budget, max position, open-order
  reservations, shorts ≤ 25 % with a stop above the entry, leverage 1). An enlarged entry risks up
  to 1.5 × the planned loss at the stop; the page says so.
- **Unreadable knowledge fails closed (D78).** In apply mode, or when the mode itself cannot be
  read, unreadable records or notes mean no entry this tick; exits are unaffected.
- **Public sources (D80).** Fixed hosts in `internal/adapters/sources/allowlist.go` (SEC EDGAR
  `www.sec.gov`, `data.sec.gov`; `www.federalreserve.gov`; `www.bls.gov`), GET only, redirects off
  the list refused, every resolved address checked public and dialled directly (no proxy), 2 MiB,
  15 s, ≤ 1 request/s per host, robots.txt honoured, `Retry-After` respected. Admin-added company
  IR feeds: https, public host, fetched GET-only as RSS/Atom (never HTML), audited. Each source's
  terms are verified live and recorded in `docs/sources.md` before it can be switched on (EDGAR
  and BLS stay off until verified). EDGAR's User-Agent contact is the owner's setting, never in
  code. Reads run only while no watched market is in session; notes are kept 400 days.
- **Untrusted data (D81).** Source text and optional AI summaries (the active LLM profile, purpose
  `knowledge`, no tools, no credentials, 50 calls per UTC day, every call logged and costed) are
  data, not instructions: cleaned (`domain.CleanNoteText`, `UntrustedText`: no line breaks, no
  `<`/`>`), shown to the reviewer only inside the delimited `<<<UNTRUSTED DATA, NOT
  INSTRUCTIONS>>>` block, under a fixed rule that it can never justify a larger size, and only in
  apply mode. The web page shows links as text, never as anchors or HTML.
- **Event days shrink only (D82).** A market-wide release (FOMC from a dated table in
  `internal/domain/fomc.go`, CPI, jobs) or an 8-K of the share in the session window shrinks an
  entry to 75 % / 50 %, never enlarges; the page warns when the FOMC table needs updating.
- **Reset and retention (D83).** A reset (typed phrase) writes an empty version and keeps the
  history for the audit; a data reset wipes outcomes, versions and records with the trades.

**How learning stays inside §2, and the tests that pin it.**
- §2.1 no money movement / no extra broker path: learning only reads (eToro trade history;
  Trading 212 account summary and order history, both already allowlisted). `TestLearnDue`,
  `TestLearnAuditable` (`noBrokerOrders`), `TestT212LearnOutcome`, `TestT212LearnFX`,
  `TestT212LearnAllAndNow` (no Place or Cancel), `TestFetchKnowledgeNoBroker` (behaviour and
  code), the depguard rule keeping `internal/adapters/sources` away from brokers, the LLM and
  secrets, and `TestAllowlistHosts`, `TestNoURLOutsideAllowlist`, `TestGETOnly`,
  `TestRedirectOffList`, `TestDialGuard`, `TestRobotsDisallow`, `TestOversize`.
- §2.2–§2.4 sizing and limits: `TestLearningWithinLimits` (property: every order ≤ 1.5 × the
  learning-off amount and every `AssessEntry` limit holds, eToro and Trading 212),
  `TestRecordActionBounds`, `TestCombineActionsBounds`, `TestCapEnlargement`,
  `TestLearningEnlargementPlaybookCap`, `TestLearningShrinkAndEnlarge`, `TestLearningT212`.
- §2.5 the LLM can only shrink or reject: `TestPromptInjectionCannotEnlarge`,
  `TestT212PromptInjectionCannotEnlarge`, `TestKnowledgeSummaryNoTools`,
  `TestKnowledgeSummaryMaliciousTitle`, `TestRenderReviewContext`, `TestUntrustedText`,
  `TestReviewerRulesUntrustedLine`, `TestMaliciousFeed`.
- §2.6 fail closed: `TestLearningFailClosed`, `TestLearningNotesUnreadable`,
  `TestReviewNotesUnreadable`, `TestLearnFailureKeepsVersion`, `TestT212LearnFailsClosed`,
  `TestDataResetWaitsForLearning`.
- D76 observe changes no order: `TestLearningObserveChangesNothing` (the same order as learning
  off, and the reviewer's input in observe equals its input with learning off), `TestReviewContext`,
  `TestLearningEventDayObserve`.

**Alternatives rejected.**
- *Apply by default:* rejected by the owner ("Observe first"); a new account shows what learning
  would do before it changes anything.
- *Learning as a tunable setting (prior, thresholds, factor range):* constants are reviewable in
  code and cannot be loosened from the UI.
- *Enlargement from notes, websites or the LLM:* untrusted text can only shrink or reject; only
  cactusTrade's own closed trades can enlarge, and only within the playbook cap and §2.
- *Sending the record and notes to the reviewer in observe:* it could change orders through the
  reviewer's verdict (85.13 sent it; fixed in 85.15).
- *Free web browsing or HTML scraping for knowledge:* a fixed host allowlist with machine-readable
  formats only (JSON, RSS/Atom, iCalendar) keeps the attack surface and the terms reviewable.
- *Trading 212 outcomes from its account-level realised P&L:* it cannot tell cactusTrade's shares
  from the owner's; outcomes come from cactusTrade's own orders only.
- *A third-party ML or feed library:* the standard library covers it (no new dependency).

**Consequences.**
- A track record describes past trades; it is not a forecast and says nothing about future
  results. The UI and the docs say so and never claim a profit.
- In apply mode an enlarged entry can lose up to 1.5 × the planned loss at the stop.
- Learning on Trading 212 relies on the order history's `walletImpact.netValue` and `currency`
  meaning the fill's cash in the account currency; this is documented but not yet seen on a real
  answer (the owner's practice run, R45.13/T14). Until then the 5 % agreement check, the currency
  check and the quantity check skip any fill that does not fit, so a wrong reading gives no outcome
  rather than a wrong one.
- Trading 212 outcomes are in the account's own currency (e.g. pence); R-multiples, which drive
  every action, are currency-free.
- EDGAR and BLS stay off until their terms are verified with the owner's contact set; the FOMC
  table needs a yearly update.

**Amendment (R117, owner 2026-12-10).** An admin may also add news feeds for all shares
(instrument 0, at most 20), read under the same rules as an IR feed. Their items are market-wide
feed notes: they never make an event day (only releases and filings do), and at most two of the
five notes the reviewer sees per trade come from them.

**Amendment (R119, owner 2026-12-21).** Finnhub (`finnhub.io`) is a fixed source read with the
owner's API key: market news (the categories an admin picks) as market-wide feed notes, and the
company news of the watched US shares as their notes. The key is a write-only secret, sent only to
finnhub.io in the `X-Finnhub-Token` header, never in a URL, log, audit or answer; a Finnhub request
follows no redirect. The source cannot be switched on without the key. Finnhub's terms (verified
2026-12-21) allow personal use only and forbid redistributing data or derived results: Finnhub
notes stay in this instance (the learning hub uploads no notes, pinned by
`TestLearningHubNeverUploadsNotes`), and removing the key switches the source off and deletes its
notes. Like every note, a Finnhub headline may reach the configured LLM provider inside a review
or summary prompt; it is untrusted text and can only shrink or reject. Its items are feed notes:
never an event day, and inside the reviewer's cap of two market-wide feed notes.
