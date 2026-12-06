import { useState } from "react";
import { api, errorText, type AgentCard, type BulkAgentResult } from "../lib/api";
import { ConfirmDialog } from "./ConfirmDialog";

// AllAgents starts or stops every agent the user can control at once (owner, 2026-12-06).
// Display and asking only: the server runs each agent through its one-account start or stop
// with every check, and reports one row per agent. Real-money accounts are started only when
// the user ticks them in the confirmation.

const OUTCOME: Record<BulkAgentResult["outcome"], string> = {
  done: "done", already: "already so", skipped: "left alone", refused: "refused",
};

export function AllAgents({ cards, onDone }: { cards: AgentCard[]; onDone: () => void }) {
  const [asking, setAsking] = useState<"start" | "stop" | null>(null);
  const [withReal, setWithReal] = useState(false);
  const [rows, setRows] = useState<{ what: "start" | "stop"; rs: BulkAgentResult[] } | null>(null);
  const [error, setError] = useState("");
  const realNames = cards.filter((c) => c.account.mode === "real").map((c) => c.account.name);
  async function run(what: "start" | "stop") {
    setError("");
    try {
      const rs = what === "start" ? await api.startAllAgents(withReal) : await api.stopAllAgents();
      setRows({ what, rs });
      setAsking(null);
      onDone();
    } catch (e) {
      setError(errorText(e));
      setAsking(null);
    }
  }
  return (
    <div className="p-2 border-bottom" aria-label="All agents">
      <div className="d-flex gap-2">
        <button type="button" className="btn btn-sm btn-outline-success" onClick={() => { setWithReal(false); setRows(null); setAsking("start"); }}>
          <i className="bi bi-play-fill me-1" />Start all
        </button>
        <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => { setRows(null); setAsking("stop"); }}>
          <i className="bi bi-stop-fill me-1" />Stop all
        </button>
      </div>
      {error && <div className="alert alert-danger py-1 px-2 small mt-2 mb-0" role="alert">{error}</div>}
      {rows && (
        <div className="small mt-2" role="status" aria-label={rows.what === "start" ? "Start all results" : "Stop all results"}>
          <ul className="list-unstyled mb-0">
            {rows.rs.map((r) => (
              <li key={r.accountId + r.kind}>
                <strong>{r.accountName}</strong> {r.kind === "crypto" ? "crypto agent" : "agent"}
                {r.mode === "real" && <span className="badge text-bg-danger ms-1">real</span>}: {OUTCOME[r.outcome]}
                {r.why && <span className="text-secondary"> ({r.why})</span>}
              </li>
            ))}
            {rows.rs.length === 0 && <li className="text-secondary">No agent to {rows.what}.</li>}
          </ul>
        </div>
      )}
      {asking === "start" && (
        <ConfirmDialog title="Start all agents" confirmLabel={withReal ? "Start all, real money included" : "Start all"} busyLabel="Starting…"
          icon="play-fill" variant={withReal ? "danger" : "success"} onCancel={() => setAsking(null)} onConfirm={() => run("start")}>
          <p>
            Starts the share agent of every account you can control, and its crypto agent where the crypto lever is on. Each agent
            still needs everything its own Start needs; one that cannot start is listed with the reason. Killed agents stay killed.
          </p>
          {realNames.length > 0 && (
            <>
              <div className="form-check">
                <input className="form-check-input" type="checkbox" id="all-real" checked={withReal} onChange={(e) => setWithReal(e.target.checked)} />
                <label className="form-check-label" htmlFor="all-real">Also real-money accounts ({realNames.join(", ")})</label>
              </div>
              {withReal && (
                <div className="alert alert-danger py-2 small mt-2 mb-0" role="alert">
                  <strong>REAL MONEY.</strong> The agents of {realNames.join(", ")} will place real orders with real money, each only
                  under every real-money condition (consent, armed gate, real trading on).
                </div>
              )}
            </>
          )}
        </ConfirmDialog>
      )}
      {asking === "stop" && (
        <ConfirmDialog title="Stop all agents" confirmLabel="Stop all" busyLabel="Stopping…" icon="stop-fill" variant="warning"
          onCancel={() => setAsking(null)} onConfirm={() => run("stop")}>
          <p>
            Stops the share and crypto agents of every account you can control: no new entries. Exits go on: positions due are
            still closed, and stops stay in place. Killed agents stay killed.
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
