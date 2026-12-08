import { useCallback, useEffect, useState } from "react";
import { api, type LiveRegime, type PlaybookPlan, type RegimeText, type WatchlistStrategies } from "../lib/api";
import { moodBar, moodIcon, stanceBadge } from "./LiveCards";
import { ProblemAlert } from "./ProblemAlert";

// StrategyCard shows, for every share on the watchlist, the trading strategy the agent uses on
// it (R108; owner, 2026-12-08: "show the trading strategy for each of the stock items in the
// watch list"): the hidden Markov regime model's latest mood and chances, what the agent may
// do now and each playbook's rule with this account's numbers. Display only: the server
// writes every sentence and decides nothing here.
export function StrategyCard() {
  const [data, setData] = useState<WatchlistStrategies | null>(null);
  const [error, setError] = useState<unknown>(null);
  const load = useCallback(() => { api.watchlistStrategies().then((d) => { setData(d); setError(null); }).catch(setError); }, []);
  useEffect(() => {
    load();
    const t = window.setInterval(() => { if (!document.hidden) load(); }, 60_000);
    return () => window.clearInterval(t);
  }, [load]);
  return (
    <div className="card mb-3"><div className="card-body">
      <h2 className="h5"><i className="bi bi-diagram-3 me-1" />Trading strategy per share</h2>
      <ProblemAlert error={error} className="py-2 small" />
      {data && (
        <>
          <p className="small text-secondary mb-2">
            A hidden Markov model reads each share's recent price bars and gives the chances that its market is trending,
            choppy or volatile. A playbook may act only when its mood has at least {pct(data.entryProbability)} and the
            chance of high volatility is below {pct(data.highVolatilityStop)}; it then still needs its price rule on a fresh
            bar, the risk limits and the reviewer. {data.sizing}
          </p>
          {data.shares.length === 0 && <p className="text-secondary mb-0">No shares on the watchlist.</p>}
          <ul className="list-group" aria-label="Trading strategy per share">
            {data.shares.map((s) => <ShareStrategy key={s.instrumentId} share={s} legend={data.legend} />)}
          </ul>
        </>
      )}
    </div></div>
  );
}

function ShareStrategy({ share: s, legend }: { share: LiveRegime; legend: RegimeText[] }) {
  const p = s.probabilities ?? {};
  const chances = legend.map((x) => `${x.label.toLowerCase()} ${pct(p[x.regime])}`).join(", ");
  const active = (s.playbooks ?? []).filter((x) => x.active);
  return (
    <li className="list-group-item" aria-label={s.symbol}>
      <div className="d-flex flex-wrap align-items-center gap-2">
        <span className="fw-semibold">{s.symbol || s.instrumentId}</span>
        {s.known ? (
          <span>
            <i className={"bi me-1 " + (moodIcon[s.regime ?? ""] ?? "bi-question-circle")} aria-hidden="true" />
            {s.mood?.label ?? s.regime}
          </span>
        ) : <span className="text-secondary small">not reviewed yet</span>}
        {s.stance && (
          <span className={"badge ms-auto " + (stanceBadge[s.stance] ?? "text-bg-light")}>
            {s.stance === "stay_out" ? "stays out" : s.stance === "wait" ? "waits" : s.stance === "unknown" ? "not reviewed" : "may act"}
          </span>
        )}
      </div>
      {s.known && (
        <div className="probbar my-1" role="img" aria-label={`Chances: ${chances}`} title={chances}>
          {legend.map((x) => <div key={x.regime} className={moodBar[x.regime] ?? ""} style={{ width: pct(p[x.regime]) }} />)}
        </div>
      )}
      {s.known && <div className="small text-secondary">Chances: {chances}{s.at && <> · updated {when(s.at)}</>}</div>}
      {s.mayDo && <div className="small mt-1" data-testid="may-do">{s.mayDo}.</div>}
      {s.check && <div className="small text-secondary">Last check{s.checkAt && <> {when(s.checkAt)}</>}: {s.check}</div>}
      {s.playbooks && s.playbooks.length > 0 && (
        <details className="mt-1">
          <summary className="small">
            Playbooks ({active.length === 0 ? "none may act now" : active.map((x) => x.title).join(", ") + " may act now"})
          </summary>
          <ul className="list-unstyled small mt-1 mb-0">
            {s.playbooks.map((x) => <Plan key={x.name} plan={x} />)}
          </ul>
        </details>
      )}
    </li>
  );
}

function Plan({ plan: x }: { plan: PlaybookPlan }) {
  return (
    <li className="mb-2" data-testid={"plan-" + x.name}>
      <i className={"bi me-1 " + (x.active ? "bi-check-circle-fill text-success" : "bi-dash-circle text-secondary")}
        aria-label={x.active ? "may act now" : "not now"} />
      <strong>{x.title}</strong>{" "}
      <span className={"badge " + (x.direction === "short" ? "text-bg-warning" : "text-bg-primary")}>{x.direction === "short" ? "short" : "buy"}</span>
      <div>{x.rule}</div>
      {!x.active && x.why && <div className="text-secondary">Not now: {x.why}.</div>}
    </li>
  );
}

function pct(v: number | undefined): string {
  return v === undefined ? "0 %" : `${Math.round(v * 100)} %`;
}

function when(iso: string): string {
  return new Date(iso).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" });
}
