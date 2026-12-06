import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type AgentCard } from "../lib/api";
import { durationText } from "./StateSince";
import { AllAgents } from "./AllAgents";

const POLL_MS = 20_000;
// Rounds run every 5 minutes; a running agent without one for this long is not trading.
const ROUND_STALE_MS = 12 * 60_000;

export type Light = "trading" | "waiting" | "stopped" | "kill";

export interface AgentLight { light: Light; why: string }

// agentLight says what one account's agent is doing now (R56), from the server's card: the
// state, the kill switch and the latest round. Display only: the server decides everything.
// now and fetchedAt are browser times; a round's age comes from the server's clock (ageSeconds)
// plus the time since the cards were fetched, so a wrong browser clock does not matter.
export function agentLight(c: AgentCard, now: number, fetchedAt = now): AgentLight {
  if (c.killed) return { light: "kill", why: "the kill switch is on: no new orders. " + (c.killReason ?? "No reason was recorded.") };
  if (c.state !== "running") return { light: "stopped", why: c.state === "paused" ? "paused" : "stopped" };
  const r = c.lastRound;
  if (!r) return { light: "waiting", why: "running; no round yet since the server started (one every 5 minutes)" };
  const age = r.ageSeconds * 1000 + Math.max(0, now - fetchedAt);
  if (age > ROUND_STALE_MS) return { light: "waiting", why: `running, but no round for ${durationText(age)}` };
  if (r.skipped) return { light: "waiting", why: `running, but the latest round was skipped: ${r.skipped}` };
  if (r.errors > 0) return { light: "waiting", why: `running, but the latest round had ${r.errors} error${r.errors === 1 ? "" : "s"}: see the Dashboard's agent activity` };
  if (r.inSession === 0) {
    return { light: "waiting", why: r.checked > 0 ? "running; the markets of its shares are closed" : "running; nothing to check" };
  }
  return { light: "trading", why: `checking ${r.inSession} share${r.inSession === 1 ? "" : "s"} in session every 5 minutes` };
}

const RANK: Record<Light, number> = { kill: 3, trading: 2, waiting: 1, stopped: 0 };

// overallLight is the header's light over every account: a kill switch first, then trading,
// then waiting; stopped when no agent runs.
export function overallLight(cards: AgentCard[], now: number, fetchedAt = now): { light: Light; count: number } {
  let best: Light = "stopped";
  let count = 0;
  for (const c of cards) {
    const l = agentLight(c, now, fetchedAt).light;
    if (RANK[l] > RANK[best]) { best = l; count = 0; }
    if (l === best) count++;
  }
  return { light: best, count: best === "stopped" ? 0 : count };
}

const LABEL: Record<Light, string> = { trading: "Trading", waiting: "Waiting", stopped: "Not trading", kill: "Kill switch on" };
const ICON: Record<Light, string> = { trading: "bi-activity", waiting: "bi-hourglass-split", stopped: "bi-pause-circle", kill: "bi-sign-stop" };

// TradingLight is the header's answer to "is cactusTrade trading right now?" (D49): a light
// over every account the user can see, and a panel with each agent's state, latest round,
// latest order and open positions. Read-only: it starts, stops or places nothing.
export function TradingLight() {
  const [cards, setCards] = useState<AgentCard[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [fetchedAt, setFetchedAt] = useState(() => Date.now());
  const load = useCallback(() => {
    api.agents().then((cs) => { setCards(cs); setFailed(false); setFetchedAt(Date.now()); }).catch(() => setFailed(true)).finally(() => setNow(Date.now()));
  }, []);
  useEffect(() => {
    load();
    const t = window.setInterval(() => { if (!document.hidden) load(); }, POLL_MS);
    // back from a hidden tab: read again at once rather than show what was true then
    const back = () => { if (!document.hidden) { setCards(null); load(); } };
    document.addEventListener("visibilitychange", back);
    return () => { window.clearInterval(t); document.removeEventListener("visibilitychange", back); };
  }, [load]);
  if (cards === null && !failed) return null;
  if (cards !== null && cards.length === 0) return null;
  const { light, count } = overallLight(cards ?? [], now, fetchedAt);
  const label = failed ? "Status unknown" : LABEL[light] + (count > 1 ? ` · ${count}` : "");
  return (
    <>
      <button type="button" className={"btn btn-sm trading-light " + (failed ? "unknown" : light)} onClick={() => { setOpen(!open); if (!open) load(); }}
        aria-expanded={open} title="Is cactusTrade trading right now? Click for each account.">
        <span className="dot" aria-hidden="true" />
        <i className={"bi " + (failed ? "bi-question-circle" : ICON[light]) + " me-1"} aria-hidden="true" />{label}
      </button>
      {open && (
        <aside className="events-panel" aria-label="Trading now">
          <div className="d-flex align-items-center justify-content-between p-3 border-bottom">
            <h5 className="mb-0"><i className="bi bi-activity me-2" />Trading now</h5>
            <button className="btn-close" onClick={() => setOpen(false)} aria-label="Close" />
          </div>
          {cards && cards.length > 0 && <AllAgents cards={cards} onDone={load} />}
          <div className="list">
            {failed && <p className="text-danger p-2 mb-0">The agents' state could not be read just now; trying again every 20 seconds.</p>}
            {(cards ?? []).map((c) => <AgentRow key={c.account.id} c={c} now={now} fetchedAt={fetchedAt} />)}
            <p className="small text-secondary p-2 mb-0">
              <strong>Trading</strong> means an agent is running and its latest round, in the last few minutes, looked at shares
              whose market is open. Each round reviews every share on the watchlist and places an order only when every check
              passes, so many rounds place none. Rounds are not kept: after a server restart the first one comes within 5 minutes.
              Start, pause and stop the agent on the <Link to="/" onClick={() => setOpen(false)}>Dashboard</Link> or{" "}
              <Link to="/risk" onClick={() => setOpen(false)}>Risk limits</Link>.
            </p>
          </div>
        </aside>
      )}
    </>
  );
}

function ago(iso: string, now: number) {
  return `${durationText(now - new Date(iso).getTime())} ago`;
}

function AgentRow({ c, now, fetchedAt }: { c: AgentCard; now: number; fetchedAt: number }) {
  const { light, why } = agentLight(c, now, fetchedAt);
  const r = c.lastRound;
  return (
    <div className={"ev trading-row " + light}>
      <div className="d-flex align-items-center gap-2">
        <span className={"trading-light-dot " + light} aria-hidden="true" />
        <span className="fw-semibold me-auto">{c.account.name}</span>
        <span className={"badge " + (c.account.mode === "real" ? "text-bg-danger" : "text-bg-info")}>{c.account.mode === "real" ? "real" : "demo"}</span>
        <span className="small fw-semibold">{LABEL[light]}</span>
      </div>
      <div className="small">{why}</div>
      {c.killed && c.killDetail && <div className="small mt-1" data-testid="kill-detail">{c.killDetail}</div>}
      <dl className="small mb-0 mt-1 trading-facts">
        <dt>Agent</dt>
        <dd>{c.state}{c.stateSince ? ` for ${durationText(now - new Date(c.stateSince).getTime())}` : ""}</dd>
        <dt>Latest round</dt>
        <dd>{r ? <>{durationText(r.ageSeconds * 1000 + Math.max(0, now - fetchedAt))} ago: {r.skipped ? <>skipped ({r.skipped})</> : <>looked at {r.checked} share{r.checked === 1 ? "" : "s"}, {r.inSession} in session, {r.entries} order{r.entries === 1 ? "" : "s"} placed{r.errors > 0 ? `, ${r.errors} error${r.errors === 1 ? "" : "s"}` : ""}</>}</> : "none since the server started"}</dd>
        <dt>Latest order</dt>
        <dd>{c.lastOrderAt ? <><span title={new Date(c.lastOrderAt).toLocaleString()}>{ago(c.lastOrderAt, now)}</span> · <Link to="/orders">Orders</Link></> : "none yet"}</dd>
        <dt>Now</dt>
        <dd>{c.openPositions} open position{c.openPositions === 1 ? "" : "s"}, {c.pendingOrders} order{c.pendingOrders === 1 ? "" : "s"} waiting</dd>
      </dl>
    </div>
  );
}
