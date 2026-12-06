# ADR-011: Crypto on eToro

**Status:** accepted 2026-12-05 (PLAN R96; the owner's decisions D87–D94). Built on demo
accounts. Amended 2026-12-06 by D98 ("enable crypto trading on real money"; PLAN R97
96.19a–b): real accounts may trade crypto without waiting for the demo crypto run (96.18), under
every real-money condition.

**Context.** The owner asked (2026-12-05): "before you code anything, plan how crypro can be
added to trade". Until then cactusTrade traded shares only (`CLAUDE.md` §2.3, `domain.IsShare`).
A read-only probe with the demo keys (`docs/etoro-api.md` § Crypto) settled what the eToro docs
do not say:

- CU1 coins are `"type": "Crypto"` on exchange 8 (BTC 100000, ETH 100001); coin/fiat and
  coin/coin pairs (BTCEUR, BTCXLM) are `Crypto` too.
- CU2 eligibility offers a `long` / `real` / x1 config (the coin itself) and a separate
  `long` / `cfd` / x2, x5 config.
- CU3 the position's settlement type after a crypto buy: not yet seen (open until the demo run;
  the existing post-fill check closes anything that is not a real asset).
- CU4 no `short` config at all.
- CU5 open at the weekend.
- CU6 `minStopLossPercentage` 10 on the real x1 config (shares: 0), maximum 100; fractional
  units.
- CU7 a `transactionFee` of about 1 % on a $100 open, no markup, no overnight fee.
- CU8 candles every minute and every day, 24/7; BTC fell 27 % between 3 and 5 December.
- CU9 no field marks a pair; a pair's display name has a "/" ("Bitcoin/Euro").

No new eToro path is needed: a coin is bought through the same v2 order endpoint, and the same
eligibility, costs, portfolio, close and SL/TP endpoints apply. Trading 212's public API offers
no crypto.

**Decision.**
- **Demo first, long only (D87;** DC1 "demo first", DC2 "long only"**).** A crypto trade is the
  long shape: `buy` + `real` + leverage 1, the coin itself. Never a CFD, never short; eToro's
  long cfd x2/x5 config is never chosen. `NewOrder` and the adapter's `openBody` refuse a
  crypto short before any request. Only coins are traded (`IsCryptoCoin`: type Crypto, exchange
  8, no "/" in the name, no quote-currency suffix; when unsure, refused), never a pair.
- **Crypto session 01:00–22:00 UTC, every day (D88;** "(a) 01:00-22:00 UTC weekends and
  weekdays"**).** A `CRYPTO` market with its own every-day calendar table; entries only inside it,
  flattened at 21:50 UTC like a share session, so the risk day (from 22:00 UTC), the flatten,
  learning after the close and the reports keep their shape.
- **Exits like shares (D89;** "same as shares"**).** The no-loss rule for longs (D84, ADR-010) and
  its lever (D85) apply to crypto longs; the stop is always on.
- **Stops from volatility (D90).** Every crypto entry carries a stop of
  max(1.5 × daily ATR(14), eToro's minimum + 0.5 %), so at least eToro's
  `minStopLossPercentage` below the entry (10 % today), and within its maximum; a stop that
  would be more than 25 % below the entry is refused (no entry), never narrowed. The amount is cut
  so the loss to the stop stays within the per-trade risk × min(trading budget, equity).
  `AssessEntry` refuses a stop outside eToro's bounds for every instrument, share or coin; a
  coin whose bounds were not read is refused.
- **A crypto watchlist (D91).** Its own table (`crypto_watchlist`) per account, with search and
  Ask limited to coins; no share code path can see a coin.
- **A crypto lever (D92;** "1. there must be at least one coin in the watch list and 2. the lever
  to trade with crypto must be switched on"**).** Per account, off by default; crypto is traded
  only with the lever on AND at least one coin on the crypto watchlist.
- **A crypto cap per account (D93;** "A % I set per account"**).** All crypto (open + pending) ≤
  the cap × the trading budget; part of the risk limits (presets, the limits lock); 0 = no
  crypto (the default); at most 100 % on demo and 20 % on real.
- **Its own agent (D94;** "make sure that the crypto trading has it's own agent this will allow
  me to stop/kill the crypto agent if needed"**).** One agent record per account with a kind
  (`domain.AgentKind`: `shares`, `crypto`); the crypto agent is started, paused, stopped and
  killed on its own. One tick per account under the same entry lock runs the share pass, then
  the crypto pass, so two agents never pass the cash and budget check against the same cash
  (§2.2, §2.4). The crypto kill cancels crypto open orders and closes crypto positions only, by
  the asset class stored with each; an admin resets it with `RESET CRYPTO <name>`. The
  account's kill switch and the drawdown trip stop both agents. Full autonomy never starts the
  crypto agent.
- **Asset class stored before the send.** `orders.asset_class` and `agent_positions.asset_class`
  are written with the order row; reconciliation classifies adopted positions from their
  instrument, and an unknown or disagreeing class fails the reconciliation (no new orders;
  exits still work).
- **Store.** Migrations 00033–00040 in both dialects, one statement each: the two asset class
  columns, four instrument stop-bound columns, a re-check of every cached eligibility, and
  `crypto_watchlist`.
- **Real money (D98, 2026-12-05; built 2026-12-06 as 96.19a–b).** The owner's written consent
  "enable crypto trading on real money" lifted the crypto-only refusals (start, tick, the card's
  controls and missing list) without the demo crypto run (96.18). Every real-money condition
  still applies to a crypto entry, each with a test that no Open is sent without it: the account
  in `RealConsentFor`; the armed gate (typed phrase) in force; `CACTUSTRADE_REAL_TRADING=on`;
  the **crypto agent itself** started by a person in this process (96.19a: the "started by a
  person" mark is kept per agent kind, so the share agent's start never lets a crypto entry
  through; a kill, a disarm, a crypto kill, a stop, a data reset and a restart clear the marks
  they concern); a fresh entry permit per entry, taken for the crypto agent; the crypto lever on
  and at least one coin (D92); 0 < crypto cap ≤ 20 % (the real ceiling, D93); eToro only, never
  Trading 212; the long shape only (buy, real, x1) with the stop rules. CU3 (the position's
  settlementTypeID after a crypto buy) and CU10 (the fee on a close) are accepted as unverified
  risks: a crypto fill that is not the coin itself fails `Conforms`, is closed at once with an
  exit permit and blocks the coin (fail closed). Claude never places a real order.
- **Trading 212:** no crypto (refused everywhere; the crypto cap must be 0 there).

**Consequences.**
- Costs: about 1 % each way. The cost gate counts the transaction fee twice (open and close)
  until CU10 (the fee on a close) is seen; with small amounts it may refuse most entries.
- The 10 % minimum stop and the per-trade risk make crypto positions small next to the budget.
- Coins trade at the weekend and through the night: a long held at a loss (D84) can gap far
  past its stop; the stop sells at market, so the fill can be well below the stop rate.
- Learning is off for crypto: no track record or knowledge context is used for coins, and a
  closed crypto trade is not folded into the share records. The regime model was fitted on
  share sessions.
- The reviewer is told the instrument is crypto; it still only shrinks or rejects.
- A running crypto agent holds back an upgrade (`deploy-check`) while the crypto session is
  open or it holds a crypto position.
- CU3 (the settlement type of a filled crypto buy) and CU10 (the fee on a close) stay open
  until the owner's demo run (96.18).
