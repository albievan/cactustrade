# eToro Public API — verified facts

Verified 2026-11-22 against `https://api-portal.etoro.com/llms.txt`, the guides it links
(authentication, rate limits, market orders) and `openapi.json` **v1.419.0**. Re-verify with
`make etoro-spec` (downloads the spec to `.cache/etoro/`, prints the path list and diffs it
against `internal/adapters/etoro/allowlist.go`). The live docs win over this file; update it
when they change.

## Hosts and authentication

| Item | Value |
|---|---|
| REST base | `https://public-api.etoro.com` |
| WebSocket | `wss://ws.etoro.com/ws` |
| Headers | `x-api-key` (application key) + `x-user-key` (user key) + `x-request-id` (UUID, **required on every operation**) |
| Alternative | OAuth2 bearer — not used by cactusTrade |
| Errors | `401` bad/missing key; `422 {"errorCode":"RequestIdRequired"}` without `x-request-id`; body `{errorCode, errorMessage}` |
| Keys | eToro → Settings → Trading → API Key Management → Create New Key. **Each key is bound to one environment (Demo or Real)** and to Read or Write permission; optional IP allow-list and expiry; SMS verification |

**Consequence:** demo and real need *separate* key pairs. cactusTrade stores them as separate
secrets (`etoro_demo_*`, `etoro_real_*`) and only ever loads the pair of the current mode.

## Demo vs real

Demo and real share the host. Most demo paths add a `demo` segment, but **not always in the
same position** (`/trading/info/demo/pnl` vs `/trading/info/real/pnl`;
`/trading/demo/positions/{id}` vs `/trading/positions/{id}`). The adapter therefore keeps an
explicit demo/real path pair per operation in `allowlist.go`; the mode is chosen in one place.

## Operations cactusTrade uses (the allowlist)

| Operation | Demo | Real | Quota |
|---|---|---|---|
| Instrument search (free text, ≤50) | `GET /api/v2/market-data/instruments/search` | same | market data 120/60s |
| Industries (stock sectors; item fields undocumented: first `*id*` int and `*name*` string are read) | `GET /api/v1/market-data/stocks-industries` | same | market data |
| Screen (field search with filters: `industryNameId`, `isCurrentlyTradable`; sort `-popularityUniques7Day`) | `GET /api/v1/market-data/search` | same | market data |
| Instrument metadata | `GET /api/v2/market-data/instruments` | same | market data |
| Exchanges | `GET /api/v1/market-data/exchanges` | same | market data |
| Bid/ask rates (≤1000 ids) | `GET /api/v2/market-data/rates` | same | market data |
| Candles (≤1000, asc/desc; OneMinute…OneWeek) | `GET /api/v1/market-data/instruments/{instrumentId}/history/candles/{direction}/{interval}/{candlesCount}` | same | market data |
| Eligibility (≤100 ids) | `POST /api/v2/trading/info/demo/eligibility` | `POST /api/v2/trading/info/eligibility` | dedicated 20/60s |
| Cost breakdown (spread, markup, fees, **tax**) | `POST /api/v2/trading/info/demo/costs` | `POST /api/v2/trading/info/costs` | dedicated 20/60s |
| Portfolio + PnL + `credit` | `GET /api/v1/trading/info/demo/pnl` | `GET /api/v1/trading/info/real/pnl` | portfolio 60/60s |
| Order lookup (`orderId` or `referenceId`) | `GET /api/v2/trading/info/demo/orders:lookup` | `GET /api/v2/trading/info/orders:lookup` | portfolio 60/60s |
| Close-order status | `GET /api/v1/trading/info/demo/close-orders/{orderId}` | `GET /api/v1/trading/info/real/close-orders/{orderId}` | portfolio 60/60s |
| Trade history (`minDate`) | `GET /api/v1/trading/info/trade/demo/history` | `GET /api/v1/trading/info/trade/history` | default 60/60s |
| Open order | `POST /api/v2/trading/execution/demo/orders` | `POST /api/v2/trading/execution/orders` | **execution 20/60s shared** |
| Cancel open order | `DELETE /api/v2/trading/execution/demo/orders/{orderId}` | `DELETE /api/v2/trading/execution/orders/{orderId}` | execution |
| Close position (full or `UnitsToDeduct`) | `POST /api/v1/trading/execution/demo/market-close-orders/positions/{positionId}` | `POST /api/v1/trading/execution/market-close-orders/positions/{positionId}` | execution |
| Set/tighten SL/TP | `PATCH /api/v2/trading/demo/positions/{positionId}` | `PATCH /api/v2/trading/positions/{positionId}` | default 60/60s |

### Open order body (v2)

`{action:"open", transaction:"buy", instrumentId, settlementType:"real", orderType:"mkt",
leverage:1, amount:<USD>, orderCurrency:"usd", stopLossRate, takeProfitRate,
stopLossType:"fixed"}`. `amount`/`units` are mutually exclusive; **only USD** order currency
is supported. `stopLossRate`/`takeProfitRate` are absolute rates and can be set at entry.
Response `{token, orderId, referenceId}` — **200 = accepted for processing, not executed**.
`referenceId` echoes our `x-request-id`. Poll `orders:lookup`: status 3 Filled,
5 PartiallyFilled, 4 Rejected, 10 RejectedPartiallyFilled, 1/2/11/12 pending.
`positionExecutions` lists the resulting `positionId`s.

### Execution as implemented (phase 4.6, spec v1.419.0, demo only)

- **Open** `POST …/demo/orders` body has exactly `action, transaction, instrumentId,
  settlementType, orderType, leverage, amount, orderCurrency, stopLossRate, takeProfitRate,
  stopLossType`; `takeProfitRate` is left out when there is no target (the spec allows 0 but
  does not say whether 0 means "none"). The answer's `referenceId` must equal our
  `x-request-id` and carry an `orderId`, otherwise the outcome counts as unknown.
- **Close** `POST …/demo/market-close-orders/positions/{positionId}` body is
  `{"InstrumentID": <id>}` only (`UnitsToDeduct` never sent: always the whole position). The
  answer's `orderForClose.orderID` is polled with `GET …/demo/close-orders/{orderId}` (status
  ids as below; `positions[]` carries `units`, `amount`, `rate` once closed).
- **Cancel** `DELETE …/demo/orders/{orderId}`; 200 = request accepted; confirm with the lookup
  (7 Canceled / 9 CanceledPartiallyFilled; 6 PendingCancel still in flight). The spec calls it
  idempotent for an order already closed or cancelled.
- **Status ids** (lookup and close-orders): 1 Received, 2 Placed, 6 PendingCancel,
  11 WaitingForMarket, 12 PendingTriggeredRate → pending; 3 Filled; 4 Rejected; 5
  PartiallyFilled → partial; 7 Canceled, 8 Expired → cancelled; 9 CanceledPartiallyFilled and
  10 RejectedPartiallyFilled → partial *and final*. Terminal: 3, 4, 7, 8, 9, 10. Anything else
  → unknown.
- **Lookup** by `orderId=` when eToro's order id is known (from the open's answer), else by
  `referenceId=` (see the live findings below). The answer's `orderId` must be the one asked
  for. `asset.side` is `long|short` in the schema but `buy` in eToro's own example; both
  spellings are read. `asset.settlementType` is read in any case (`REAL` live), `asset.leverage`
  and each `positionExecutions[]`: the amount from `initialExposureAccountCurrency`, else
  `marginAccountCurrency`, else `investedAmountCurrency`; `openingData.units` or
  `remainingUnits`, `openingData.avgPrice`, `stopLossRate`, and `state` (`closed` = eToro
  already closed the position).
- No retries for account changes; 5xx/timeout/network error = outcome unknown; 4xx = not
  accepted; 429 pauses the execution group for `Retry-After` (default 5 s, at most 60 s). Reads
  keep their retries with a fresh `x-request-id` per attempt. Redirects are never followed.
- Still unverified (U1–U11 in `docs/PLAN.md`): e.g. what eToro does with a resent
  `x-request-id` (U1) and whether a 429 is answered before processing (U7).

### How the app uses execution (phase 4.7–4.14, demo only)

- **Request ids.** Every open, close and cancel is a row in `orders` (state `created`) before
  anything is sent; the row's UUID is the `x-request-id`. The open's answer gives eToro's
  `orderId`, which every later lookup uses (`orders:lookup?orderId=`); `referenceId=` is tried
  only after a lost or 429 answer (it answered 404 live, 2026-11-24). The row moves to `sent` (stored) before the HTTP call.
- **Polling.** An open is looked up at 1, 2, 4, 8, 15 and 30 s after the send; still pending at
  60 s → a cancel (its own stored id); still unknown to eToro (404) 2 min after the send →
  `abandoned`, never resent. A close is read by eToro's `orderForClose.orderID` at 1–30 s.
- **Resends.** **An open is never resent** (PLAN decision review-M3, stricter than OD2, until
  U1 and U7 are verified): one send per open. After a 429 the executor waits `Retry-After` and
  looks the order up by its `referenceId` (no `orderId` yet): found → followed like any open; 404 → the normal
  poll schedule, `abandoned` 2 min after the send, its cash reserved until then. A close
  answered with 429 or lost (and the position still in the portfolio) is resent with the same
  id (≤ 5 sends); a cancel ≤ 3.
- **Fill check.** Every execution must be the long shape (real, long, ×1) or the short shape
  (cfd, short, ×1), on our instrument, with a stop on the losing side within 1 % of the stop we
  sent. Otherwise the position is closed at once, the instrument blocked and an alert raised.
- **Pacing.** The client's execution limiter (20 per 60 s per key) paces everything. The
  position cap (open positions plus pending orders) is **8 by default and at most 15**
  (`HardMaxOpenPositions`, D12): at the hard limit a kill with 15 positions and 5 pending
  orders sends exactly 20 requests in one window.
- **Real accounts.** Refused before any I/O by the eToro client, the executor, `IntentFor`, the
  risk engine and agent Start. Reconciliation only reads them.

### Live findings (demo, 2026-11-24, verified)

The first two live demo opens (GOOG and AAPL, $100 each, market orders, eToro order ids
396359836 and 396377388) showed, with the recorded answer in
`internal/adapters/etoro/testdata/recorded/lookup_filled_by_order_id.json` (sanitised:
`accountId` and `gcid` set to 0):

- **Fill speed:** both were filled within 0.4 s of the request (`requestTime` →
  `executionTime`).
- **`orders:lookup?referenceId=<our x-request-id>` answered HTTP 404**, before and after the
  fill, for both orders. **`orders:lookup?orderId=<eToro order id>` works** and returns the
  whole order. cactusTrade therefore looks an order up by `orderId` whenever it has eToro's
  order id (every accepted open); `referenceId` remains only for an open whose answer was
  lost or rate limited (and then 404 is expected: it is abandoned after 2 min; since R97 its
  fill is adopted only when that order's own lookup lists it, else it is held for a person:
  see "Proving a position is cactusTrade's" below).
- **`investedAmountCurrency` is not the invested amount:** it was `1` for a $100 position.
  `initialExposureAccountCurrency` (99.985) and `marginAccountCurrency` (99.99, the same at
  leverage 1) are. cactusTrade reads them in that order.
- **`asset.settlementType` is upper case** (`"REAL"`); the schema shows lower case. Read in
  any case.
- **`positionExecutions[].state`** can be `closed` in the order's own lookup: eToro's
  take-profit closed the GOOG position (opened 275.99, TP 276.67) before cactusTrade looked.
  Such a position is recorded as cactusTrade's and settled as closed at once.
- `asset.side` was `long`; `status` `{id: 3, name: "Filled", errorCode: 0}`; the stop eToro
  set was 275.18 for the 275.172243 sent (rounded to the instrument's precision).
- A cancel (`DELETE …/demo/orders/{orderId}`) of an order that had already filled was answered
  200 every time (151 times in 90 minutes before the fix): **200 on a cancel says nothing
  about the order**. cactusTrade now sends at most one accepted cancel per order and waits
  for the lookup.

### Unverified until the owner's live demo run (PLAN 4.17)

Each is handled fail-closed today. 4.17 records fixtures and settles them.

| # | Question | How cactusTrade behaves meanwhile |
|---|---|---|
| U1 | What eToro does with an open resent with the same `x-request-id` (deduplicate, refuse, or a second order) | An open is never resent (review-M3): one send; a lost or 429 answer is settled by lookup only |
| U2 | How long until `orders:lookup` finds a new order | **Partly settled 2026-11-24:** by `orderId` the filled demo orders were found; by `referenceId` they were never found (404). Lookups use `orderId` when known. A 404 within 2 min of the send is "in flight": cash stays reserved and the instrument blocked; after 2 min → abandoned, unless eToro accepted it (pending): then it is held, reserved, with one warning (review-c) |
| U3 | No lookup by reference for closes; what a second close of a closed position returns | Closes are read by eToro's order id; a lost close answer is settled by re-reading the portfolio; "position not found" and absent from the portfolio → recorded closed |
| U4 | LSE stop and rate units (GBX vs GBP, Q1) | No LSE entries (OD9); every fill's stop must be within 1 % of ours (a ×100 mix-up fails) |
| U5 | Whether the newest candle is still forming | Every bar that has not closed at the decision time is dropped; the newest closed bar must be at most two intervals old |
| U6 | What `isPotential` means in eligibility | Counted as "not offered". Observed 2026-11-24: false on every config eToro offered for BARC.L, AAPL and CBA.ASX |
| U7 | Whether a 429 is answered before the request is processed | An open answered 429 is not sent again; the lookup after `Retry-After` adopts it if eToro processed it anyway, else it is abandoned after 2 min |
| U8 | Whether a status-11 (waiting for market) order can be cancelled | A cancel is sent at 60 s (after a lookup) and confirmed by lookup. An accepted cancel is never repeated (eToro answers 200 even for a filled order, 2026-11-24); unconfirmed after a minute → one warning. A refused or abandoned cancel is retried at most 3 times in all, a minute apart. Entries in that instrument stay blocked while the order is open |
| U9 | Partial fills of orders by amount | The filled part is recorded and checked like any fill; a partial that eToro reports final ends `cancelled` with its positions kept |
| U10 | Whether `credit` already excludes cash held for pending orders | Our own non-final orders *and* eToro's `ordersForOpen` are both subtracted (double counting, conservative, D24). **Seen 2026-12-06 (R102):** while crypto orders were pending (later refused), `credit` did not drop (demo $101,711.80, real $131.95) yet `ordersForOpen` listed them, so the equity (credit + pending + positions) counted them twice and the drawdown limit tripped when they were refused. **Decided D100 (owner, 2026-12-06):** the eToro equity is credit + open positions; pending orders are left out of it (they still count as money in use for the cash check) |
| U12 | `positions[].unrealizedPnL.pnL` (D84 decides on it): its currency (assumed USD, the account currency), whether it includes the closing spread or fees, and when it is `null` (seen in our recorded fixture `pnl.json`) | A `null` P&L is "unknown" (`Position.PnLUnknown`) and never read as no loss: the long is held. A P&L ≥ 0 closes the long with a market order, so the fill can still be lower (slippage) |
| U11 | How quickly a fill shows in `pnl` | **Partly settled 2026-11-24:** fills took < 0.4 s; the order's own lookup lists each position with its `state` (a position already closed reads `closed`). How quickly `pnl` shows a fill is still unmeasured: a recorded position missing from the portfolio is taken for closed only 2 min after it was recorded |
| U13 | Whether the portfolio's `positions[].orderID` (with `orderType`) equals the `orderId` of our create-order answer and `orders:lookup` (R97) | Not read: a position is cactusTrade's only by its own order's lookup (stored position id or `positionExecutions`); anything else one of our orders may have opened is held for a person |

### Proving a position is cactusTrade's (R97 97.2, checked 2026-12-06)

D96 ("any trades not done by cactusTrader will not be touched"): a position is cactusTrade's
only when its own order's executions prove it. Checked in eToro's OpenAPI spec (v1.427.0,
downloaded 2026-11-27 by `make etoro-spec`; the live portal answered 403 to a scripted read on
2026-12-06) and in our recorded fixtures:

- **`orders:lookup` lists the order's own positions** (`positionExecutions[].positionID`; each
  execution's `openingData.orderId` is "the order identifier that opened the position"). This
  is the proof cactusTrade uses: the position id an open stored from its own lookup, or a
  later lookup of that very order (by `orderId` when known, else `referenceId`) listing the
  position. No new path: the lookup is already allowlisted.
- **The portfolio has an `orderID` per position** (`pnl` and `portfolio`:
  `TradingRealAdminApi_Position.orderID`, "Original orderID the position was opened by. Need to
  match together with orderType"; the `pnl` example spells it `orderId`). Our recorded
  portfolio fixtures (`testdata/pnl.json`) were written before this was needed and do not carry
  it, and no live answer has been recorded with it. **Unverified (U13):** whether it equals the
  `orderId` the create-order answer and `orders:lookup` give for a market order by amount
  (the spec ties it to `orderType`). Until a live demo answer shows that, cactusTrade does not
  read it and never treats it as proof; a position no lookup proves is held for a person.

### Trade history as implemented (phase 6.3, read-only)

`GET …/trade/demo/history` (real: `…/trade/history`), default quota group. Query `minDate`
(a date), `page`, `pageSize` (100). cactusTrade reads windows of 364 days from the requested
start ("1 year − 1 day", the spec's limit), at most 50 pages per window, and keeps each trade
once per `positionId`, in the window its close falls in. Any failed page fails the whole read
(nothing partial is stored). Fields read per closed trade:

| Field | Use |
|---|---|
| `positionId`, `instrumentId`, `orderId` | identity; `orderId` is eToro's id of the open (0 = not reported) |
| `isBuy`, `leverage` | direction (long / short) and leverage |
| `openTimestamp`, `closeTimestamp` | times (UTC); a trade without a close time or position id is skipped with a warning |
| `openRate`, `closeRate`, `stopLossRate`, `takeProfitRate` | rates (exact decimals, micros) |
| `units` | units (micros) |
| `initialInvestment`, else `investment` | the amount invested (cents; `initialInvestment` when present and > 0) |
| `netProfit` | the net result in USD (cents). **Assumed to be after fees (RU5, unverified)**: gross = net + known fees |
| `fees` | USD (cents). **Missing or null = unknown**: kept apart (`fees_known` false) and never counted as 0 |

The first sync of an account reads 90 days (OD18); later ones start 2 days before the latest
stored close. Unverified until a live run: whether eToro answers a window up to its end or up
to now (the per-position de-duplication makes both give the same result).

### Shorts (owner's decision D19)

A short is `transaction: "sellShort"` with `settlementType: "cfd"` at `leverage: 1` — the
second and last order shape the adapter knows (`orderShape`). Eligibility needs a
`leverageConfigs` entry with `settlementType: cfd`, `direction: short|sell`, `1` in
`leverageValues` and `isPotential: false`. A conforming short position has
`settlementTypeID: 0` (CFD), `isBuy: false`, leverage 1. CFDs carry overnight fees and
margin; cactusTrade closes every position before the session ends.

### Share vs CFD

Settlement is chosen with `settlementType` (`cfd | real | realFutures | marginTrade`).
`real` = "the real instrument held in full value". On v2 it is optional, and **what an
omitted value resolves to is not documented**, so cactusTrade always sends `real` (a
constant) and checks the eligibility response's `leverageConfigs[]` for an entry with
`settlementType: real`, `direction: long`, leverage 1 before the first trade. After a fill the
position's `settlementTypeID` must be `1` (Real Asset); anything else is closed at once and
the instrument is blocked (fail closed).

### PATCH SL/TP warning

The spec says: "deepening a stop loss beyond the allowed maximum stop loss will cause funds
to be transferred from the account balance into the position margin." cactusTrade only ever
**tightens** a long stop (raises it), never deepens it.

## How the phase-2 client reads the answers (2026-11-23, spec v1.419.0)

- **Ids in queries** (`rates.instrumentIds`, `instruments.instrumentsIds`) are `style: form,
  explode: false`: one comma-separated value.
- **Rates**: `bid`, `ask` and `date` are nullable; an instrument without all three is left
  out (callers treat a missing quote as stale). `quoteType` is `realtime` or `delayed`.
- **Candles**: requested `desc` (newest N) and sorted oldest-first by the client.
- **Portfolio**: `credit` is the available cash (missing → error, fail closed). Money committed
  to pending orders is `ordersForOpen[].amount` + `orders[].amount` (entry orders). A
  position's `amount` is USD; `openRate` is in the **instrument's currency**
  (`openConversionRate` converts to USD) — for LSE that is GBP or GBX (open question Q1).
- **Eligibility** is "real long x1" only when `allowOpenPosition` and a `leverageConfigs`
  entry has `settlementType: real`, `direction: long|buy`, `1` in `leverageValues` and
  `isPotential: false`. The meaning of `isPotential` is not documented, so it counts as
  "not offered" (fail closed) until checked live (2.7).
- **Market** is inferred from the symbol: `XXX.L` = LSE; `XXX.ASX` = ASX (eToro lists e.g.
  `CBA.ASX`, priced in AUD — etoro.com/markets/cba.asx, 2026-11-23; whether a given ASX share is
  offered as a real share long x1 is left to the eligibility check, so a CFD-only listing is
  refused); plain tickers and US share-class suffixes (`BRK.B`) = NYSE/NASDAQ; any other
  suffix is unsupported. Orders are sized by stop distance as a fraction of the price, so a
  quote currency other than USD (GBX/GBP, AUD) does not change the size; P&L and amounts
  are in the account's USD as eToro reports them. The exchanges endpoint
  has no documented response schema, so exchange ids are stored but not relied on.
- **Errors**: gateway `{errorCode, errorMessage}`, API `{success:false, error:{code,message}}`
  and RFC 7807 problem details are all parsed. 404 → not found; anything else → unavailable
  (fail closed). 429 and 5xx are retried (reads only) with `Retry-After` / jittered backoff;
  a 429 also pauses that quota group in the client-side limiter.

## Settling Q1, U6 and the fixtures from real answers (console, 2026-11-24)

`cactustrade etoro-probe --account ID --symbol SYM [--raw] [--record DIR]` asks, read only and
with a demo account's own keys, search, instrument metadata, rates, the last 3 one-minute and
one-day candles, eligibility and the costs of a $100 long (and short, when offered), and prints
the bid/ask numbers exactly as sent and every `leverageConfigs` entry (incl. `isPotential`).
The spec's instrument schema has **no currency field**; the probe lists any field whose name
mentions "currency" if eToro sends one. `--raw`/`--record` output is sanitised (account ids,
gcid, cid, user names, tokens). The client passes each read answer to
`Config.RecordAnswer`; account changes never reach it. Nothing in this file changes until the
owner's run records the answers (PLAN 2.7, "Console tooling for 2.7 and 3.6").

## Rate limits

Rolling 60-second window per user key. `429` with `errorCode: TooManyRequests` and
`Retry-After` (seconds); every response carries `RateLimit-Limit`, `RateLimit-Remaining`,
`RateLimit-Reset`, `RateLimit-Policy: <limit>;w=<window>`. Groups used by cactusTrade:
market data 120, portfolio 60, default 60, execution 20 (open + close + cancel together),
eligibility 20, costs 20.

**Consequence:** the kill switch can close at most ~20 positions a minute. The risk engine
caps open positions (default 8) so that a full flatten fits in one window with room for
retries.

## WebSocket

`wss://ws.etoro.com/ws` (verified 2026-11-23 against api-portal.etoro.com/core/websocket/
authentication, topics, control-channel and instrument-rates pages).

- Request envelope `{id, operation, data}`. **Authenticate** first, also for public market
  data: `data: {userKey, apiKey}`. Reply `{id, operation, success}`; on failure also
  `errorCode` (InvalidKey, Unauthorized, Forbidden, TooManyRequests, …) and `errorMessage`.
  Subscribing before authenticating fails with `SessionNotAuthenticated`.
- **Subscribe** `data: {topics: ["instrument:<id>"], snapshot: true}` (snapshot sends the
  current rate at once; market-data topics only). **Unsubscribe** `data: {topics}`.
  Other topics: `candle:<id>`, `private:demo`, `private` / `private:real` (not used yet).
- **Push** `{messages: [{topic, content, id, type}]}`; `content` is a JSON *string*. Rates
  (`Trading.Instrument.Rate`): `Ask`, `Bid`, `LastExecution`, `Date` — numbers arrive as
  quoted strings. A `Trading.Instrument.MarketStatus` type is documented as illustrative.
- Not documented: heartbeat/ping, topics per connection, connections per key, reconnect
  advice. The client pings with WebSocket control frames every 30 s and reconnects with
  backoff (1 s … 1 min).

## Account currency and FX

The trading account is **USD** (`accountCurrencyId: 1`); orders, eligibility and `credit`
("available trading balance in USD") are USD. GBP funding is converted by eToro on deposit
(outside the API and outside cactusTrade). LSE shares are quoted in GBP/GBX; their USD
exposure and the conversion cost are not described in the pages read, so cactusTrade asks the
`costs` endpoint for each candidate (spread, markup, transaction fee, tax such as UK stamp
duty) instead of modelling them itself. Open question for phase 2: GBX quote units on LSE.

Cost lines are not all in USD: the costs endpoint lists the **overnight fee** in the
instrument's currency (AUD on the ASX, GBX on the LSE) while spread, markup, transaction fee
and SDRT are USD (recordings of 2026-11-24). cactusTrade converts such a line with eToro's
own rate, the ask of the AUDUSD / GBPUSD instrument (GBX = GBPUSD ÷ 100), found by an exact
symbol match in instrument search, and refuses when that rate is missing or stale (R36).

## Never in the client (deny list, for the allowlist test)

`/api/v1/money/*` (transfers, transferable balance, cash-account transactions),
`/api/v1/balances*` (not needed: `credit` and positions come from `pnl`),
`/api/v1/sub-accounts/*` (incl. money-transfers), `/api/v2/trading/copy*`,
`/api/v1|v2/agent-portfolios*`, `/api/v1/sso/*`, `/api/v1/watchlists*`, `/api/v2/watchlists`,
`/api/v1/curated-lists`, `/api/v1/price-alerts*`, `/api/v1/notifications/*`,
`/api/v1/user-info/*`, `/api/v1/pi-data/*`, `/api/v2/portfolios/*`, `/api/v1/portfolios/*`,
`/api/v1/clubs`, `/api/v1/me`, `/api/v1/keydata/*`, `/api/v1/data/*`, the aggregate-portfolio
endpoints, and the whole Partners API (onboarding, KYC, deposits, withdrawals).


## Step 2.7 facts (verified 2026-11-24 with the demo keys)

- LSE prices (rates, candles, stop-loss rates) are in **pence (GBX)**; the costs endpoint lists LSE overnight fees in GBX.
- `GET rates` answers `{"results":[{"instrumentId","bid","ask","date","quoteType"}]}` (fields flat, not under `rate`); `date` has no zone and is UTC.
- Eligibility for BARC.L, AAPL, CBA.ASX: `real`/long/[1] and `cfd`/short/[1,2,5,10,20], `isPotential` false, `minPositionAmount` 10.
- Costs: SDRT on LSE buys; a $0.15 transaction fee on shorts. Recordings: `internal/adapters/etoro/testdata/recorded/probe-2026-11-24/`.

## Watchlists (read-only; D38, verified 2026-11-27)

`GET /api/v1/watchlists` (same path for demo and real; `x-request-id` required; quota 60 / 60 s
shared by eToro's watchlist GETs). Query: `itemsPerPageForSingle` (1–1000, default 100),
`ensureBuiltinWatchlists` (default true; cactusTrade sends false), `addRelatedAssets`. Answer:
`{status, isSucceeded, meta{…}, watchlists:[{watchlistId, name, watchlistType
(Static|Dynamic|RecentlyInvested|Default), isDefault, totalItems, items:[{itemId, itemType
(Instrument|Person), itemRank, market{symbolName, exchangeId, …}}]}], exception?}`. `itemId` of an
`Instrument` item is the eToro instrumentId. No other watchlist path is allowlisted.

## Crypto (R96, verified 2026-12-05 with the demo keys, read only: `etoro-probe` BTC, ETH, AAPL)

Recorded answers: `internal/adapters/etoro/testdata/recorded/probe-2026-12-05/` (sanitised).

| ID | Fact |
|---|---|
| CU1 | Search and instruments answer `"type":"Crypto"` for coins (BTC 100000, ETH 100001, BCH 100002; coin/fiat pairs such as BTCEUR 100109 and coin/coin pairs such as BTCXLM are also `Crypto`). All on `exchangeId` 8. A BTC search also returns ETFs, indices and shares about bitcoin (IBIT, Crypto10, ABTC…), which stay non-crypto. |
| CU2 | Eligibility offers a `long` / `real` / `[1]` config (the coin itself, x1, `isPotential: false`, `minPositionAmount` 10) and a separate `long` / `cfd` / `[2,5]` config (must never be used). |
| CU3 | Not yet seen: the position's `settlementTypeID` after a crypto buy. The existing post-fill check (anything other than Real Asset is closed at once) covers it; settled by the first demo crypto trade. |
| CU4 | No short: there is no `short` config at all for BTC or ETH. |
| CU5 | `allowOpenPosition: true` on a Saturday; `allowEntryOrders` / `allowExitOrders` are `false` (those are for orders queued while a market is shut, which cactusTrade never sends). Rates are `realtime` at the weekend. |
| CU6 | **`minStopLossPercentage: 10`** on the real x1 config (AAPL, BARC.L, CBA.ASX: 0): a crypto stop must be at least 10 % below the entry rate. `maxStopLossPercentage` 100. `unitsQuantityType: fractional`, `maxUnitsPerOrder` 41 (BTC), `minPositionExposure` 10, `tradeUnitType: units`. |
| CU7 | Costs of a $100 long: `transactionFee` 0.99 USD (≈1 %), `markup` 0, `marketSpread` 0.01 (ETH), `overnightFee` 0. The rates spread is a cent or a few cents. |
| CU8 | One-minute and one-day candles at the weekend, every minute and every day (24/7). Volume is `null` / 0. BTC moved 59 091 → 43 271 (−27 %) between 3 and 5 December on these candles. |
| CU9 | No field marks a pair. A pair's `displayName` has a "/" ("Bitcoin/Euro" BTCEUR 100109, "Bitcoin / Stellar " BTCXLM 100140) and its `overnightFee` cost is in the quote currency (EUR, XLM); a coin's has none ("Solana" SOL 100063, fee in USD). BTCEUR is open to a real x1 long, BTCXLM is not. cactusTrade accepts a coin only when the type is `Crypto`, the exchange 8, the name has no "/" and the symbol has no quote suffix. |
