import { dateTime, hourMinute } from "../lib/format";
import type { ReactNode } from "react";
import { amount, platformBadge, platformLabel, type Account, type Order } from "../lib/api";
import type { Live, LiveFigures, LiveRegime, LiveSnapshot } from "../lib/live";
import type { RegimeText } from "../lib/api";
import { FixButton } from "./FixButton";
import { InfoCard } from "./InfoCard";
import { DirectionBadge } from "./DirectionBadge";
import { usePref } from "../lib/prefs";
import { ExportMenu, SideFilterButtons, isSideFilter, type SideFilter } from "./TableExport";

// The live dashboard's cards (PLAN 6.11). Every figure comes from the server's snapshot
// (GET /api/v1/live); these components only format it. The only arithmetic here is the
// width of a bar (a part of a whole, clamped to 0–100 %) and the time since the last update.

const marketName: Record<string, string> = { LSE: "London", NYSE: "New York", ASX: "Sydney", CRYPTO: "Crypto" };

const orderBadge: Record<string, string> = {
  created: "text-bg-light", sent: "text-bg-info", pending: "text-bg-info", filled: "text-bg-success",
  partially_filled: "text-bg-success", rejected: "text-bg-danger", cancelled: "text-bg-secondary",
  unknown: "text-bg-warning", abandoned: "text-bg-secondary",
};

const connectionText: Record<Live["connection"], { label: string; cls: string; title: string }> = {
  connecting: { label: "connecting", cls: "text-bg-secondary", title: "Opening the live stream" },
  live: { label: "live", cls: "text-bg-success", title: "Live: updates arrive as they happen" },
  reconnecting: { label: "reconnecting", cls: "text-bg-warning", title: "The live stream dropped; reconnecting" },
  polling: { label: "stream down · refreshing every 15 s", cls: "text-bg-warning", title: "The live stream failed 3 times: the page refreshes every 15 seconds and keeps retrying the stream. The kill switch works without it." },
  paused: { label: "paused", cls: "text-bg-secondary", title: "The tab was hidden for a minute: the stream is closed until you come back" },
  ended: { label: "ended", cls: "text-bg-danger", title: "The server closed the stream" },
};

// LiveStatus shows the stream's state and the stale badge.
export function LiveStatus({ live }: { live: Live }) {
  const c = connectionText[live.connection];
  return (
    <span className="d-inline-flex flex-wrap align-items-center gap-1" aria-live="polite">
      <span className={"badge " + c.cls} title={c.title}>{c.label}</span>
      {live.stale && <span className="badge text-bg-warning" title={"Stale: " + live.staleReason}>stale</span>}
    </span>
  );
}

// LiveEnded explains a stream the server closed for good.
export function LiveEnded({ reason }: { reason: string }) {
  if (!reason) return null;
  return (
    <div className="alert alert-warning py-2 small" role="status">
      {reason === "signed_out"
        ? "The live view ended: you were signed out. Sign in again to resume it."
        : "The live view ended: you no longer have access to this account."}
    </div>
  );
}

// LiveStats is the row of headline figures.
export function LiveStats({ snapshot }: { snapshot: LiveSnapshot | null }) {
  const f = snapshot?.figures;
  const cur = snapshot?.currency; // the account's currency (USD on eToro, R45.11)
  return (
    <div className="row g-3 mb-4">
      <Stat label="Equity" icon="bi-graph-up" value={f ? amount(f.equityCents, cur) : "—"}
        sub={snapshot?.portfolioAt ? <>as of {clock(snapshot.portfolioAt)}</> : snapshot ? "no portfolio read yet" : "waiting for the live view"} />
      <Stat label="Cash left" icon="bi-cash-coin" value={f ? amount(f.cashLeftCents, cur) : "—"}
        sub={f ? <>cash {amount(f.cashCents, cur)} · reserved {amount(f.reservedCents, cur)}</> : null} />
      <Stat label="Trading budget left" icon="bi-wallet2" value={f ? amount(f.budgetLeftCents, cur) : "—"}
        sub={f ? <>used {amount(f.budgetUsedCents, cur)} of {amount(f.budgetCents, cur)}</> : null} />
      <Stat label="Day P&L" icon="bi-calendar-day" value={f ? (f.dayKnown ? amount(f.dayPnlCents, cur) : "—") : "—"}
        valueClass={f?.dayKnown ? (f.dayPnlCents < 0 ? "text-danger" : "") : ""}
        sub={f ? (f.dayKnown ? <>since the start of the risk day ({amount(f.startOfDayCents, cur)})</> : "not known yet today") : null} />
      <ExchangeStat snapshot={snapshot} />
      <AssetStat snapshot={snapshot} />
      <HeldStat snapshot={snapshot} />
    </div>
  );
}

// ExchangeStat is the invested value per exchange (R88): what today's filled entries invested
// (since the start of the risk day) and what is in open positions now. The server sums them.
function ExchangeStat({ snapshot }: { snapshot: LiveSnapshot | null }) {
  const xs = snapshot?.exchanges ?? [];
  const cur = snapshot?.currency;
  const when = tradeDay(snapshot?.exchangesDay, snapshot?.at);
  return (
    <div className="col-12">
      <div className="card stat h-100">
        <div className="card-body">
          <div className="text-secondary small"><i className="bi me-1 bi-bank" />Invested by exchange</div>
          {!snapshot && <div className="small text-secondary">waiting for the live view</div>}
          {snapshot && xs.length === 0 && <div className="small text-secondary">No trades today and no open positions.</div>}
          {xs.length > 0 && (
            <ul className="list-unstyled mb-0 mt-1" aria-label="Invested by exchange">
              {xs.map((x) => (
                <li key={x.market || "unknown"} className="d-flex flex-wrap align-items-baseline column-gap-3 row-gap-1 py-1 border-bottom">
                  <span className="fw-semibold flex-grow-1">{x.exchange || "Exchange not known"}</span>
                  <span title="What the entries filled on the risk day invested (today's, or the latest day with trades when today has none yet)">
                    <span className="fs-5 fw-semibold">{amount(x.tradedCents, cur)}</span>
                    <span className="small text-secondary"> in {x.trades} {x.trades === 1 ? "trade" : "trades"} {when}</span>
                  </span>
                  <span className="small" title="What was paid for the open positions on this exchange">
                    <span className="text-secondary">open now </span>{amount(x.openCents, cur)}
                    <span className="text-secondary"> in {x.positions} {x.positions === 1 ? "position" : "positions"}</span>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </div>
  );
}

const assetName: Record<string, { label: string; icon: string }> = {
  share: { label: "Shares", icon: "bi-building" },
  crypto: { label: "Crypto", icon: "bi-currency-bitcoin" },
  unknown: { label: "Not known", icon: "bi-question-circle" },
};

const agentBadge: Record<string, string> = {
  running: "text-bg-success", paused: "text-bg-warning", stopped: "text-bg-secondary", killed: "text-bg-danger",
};

// AssetStat is cactusTrade's own trading split into shares and crypto (R98): each agent's
// state, the open positions it opened (invested, worth now, gain or loss) and the entries
// filled on the risk day. The server sums them; positions the account holder opened are not
// in it. Trading 212 has no crypto column.
function AssetStat({ snapshot }: { snapshot: LiveSnapshot | null }) {
  const rows = snapshot?.byAsset ?? [];
  const cur = snapshot?.currency;
  return (
    <div className="col-12">
      <div className="card stat h-100">
        <div className="card-body">
          <div className="text-secondary small"><i className="bi me-1 bi-pie-chart" />Shares vs crypto</div>
          {!snapshot && <div className="small text-secondary">waiting for the live view</div>}
          {snapshot && rows.length === 0 && <div className="small text-secondary">No split yet.</div>}
          {rows.length > 0 && (
            <div className="row g-3 mt-0" role="list" aria-label="Shares vs crypto">
              {rows.map((r) => {
                const name = assetName[r.asset] ?? { label: r.asset, icon: "bi-question-circle" };
                const gain = r.unrealisedCents;
                const when = tradeDay(r.day ?? snapshot?.exchangesDay, snapshot?.at);
                return (
                  <div key={r.asset} className={rows.length > 1 ? "col-12 col-md" : "col-12"} role="listitem" aria-label={name.label}>
                    <div className="border rounded p-2 h-100">
                      <div className="d-flex align-items-center gap-2 mb-1">
                        <span className="fw-semibold"><i className={"bi me-1 " + name.icon} />{name.label}</span>
                        {r.agentState && (
                          <span className={"badge ms-auto " + (agentBadge[r.agentState] ?? "text-bg-light")} title={name.label + " agent"}>
                            agent {r.agentState}
                          </span>
                        )}
                      </div>
                      <div className="small">
                        <span className="text-secondary">open now </span>
                        <span className="fw-semibold">{r.positions} {r.positions === 1 ? "position" : "positions"}</span>
                      </div>
                      <div className="small"><span className="text-secondary">invested </span>{amount(r.investedCents, cur)}</div>
                      <div className="small"><span className="text-secondary">worth now </span>{amount(r.valueCents, cur)}</div>
                      <div className={"small " + (gain < 0 ? "text-danger" : gain > 0 ? "text-success" : "")}>
                        <span className="text-secondary">{gain < 0 ? "loss " : "gain "}</span>{amount(gain, cur)}
                        {r.pnlUnknown > 0 && <span className="text-secondary"> ({r.pnlUnknown} not reported yet)</span>}
                      </div>
                      <div className="small mt-1">
                        <span className="fw-semibold">{amount(r.tradedCents, cur)}</span>
                        <span className="text-secondary"> in {r.trades} {r.trades === 1 ? "trade" : "trades"} {when}</span>
                      </div>
                      {r.refused > 0 && (
                        <div className="small text-danger mt-1" data-testid="asset-refused">
                          <i className="bi bi-x-octagon me-1" />
                          {refusedText(r.refused, r.trades, when)}
                          {r.refusedReason && <> It said: <q>{r.refusedReason}</q>.</>}
                          {r.refusedReason && /disallowed|not allowed/i.test(r.refusedReason) && r.asset === "crypto" && (
                            <> Your eToro account or API key does not allow crypto trading through the API; eToro support can enable it. Until then stop the crypto agent.</>
                          )}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
          <div className="small text-secondary mt-2">Only trades cactusTrade opened; your own positions are not counted.</div>
        </div>
      </div>
    </div>
  );
}

// refusedText says how many of an asset class's orders the broker refused on its day.
export function refusedText(refused: number, trades: number, when: string): string {
  if (trades === 0) {
    return (refused === 1 ? "The only order was" : `All ${refused} orders were`) + ` refused by the broker ${when}, so nothing was bought.`;
  }
  return `${refused} ${refused === 1 ? "order was" : "orders were"} refused by the broker ${when}.`;
}

function Stat({ label, icon, value, sub, valueClass = "" }: { label: string; icon: string; value: string; sub: ReactNode; valueClass?: string }) {
  return (
    <div className="col-6 col-lg-3">
      <div className="card stat h-100">
        <div className="card-body">
          <div className="text-secondary small"><i className={"bi me-1 " + icon} />{label}</div>
          <div className={"value " + valueClass}>{value}</div>
          {sub && <div className="small text-secondary">{sub}</div>}
        </div>
      </div>
    </div>
  );
}

// share is the part of a whole as a bar width (0–1).
function share(part: number, whole: number): number {
  if (!(whole > 0)) return 0;
  return Math.min(1, Math.max(0, part / whole));
}

// LimitBars shows how far the account is from every limit the risk engine applies. A
// distance at or below 0 means the risk engine refuses new entries (the server decides).
export function LimitBars({ figures, accountId, currency: cur }: { figures?: LiveFigures; accountId: string; currency?: string }) {
  return (
    <div className="card h-100"><div className="card-body">
      <h2 className="h5">Distance to the limits</h2>
      {!figures && <p className="text-secondary mb-0">Shown once a portfolio has been read.</p>}
      {figures && (
        <div className="d-flex flex-column gap-2 small">
          <Bar label="Cash left" left={figures.cashLeftCents} whole={figures.cashCents}
            text={<>{amount(figures.cashLeftCents, cur)} of {amount(figures.cashCents, cur)}</>} />
          {figures.budgetCents > 0
            ? <Bar label="Trading budget left" left={figures.budgetLeftCents} whole={figures.budgetCents}
                text={<>{amount(figures.budgetLeftCents, cur)} of {amount(figures.budgetCents, cur)}</>} />
            : (
              <div className="d-flex flex-wrap align-items-center gap-2">
                <span className="fw-semibold">Trading budget</span>
                <span className="text-secondary">No trading budget: no entries.</span>
                <FixButton what="trading_budget" accountId={accountId} />
              </div>
            )}
          {figures.dayKnown
            ? <Bar label="To the daily loss limit" left={figures.toDailyFloorCents} whole={figures.startOfDayCents - figures.dailyFloorCents}
                text={<>{amount(figures.toDailyFloorCents, cur)} <span className="text-secondary">(floor {amount(figures.dailyFloorCents, cur)})</span></>}
                note={figures.dayStopped ? "daily limit reached" : undefined} />
            : <Plain label="To the daily loss limit" text="not known yet today" />}
          <Bar label="To the drawdown kill switch" left={figures.toDrawdownFloorCents} whole={figures.highWaterMarkCents - figures.drawdownFloorCents}
            text={<>{amount(figures.toDrawdownFloorCents, cur)} <span className="text-secondary">(floor {amount(figures.drawdownFloorCents, cur)})</span></>}
            note={figures.killed ? "kill switch on" : undefined} />
          <Bar label="Position slots left" left={figures.slotsLeft} whole={figures.cap}
            text={<>{figures.slotsLeft} of {figures.cap} <span className="text-secondary">({figures.open} open or pending)</span></>} />
          <Bar label="Short exposure left" left={figures.shortLeftCents} whole={figures.shortCapCents}
            text={<>{amount(figures.shortLeftCents, cur)} of {amount(figures.shortCapCents, cur)} <span className="text-secondary">(used {amount(figures.shortUsedCents, cur)})</span></>} />
          {figures.markets.map((m) => (
            <Plain key={m.market} label={marketName[m.market] ?? m.market}
              text={m.trading && m.noEntryAt && m.flattenAt
                ? <>no entries from {clock(m.noEntryAt)} ({duration(m.toNoEntrySeconds)}) · flatten at {clock(m.flattenAt)} ({duration(m.toFlattenSeconds)})</>
                : <span className="text-secondary">not trading today</span>} />
          ))}
        </div>
      )}
    </div></div>
  );
}

function Bar({ label, left, whole, text, note }: { label: string; left: number; whole: number; text: ReactNode; note?: string }) {
  const w = share(left, whole);
  const out = left <= 0;
  const cls = out ? "bg-danger" : w < 0.25 ? "bg-warning" : "bg-success";
  return (
    <div>
      <div className="d-flex flex-wrap justify-content-between gap-2">
        <span className="fw-semibold">{label}</span>
        <span>{text}{out && <span className="badge text-bg-danger ms-1">no new entries</span>}{note && <span className="badge text-bg-warning ms-1">{note}</span>}</span>
      </div>
      <div className="progress limit-bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(w * 100)}>
        <div className={"progress-bar " + cls} style={{ width: `${(w * 100).toFixed(1)}%` }} />
      </div>
    </div>
  );
}

function Plain({ label, text }: { label: string; text: ReactNode }) {
  return (
    <div className="d-flex flex-wrap justify-content-between gap-2">
      <span className="fw-semibold">{label}</span><span>{text}</span>
    </div>
  );
}

// LivePositions lists every position of the account; only cactusTrade's own are ever closed by it.
export function LivePositions({ snapshot }: { snapshot: LiveSnapshot | null }) {
  const ps = snapshot?.positions ?? [];
  const cur = snapshot?.currency;
  return (
    <div className="card mb-4"><div className="card-body">
      <h2 className="h5">Open positions</h2>
      {!snapshot && <p className="text-secondary mb-0">Waiting for the live view.</p>}
      {snapshot && !snapshot.portfolioKnown && <p className="text-secondary mb-0">No portfolio read yet.</p>}
      {snapshot?.portfolioKnown && ps.length === 0 && <p className="text-secondary mb-0">No open positions.</p>}
      {ps.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm align-middle mb-0">
            <thead><tr>
              <th>Share</th><th>Opened by</th><th>Direction</th><th>Opened</th><th className="text-end">Rate</th><th className="text-end">Units</th>
              <th className="text-end">Invested</th><th className="text-end">P&amp;L</th><th className="text-end">Stop</th><th className="text-end">Target</th><th>Closed at</th>
            </tr></thead>
            <tbody>
              {ps.map((p) => (
                <tr key={p.positionId}>
                  <td className="fw-semibold" title={`position ${p.positionId}`}>
                    {p.symbol || p.instrumentId}
                    {p.asset === "crypto" && <span className="badge text-bg-warning ms-1" title="a crypto coin (the coin itself, long, leverage 1)">crypto</span>}
                  </td>
                  <td>{p.ours
                    ? <span className="badge text-bg-success">cactusTrade</span>
                    : <span className="badge text-bg-secondary" title="cactusTrade leaves this position alone">not opened by cactusTrade</span>}</td>
                  <td>
                    <span className={"badge " + (p.long ? "text-bg-success" : "text-bg-danger")}>{p.long ? "long" : "short"}</span>
                    {!p.realAsset && <span className="badge text-bg-light ms-1" title="a CFD, not the share itself">CFD</span>}
                    {p.leverage !== 1 && <span className="badge text-bg-warning ms-1" title="leverage">x{p.leverage}</span>}
                  </td>
                  <td className="small text-nowrap">{new Date(p.openedAt).toLocaleString()}</td>
                  <td className="text-end">{p.openRate}</td>
                  <td className="text-end">{p.units}</td>
                  <td className="text-end">{amount(p.amountCents, cur)}</td>
                  <td className={"text-end " + (p.unrealisedPnlCents < 0 ? "text-danger" : "")}>{amount(p.unrealisedPnlCents, cur)}</td>
                  <td className="text-end">{p.stopLossRate ?? "—"}</td>
                  <td className="text-end">{p.takeProfitRate ?? "—"}</td>
                  <td className="small">{p.flattenAt ? clock(p.flattenAt) : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="small text-secondary mt-3 mb-0">
        Every position in the account. cactusTrade closes only the ones it opened; the others are left alone. A short is
        closed before the market closes; a long too when it is at no loss, else it is kept open with its stop past the close
        and closed once it is back to no loss while its market trades (D84; Risk limits can set "close it anyway"). The kill
        switch closes every one.
      </p>
    </div></div>
  );
}

// OrderFeed is the orders and fills table (the events are in the activity log, R26): each row
// shows its direction (long or short) and whether it is a coin; the table can show long,
// short or crypto orders only (R113), and identical requests in a row (e.g. a cancel repeated
// every minute) are folded into one row. Export turns the rows shown into a file.
export function OrderFeed({ orders, account, currency, figures }: { orders: Order[]; account?: Account; currency?: string; figures?: LiveFigures }) {
  const cur = currency ?? account?.currency;
  const [only, setOnly] = usePref<SideFilter>("dashboard.orders.side", "", isSideFilter); // R50
  const counts: Record<SideFilter, number> = {
    "": orders.length,
    long: orders.filter((o) => orderShows(o, "long")).length,
    short: orders.filter((o) => orderShows(o, "short")).length,
    crypto: orders.filter((o) => orderShows(o, "crypto")).length,
  };
  const lines = foldRepeats(orders.filter((o) => orderShows(o, only)));
  const when = (o: Order, times: number, since: string) =>
    times > 1 ? `${dateTime(since)}–${sameDay(since, o.updatedAt) ? hourMinute(o.updatedAt) : dateTime(o.updatedAt)}` : dateTime(o.updatedAt);
  const exportRows = () => lines.map(({ order: o, times, since }) => [
    when(o, times, since), account?.name ?? "", platformLabel[o.platform] ?? o.platform, o.direction, o.asset ?? "share",
    o.exchange, o.kindLabel, o.quantity ?? "", o.stateLabel, times > 1 ? String(times) : "1",
    o.investedCents !== undefined ? amount(o.investedCents, cur) : "",
    o.kind === "open" ? amount(o.amountCents, cur) : "", o.requestId,
  ]);
  return (
    <div className="card h-100"><div className="card-body">
      <div className="d-flex flex-wrap align-items-center gap-2 mb-2">
        <h2 className="h5 mb-0 flex-grow-1">Orders and fills</h2>
        {account && <AccountTag account={account} />}
        {orders.length > 0 && <SideFilterButtons value={only} onChange={setOnly} counts={counts} label="Show orders by direction" />}
        <ExportMenu title="Orders and fills" columns={ORDER_COLUMNS} rows={exportRows} disabled={lines.length === 0} />
      </div>
      <Invested figures={figures} cur={cur} />
      {orders.length === 0 && <p className="text-secondary mb-0">No orders yet.</p>}
      {orders.length > 0 && lines.length === 0 && <p className="text-secondary mb-0">No {only} orders.</p>}
      {lines.length > 0 && (
        <div className="table-responsive feed-table">
          <table className="table table-sm table-hover align-middle small mb-0" aria-label="Orders feed">
            <thead>
              <tr>
                <th scope="col">Time</th>{account && <th scope="col">Account</th>}<th scope="col">Side</th><th scope="col">Exchange</th><th scope="col">Order</th>
                <th scope="col">State</th><th scope="col" className="text-end">Money</th>
              </tr>
            </thead>
            <tbody>
              {lines.map(({ order: o, times, since }) => (
                <tr key={o.requestId}>
                  <td className="text-secondary text-nowrap">{when(o, times, since)}</td>
                  {account && <td className="text-nowrap"><AccountTag account={account} small /></td>}
                  <td className="text-nowrap">
                    <DirectionBadge direction={o.direction} />
                    {o.asset === "crypto" && <span className="badge text-bg-warning ms-1" title="a crypto order (R96)">crypto</span>}
                  </td>
                  <td>
                    {o.exchange && <span className="badge text-bg-light border" title={`Exchange: ${o.exchange}`}>{o.exchange}</span>}
                    {o.platform === "trading212" && <span className={"badge ms-1 " + platformBadge.trading212}>{platformLabel.trading212}</span>}
                  </td>
                  <td>
                    <span className="fw-semibold">{o.kindLabel}</span>
                    {o.quantity && <span className="ms-1" title="Share quantity">{o.quantity} {o.quantity === "1" ? "share" : "shares"}</span>}
                  </td>
                  <td className="text-nowrap">
                    <span className={"badge " + (orderBadge[o.state] ?? "text-bg-secondary")}>{o.stateLabel}</span>
                    {times > 1 && <span className="badge text-bg-light ms-1" title={`${times} identical requests in a row`}>×{times}</span>}
                  </td>
                  <td className="text-end text-nowrap"><OrderValue order={o} cur={cur} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div></div>
  );
}

const ORDER_COLUMNS = ["Time", "Account", "Platform", "Side", "Asset", "Exchange", "Order", "Quantity", "State", "Times", "Invested", "Ordered", "Request id"];

// orderShows: the order passes the filter (crypto = a coin; long and short = the direction).
export function orderShows(o: Order, f: SideFilter): boolean {
  if (f === "") return true;
  if (f === "crypto") return o.asset === "crypto";
  return o.direction === f;
}

// HeldStat lists the trades held past a close (D84: a long at a loss is kept with its stop
// until it is back to no loss): what was invested, what it is worth now, the loss (or gain)
// and how long it has been open. The server says which are held; the only arithmetic here is
// invested + P&L and the time since it opened.
function HeldStat({ snapshot }: { snapshot: LiveSnapshot | null }) {
  const held = (snapshot?.positions ?? []).filter((p) => p.held);
  const cur = snapshot?.currency;
  const at = snapshot?.at;
  const invested = held.reduce((n, p) => n + p.amountCents, 0);
  const pnl = held.reduce((n, p) => n + p.unrealisedPnlCents, 0);
  const pnlClass = (v: number) => (v < 0 ? "text-danger" : "text-success");
  return (
    <div className="col-12">
      <div className="card stat h-100">
        <div className="card-body">
          <div className="text-secondary small"><i className="bi me-1 bi-hourglass-split" />Held past the close</div>
          {!snapshot && <div className="small text-secondary">waiting for the live view</div>}
          {snapshot && !snapshot.portfolioKnown && <div className="small text-secondary">No portfolio read yet.</div>}
          {snapshot?.portfolioKnown && held.length === 0 && <div className="small text-secondary">No trades are held: nothing was kept open past a close.</div>}
          {held.length > 0 && (
            <>
              <div className="d-flex flex-wrap align-items-baseline column-gap-3 row-gap-1 mt-1 mb-2" aria-label="Held totals">
                <span><span className="text-secondary small">Invested </span><span className="fw-semibold">{amount(invested, cur)}</span></span>
                <span><span className="text-secondary small">Now worth </span><span className="fw-semibold">{amount(invested + pnl, cur)}</span></span>
                <span><span className="text-secondary small">{pnl < 0 ? "Loss " : "Gain "}</span><span className={"fs-5 fw-semibold " + pnlClass(pnl)}>{amount(pnl, cur)}</span></span>
              </div>
              <ul className="list-unstyled mb-0" aria-label="Trades held">
                {held.map((p) => (
                  <li key={p.positionId} className="d-flex flex-wrap align-items-baseline column-gap-3 row-gap-1 py-1 border-top">
                    <span className="fw-semibold" title={`position ${p.positionId}`}>{p.symbol || p.instrumentId}</span>
                    <span className="small text-secondary">{marketName[p.market] ?? p.market}</span>
                    <span className="small"><span className="text-secondary">invested </span>{amount(p.amountCents, cur)}</span>
                    <span className="small"><span className="text-secondary">now </span>{amount(p.amountCents + p.unrealisedPnlCents, cur)}</span>
                    <span className={"small fw-semibold " + pnlClass(p.unrealisedPnlCents)}>
                      {p.unrealisedPnlCents < 0 ? "loss " : "gain "}{amount(p.unrealisedPnlCents, cur)}
                    </span>
                    <span className="small ms-auto" title={`opened ${new Date(p.openedAt).toLocaleString()}`}>
                      <span className="text-secondary">held for </span>{at ? heldFor(p.openedAt, at) : "—"}
                    </span>
                  </li>
                ))}
              </ul>
              <div className="small text-secondary mt-2">
                Each keeps its stop-loss and is closed once it is back to break-even while its market trades (or set "close it anyway"
                under Risk limits).
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

// heldFor words how long a position has been open at at, e.g. "2 d 4 h", "5 h 12 min", "35 min".
export function heldFor(openedAt: string, at: string): string {
  const mins = Math.max(0, Math.floor((new Date(at).getTime() - new Date(openedAt).getTime()) / 60_000));
  const d = Math.floor(mins / 1440), h = Math.floor((mins % 1440) / 60), m = mins % 60;
  if (d > 0) return `${d} d ${h} h`;
  if (h > 0) return `${h} h ${String(m).padStart(2, "0")} min`;
  return `${m} min`;
}

// tradeDay words the risk day the exchange figures count: "today", else e.g. "on Fri 4 Dec".
export function tradeDay(day: string | undefined, at: string | undefined): string {
  if (!day || !at) return "today";
  const d = new Date(day + "T12:00:00Z");
  const today = new Date(new Date(at).getTime() + 2 * 3600_000).toISOString().slice(0, 10); // the risk day starts 22:00 UTC
  if (day === today) return "today";
  return "on " + d.toLocaleDateString([], { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" });
}

// OrderValue is the money an order line concerns (R88): "invested" when the server knows what
// was invested (a filled entry, or the entry of a close, sell or sell stop), else for an entry
// the amount ordered.
function OrderValue({ order: o, cur }: { order: Order; cur?: string }) {
  if (o.investedCents !== undefined) {
    return (
      <span className="order-value" title={o.kind === "open" ? "Invested by this entry" : "Invested by the entry of this position"}>
        <span className="text-secondary">Invested </span><span className="fw-bold fs-6">{amount(o.investedCents, cur)}</span>
      </span>
    );
  }
  if (o.kind !== "open") return null;
  return (
    <span className="order-value" title="The amount ordered; nothing invested">
      <span className="text-secondary">Ordered </span><span className="fw-semibold">{amount(o.amountCents, cur)}</span>
      <span className="text-secondary"> · not invested</span>
    </span>
  );
}

// Invested is how much the account has in open positions and in orders not filled yet (the
// server's figures; budget used = the two together).
function Invested({ figures: f, cur }: { figures?: LiveFigures; cur?: string }) {
  if (!f) return null;
  const n = f.positions;
  return (
    <div className="d-flex flex-wrap align-items-baseline column-gap-3 row-gap-1 small mb-2 pb-2 border-bottom" role="group" aria-label="Invested">
      <span>
        <span className="text-secondary">Invested </span>
        <span className="fw-semibold fs-6">{amount(f.investedCents, cur)}</span>
        <span className="text-secondary"> in {n} open {n === 1 ? "position" : "positions"}</span>
        {n > 0 && (
          <span className={f.investedPnlCents < 0 ? "text-danger" : "text-success"} title="Unrealised P&L of the open positions">
            {" "}({f.investedPnlCents >= 0 ? "+" : ""}{amount(f.investedPnlCents, cur)})
          </span>
        )}
      </span>
      <span title="Committed to orders not filled yet: pending opens and the cash cactusTrade holds for its own orders">
        <span className="text-secondary">In orders </span>{amount(f.inOrdersCents, cur)}
      </span>
      {f.budgetCents > 0 && (
        <span className="text-secondary">budget used {amount(f.budgetUsedCents, cur)} of {amount(f.budgetCents, cur)}</span>
      )}
    </div>
  );
}

// AccountTag names the trading platform and the account the orders are on (R47).
function AccountTag({ account: a, small }: { account: Account; small?: boolean }) {
  return (
    <span className={"d-inline-flex align-items-center gap-1" + (small ? "" : " small")} aria-label={`${platformLabel[a.platform]} account ${a.name}`}>
      <span className={"badge " + platformBadge[a.platform]}>{platformLabel[a.platform]}</span>
      <span className={small ? "text-secondary" : "fw-semibold"}>{a.name}</span>
      {a.mode === "real" ? <span className="badge text-bg-danger">REAL</span> : !small && <span className="badge text-bg-info">demo</span>}
    </span>
  );
}

const sameDay = (a: string, b: string) => new Date(a).toDateString() === new Date(b).toDateString();

// foldRepeats folds identical requests that follow each other (same wording and state) into one
// line with how many there were and the time of the oldest one.
function foldRepeats(orders: Order[]): { order: Order; times: number; since: string }[] {
  const out: { order: Order; times: number; since: string }[] = [];
  for (const o of orders) {
    const last = out[out.length - 1];
    if (last && last.order.kind !== "open" && last.order.kindLabel === o.kindLabel && last.order.stateLabel === o.stateLabel) {
      last.times++;
      last.since = o.updatedAt;
    } else out.push({ order: o, times: 1, since: o.updatedAt });
  }
  return out;
}

// The market moods' icons and bar colours (presentation only; the words come from the server).
export const moodIcon: Record<string, string> = {
  trending: "bi-graph-up-arrow", choppy: "bi-arrow-left-right", high_volatility: "bi-lightning-charge",
};
export const moodBar: Record<string, string> = { trending: "t", choppy: "c", high_volatility: "h" };
export const stanceBadge: Record<string, string> = {
  trend: "text-bg-success", reversion: "text-bg-success", both: "text-bg-success",
  stay_out: "text-bg-danger", wait: "text-bg-secondary", unknown: "text-bg-light",
};

// RegimeList ("Market mood", R28) shows each watchlist share's latest market mood in plain
// words, the chances of each mood as one stacked bar, when it was read, and what the agent
// may do in it at the account's current thresholds. The server provides every word.
export function RegimeList({ regimes, legend }: { regimes: LiveRegime[]; legend: RegimeText[] }) {
  const label = (r: string) => legend.find((x) => x.regime === r)?.label ?? r.replace("_", " ");
  const chances = (p: Record<string, number>) => legend.map((x) => `${x.label.toLowerCase()} ${pct(p[x.regime])}`).join(", ");
  return (
    <>
      <div className="card mb-3"><div className="card-body">
        <h2 className="h5">Market mood</h2>
        {legend.length > 0 && (
          <ul className="list-unstyled small d-flex flex-wrap gap-3 mb-2" aria-label="Market mood legend">
            {legend.map((x) => (
              <li key={x.regime} className="d-flex align-items-center gap-1" title={`${x.label}: ${x.description} (${x.agentMayDo})`}>
                <span className={"mood-swatch " + (moodBar[x.regime] ?? "")} aria-hidden="true" />
                <i className={"bi " + (moodIcon[x.regime] ?? "bi-question-circle")} aria-hidden="true" />
                <span><strong>{x.label}</strong> — {x.description} ({x.agentMayDo})</span>
              </li>
            ))}
          </ul>
        )}
        {regimes.length === 0 && <p className="text-secondary mb-0">No shares on the watchlist.</p>}
        {regimes.length > 0 && (
          <div className="table-responsive">
            <table className="table table-sm align-middle mb-0">
              <thead><tr><th>Share</th><th>Market mood</th><th>Chances</th><th>What the agent may do</th></tr></thead>
              <tbody>
                {regimes.map((r) => {
                  const p = r.probabilities ?? {};
                  const mood = r.mood?.label ?? (r.regime ? label(r.regime) : "");
                  return (
                    <tr key={r.instrumentId}>
                      <td className="fw-semibold">{r.symbol || r.instrumentId}</td>
                      <td>
                        {r.known ? (
                          <>
                            <i className={"bi me-1 " + (moodIcon[r.regime ?? ""] ?? "bi-question-circle")} aria-hidden="true" />
                            <span className="fw-semibold">{mood}</span>
                            {r.mood?.description && <span className="text-secondary small"> — {r.mood.description}</span>}
                            {r.at && <div className="text-secondary small">updated {clock(r.at)}</div>}
                          </>
                        ) : <span className="text-secondary">not reviewed yet</span>}
                      </td>
                      <td>
                        {r.known && (
                          <div className="probbar" role="img" aria-label={`Chances: ${chances(p)}`} title={chances(p)}>
                            {legend.map((x) => (
                              <div key={x.regime} className={moodBar[x.regime] ?? ""} style={{ width: pct(p[x.regime]) }} />
                            ))}
                          </div>
                        )}
                      </td>
                      <td className="small">
                        {r.mayDo && <span className={"badge me-1 " + (stanceBadge[r.stance ?? "unknown"] ?? "text-bg-light")}>{r.stance === "stay_out" ? "out" : r.stance === "wait" ? "wait" : r.stance === "unknown" ? "—" : "may act"}</span>}
                        {r.mayDo}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div></div>
      <InfoCard id="market-mood" title="What is the market mood?">
        <p className="small mb-0">
          cactusTrade's model reads each share's recent price moves and estimates how likely each mood is: trending (moving
          steadily one way), choppy (going sideways) or volatile (big swings). The agent only looks for an entry when one mood is
          clear enough for its aggressiveness, and stays out when swings are big; every entry still passes the risk limits.
        </p>
      </InfoCard>
    </>
  );
}

function pct(v: number | undefined): string {
  return v === undefined ? "0%" : `${Math.round(v * 100)}%`;
}

// clock formats a time as the user's hours and minutes.
function clock(iso: string): string {
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

// duration formats seconds as "in 1 h 05 min" ("passed" at 0).
export function duration(seconds: number): string {
  if (seconds <= 0) return "passed";
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  return h > 0 ? `in ${h} h ${String(m).padStart(2, "0")} min` : `in ${Math.max(m, 1)} min`;
}
