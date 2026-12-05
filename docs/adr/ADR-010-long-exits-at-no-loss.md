# ADR-010: Long exits at no loss

**Status:** accepted 2026-12-05 (PLAN R92; the owner's decision D84).

**Context.** The owner asked (2026-12-05): "For the long investments only close if no money will
be lost and comply to the rules set". Every close cactusTrade made was required by a rule: the
stop-loss eToro executes, the flatten before the market closes (nothing held overnight,
`CLAUDE.md` §2.3/§7), the kill switch or a force close, and a position without a sound stop or
of a non-conforming shape. Asked which to give up, the owner chose to hold losing longs
overnight — written consent to amend the no-overnight rule for eToro longs.

**Decision.**
- The session rule (`domain.ExitsDue`) closes an eToro long — the real share at leverage 1 with
  a stop below its open rate — only when eToro's unrealised P&L is ≥ 0. Within
  FlattenBeforeClose of the close a long at a loss is kept open with its stop past the close.
- While a long's market is shut (after the close, before the open, a holiday or weekend) no
  close is sent for it.
- A long carried from an earlier session is closed (`recovered`) as soon as its P&L is ≥ 0
  while its market trades; at its flatten time the same test applies again.
- Without a portfolio read (`SessionExitsDue`) the P&L is not known: eToro longs wait for the
  next read; only an unknown session closes them.
- **Trading 212 practice accounts (D86, R94).** The same rule and lever: a buy at a loss at the
  flatten time is kept with its sell stop (GOOD_TILL_CANCEL; whether it lasts across sessions,
  T12, is verified by this practice use: a stop found gone is sold at once, as before). The P&L
  is Trading 212's position `ppl` in the account currency; a position Trading 212 does not list,
  or every position when the account cannot be read, waits for a read that knows its P&L
  (only an unknown session sells it).
- Unchanged: every short is flattened before the close; the kill switch, a force close, a
  missing or wrong-side stop, a non-conforming position and an unknown session close every long
  at once; the stop stays on every long.
- A once-a-day `position.held` event says which long is kept open and why.
- **Lever (D85, owner 2026-12-05: "Add a lever where i can either keep open or close it even if
  it means a loss").** Per eToro account (setting `exits.long_at_loss.<id>`, `hold` by default
  or `close`): `close` applies the rule before D84 — every long flattened before the close
  whatever its P&L, and closed while its market is shut. It is not a risk limit (presets and the
  limits lock never touch it); the account's owner changes it in a web session at any time
  (`PUT /api/v1/risk/long-exits`), audited and announced. Not offered on Trading 212.

- **Real money.** The option the owner chose stated "on real money", and the request was made
  on the real eToro Live Account: D84 applies to demo and real eToro accounts alike; the lever
  (D85) can switch it off per account.
- **No loss as read.** "No loss" is eToro's unrealised P&L ≥ 0 when read; a `null` P&L is
  unknown and holds the long (U12). The close is a market order, so the fill can be lower.
- A transient store error reading a held long's instrument does not close it as "no known
  session"; the pass reports it and the next pass decides. An unknown market or a calendar
  error still closes it.

**Consequences.**
- A long's loss is bounded by its stop, not by the close: a price gap at the next open can
  fill the stop below its level. A long may be held for days, using budget and a position slot
  and counting in the daily loss and drawdown figures.
- `deploy-check` reports trading while the agent runs and a long is held; stop the agent to
  upgrade (exits keep working while it is stopped).
- A demo day with a held long does not qualify for the real-mode gate (OD19, unchanged).
- Learning is not held up by a held long (when the lever holds); it learns from it once it is
  closed.
- While a long is held, these wait for it (or a Force close, at a loss): changing the account's
  keys or deleting the account, a data reset, removing its share from the watchlist. The
  "Invested" figure of a close looks back 30 days for its entry.
- Accepted: the daily-loss allowance of a new entry does not count a held long's remaining
  room to its stop (a new risk day starts from equity with the held long at its current value);
  the drawdown kill switch still measures every position.
