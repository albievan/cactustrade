import { useCallback, useEffect, useState } from "react";
import {
  agentTradable, amount, api, type Account, type KnowledgeOutcome, type KnowledgeStatus, type KnowledgeVersion, type LearnMode, type TrackRecord,
} from "../lib/api";
import { useMode } from "../lib/mode";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { InfoCard } from "../components/InfoCard";
import { ProblemAlert } from "../components/ProblemAlert";
import { Notes, SourcesAdmin } from "./KnowledgeSources";

// Knowledge (PLAN 85.14, D76–D83): what an account learnt after the close from cactusTrade's
// own closed trades — its track records, versions and outcomes — and how it uses them. Every
// rule is the server's: who may change the mode, learn now or reset (canSetMode, canApply,
// canReset, canLearnNow and its reason) comes with the status.

const modes: { value: LearnMode; label: string; text: string }[] = [
  { value: "off", label: "Off", text: "The account neither learns after the close nor uses its track records." },
  {
    value: "observe", label: "Observe",
    text: "The account learns after the close and the decision log shows what its records would have done; no order changes.",
  },
  {
    value: "apply", label: "Apply",
    text: "The records may order the watchlist, skip an entry or size it from 50 % to 150 %, before the reviewer and every risk limit, " +
      "which still apply unchanged. A larger size also means a larger loss if the stop is hit (up to 1.5 times).",
  },
];

const scopeLabel: Record<string, string> = {
  instrument: "Share",
  playbook_regime: "Playbook / regime",
  direction_market: "Direction / market",
};

const versionsPage = 20;
const outcomesPage = 50;

// r formats basis points of R as R with two places ("−0.25 R").
export function r(bp: number): string {
  return (bp / 10_000).toFixed(2).replace("-", "−") + " R";
}

// pct formats basis points as a whole percentage.
function pct(bp: number): string {
  return `${Math.round(bp / 100)} %`;
}

// actionText says what a record would do on its own; in observe mode it only would.
export function actionText(rec: TrackRecord, mode: LearnMode): string {
  let text: string;
  switch (rec.action) {
    case "skip": text = "skip"; break;
    case "shrink": text = `shrink to ${pct(rec.factorBp)}`; break;
    case "enlarge": text = `enlarge to ${pct(rec.factorBp)}`; break;
    default: return "none";
  }
  return mode === "apply" ? text : `would ${text}`;
}

export function Knowledge() {
  const status = useMode();
  const [accounts, setAccounts] = useState<Account[] | null>(null);
  const [chosen, setChosen] = useState("");
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    api.accounts().then((as) => setAccounts(as.filter(agentTradable))).catch(setError);
  }, []);
  const current = status?.account?.id ?? "";
  const accountId = chosen || (accounts?.some((a) => a.id === current) ? current : accounts?.[0]?.id ?? "");
  return (
    <>
      <h1 className="h3">Knowledge</h1>
      <div className="alert alert-info" role="note">
        After the markets an account trades have closed, cactusTrade adds its own closed trades to <strong>track records</strong> per
        share, per playbook and regime, and per direction and market. A record describes past results only; <strong>it is not a
        forecast</strong>, and past results do not predict future results. Trading can lose money.
      </div>
      <ProblemAlert error={error} />
      {accounts === null && !error && <p className="text-secondary">Loading…</p>}
      {accounts !== null && accounts.length === 0 && <p className="text-secondary">No account the agent trades yet.</p>}
      {accounts !== null && accounts.length > 0 && (
        <>
          <div className="mb-3" style={{ maxWidth: 360 }}>
            <label className="form-label small" htmlFor="knowledge-account">Account</label>
            <select id="knowledge-account" className="form-select form-select-sm" value={accountId} onChange={(e) => setChosen(e.target.value)}>
              {accounts.map((a) => <option key={a.id} value={a.id}>{a.mode === "real" ? "REAL · " : "demo · "}{a.name}</option>)}
            </select>
          </div>
          {accountId && <AccountKnowledge key={accountId} accountId={accountId} currency={accounts.find((a) => a.id === accountId)?.currency} />}
        </>
      )}
      <SourcesAdmin />
    </>
  );
}

// currency is the account's (USD on eToro, e.g. GBP on a Trading 212 practice account): the
// outcomes' money is in its minor units.
function AccountKnowledge({ accountId, currency }: { accountId: string; currency?: string }) {
  const [st, setSt] = useState<KnowledgeStatus | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [listsKey, setListsKey] = useState(0);
  const load = useCallback(async () => {
    try {
      setSt(await api.knowledge(accountId));
      setError(null);
    } catch (e) {
      setError(e);
    }
  }, [accountId]);
  useEffect(() => { void load(); }, [load]);
  async function setMode(mode: LearnMode) {
    setBusy(true); setError(null); setMsg("");
    try {
      setSt(await api.setKnowledgeMode(accountId, mode));
      setMsg(`Learning is now ${mode} (audited).`);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  async function learnNow() {
    setBusy(true); setError(null); setMsg("");
    try {
      const res = await api.learnNow(accountId);
      setMsg(`Knowledge version ${res.version.seq}: ${res.positions.length} closed trade(s) added to the track records.`);
      await load();
      setListsKey((k) => k + 1);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  if (!st) return <><ProblemAlert error={error} />{!error && <p className="text-secondary">Loading…</p>}</>;
  return (
    <>
      <ProblemAlert error={error} />
      {msg && <div className="alert alert-success py-2 small" role="status">{msg}</div>}
      <div className="row g-3 mb-3">
        <div className="col-lg-6">
          <InfoCard id="knowledge-mode" title="Mode">
            <fieldset disabled={!st.canSetMode || busy} aria-label="Learning mode">
              {modes.map((m) => {
                const locked = m.value === "apply" && !st.canApply && st.mode !== "apply";
                return (
                  <div className="form-check mb-2" key={m.value}>
                    <input className="form-check-input" type="radio" name="learn-mode" id={"mode-" + m.value} value={m.value}
                      checked={st.mode === m.value} disabled={locked} onChange={() => void setMode(m.value)} />
                    <label className="form-check-label" htmlFor={"mode-" + m.value}>
                      <strong>{m.label}</strong> — <span className="small">{m.text}</span>
                    </label>
                  </div>
                );
              })}
            </fieldset>
            {!st.canSetMode && <p className="small text-secondary mb-0">Only the account's owner or an admin can change its learning, in the web UI.</p>}
            {st.canSetMode && !st.canApply && (
              <p className="small text-secondary mb-0">On a real-money account only an admin can switch apply on.</p>
            )}
            {st.modeUpdatedAt && <p className="small text-secondary mb-0">Changed {new Date(st.modeUpdatedAt).toLocaleString()}.</p>}
          </InfoCard>
        </div>
        <div className="col-lg-6">
          <InfoCard id="knowledge-learning" title="Learning">
            <p className="mb-1">
              Last learnt: <strong>{st.lastLearnedAt ? new Date(st.lastLearnedAt).toLocaleString() : "never"}</strong>
            </p>
            {st.fomcDatesNeedUpdate && (
              <div className="alert alert-warning py-2 small" role="alert">
                FOMC dates need updating: the program's FOMC table ends on {st.fomcDatesUntil}. Until a newer build adds the next
                meetings, an FOMC day is only known from the Fed's statement, after the session.
              </div>
            )}
            {st.version && (
              <p className="small text-secondary">
                Version {st.version.seq}{st.version.reset ? " (reset)" : ""} of {new Date(st.version.createdAt).toLocaleString()}: {st.version.note}
              </p>
            )}
            {st.canLearnNow
              ? <button type="button" className="btn btn-sm btn-outline-primary" disabled={busy} onClick={() => void learnNow()}>
                  <i className="bi bi-arrow-repeat me-1" />Learn now
                </button>
              : <p className="small text-secondary mb-0" aria-label="Learn now">Learn now is not available: {st.learnNowReason}</p>}
            {st.canReset && (
              <div className="mt-3">
                <button type="button" className="btn btn-sm btn-outline-danger" onClick={() => { setMsg(""); setResetting(true); }}>
                  <i className="bi bi-eraser me-1" />Reset the track records…
                </button>
              </div>
            )}
          </InfoCard>
        </div>
      </div>
      <Records st={st} />
      <Versions key={"v" + listsKey} accountId={accountId} />
      <Outcomes key={"o" + listsKey} accountId={accountId} currency={currency} />
      <Notes accountId={accountId} />
      <Constants st={st} />
      {resetting && (
        <ResetDialog st={st} onCancel={() => setResetting(false)}
          onDone={(next) => { setResetting(false); setSt(next); setListsKey((k) => k + 1); setMsg("The track records were reset; earlier versions are kept."); }} />
      )}
    </>
  );
}

function Records({ st }: { st: KnowledgeStatus }) {
  return (
    <InfoCard id="knowledge-records" title="Track records">
      <p className="small text-secondary">
        Past results of the latest version. Average R is the mean result in units of the planned loss at the stop; the score shrinks
        it towards 0 while a record has few trades. The action is what a record would do on its own; the agent combines a
        candidate's records, the most cautious first.
      </p>
      {st.records.length === 0
        ? <p className="text-secondary mb-0">No track records yet.</p>
        : (
          <div className="table-responsive">
            <table className="table table-sm align-middle" aria-label="Track records">
              <thead><tr><th>Scope</th><th>Key</th><th className="text-end">Trades</th><th className="text-end">Wins</th><th className="text-end">Average R</th><th className="text-end">Score</th><th>Action</th></tr></thead>
              <tbody>
                {st.records.map((rec) => (
                  <tr key={rec.scope + "/" + rec.key}>
                    <td>{scopeLabel[rec.scope] ?? rec.scope}</td>
                    <td>{rec.label}</td>
                    <td className="text-end">{rec.trades}</td>
                    <td className="text-end">{rec.wins}</td>
                    <td className="text-end">{r(rec.meanRBp)}</td>
                    <td className="text-end">{r(rec.scoreBp)}</td>
                    <td>{actionText(rec, st.mode)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
    </InfoCard>
  );
}

function Versions({ accountId }: { accountId: string }) {
  const [rows, setRows] = useState<KnowledgeVersion[] | null>(null);
  const [more, setMore] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const page = useCallback(async (beforeSeq?: number) => {
    try {
      const vs = await api.knowledgeVersions(accountId, { beforeSeq, limit: versionsPage });
      setRows((cur) => (beforeSeq ? [...(cur ?? []), ...vs] : vs));
      setMore(vs.length === versionsPage);
    } catch (e) {
      setError(e);
    }
  }, [accountId]);
  useEffect(() => { void page(); }, [page]);
  return (
    <InfoCard id="knowledge-versions" title="Versions">
      <ProblemAlert error={error} />
      {rows !== null && rows.length === 0 && <p className="text-secondary mb-0">No versions yet.</p>}
      {rows !== null && rows.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm" aria-label="Versions">
            <thead><tr><th>#</th><th>Created</th><th className="text-end">Trades added</th><th>By</th><th>Note</th></tr></thead>
            <tbody>
              {rows.map((v) => (
                <tr key={v.id}>
                  <td>{v.seq}{v.reset && <span className="badge text-bg-warning ms-1">reset</span>}</td>
                  <td>{new Date(v.createdAt).toLocaleString()}</td>
                  <td className="text-end">{v.outcomes}</td>
                  <td>{v.by || "after the close"}</td>
                  <td className="small">{v.note}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {more && rows && <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => void page(rows[rows.length - 1].seq)}>Older versions</button>}
    </InfoCard>
  );
}

function Outcomes({ accountId, currency }: { accountId: string; currency?: string }) {
  const [rows, setRows] = useState<KnowledgeOutcome[] | null>(null);
  const [more, setMore] = useState(false);
  const [error, setError] = useState<unknown>(null);
  // The next page starts after the last row's (close time, position id): rows sharing one
  // close time are not skipped.
  const page = useCallback(async (last?: KnowledgeOutcome) => {
    const before = last?.closedAt;
    try {
      const os = await api.knowledgeOutcomes(accountId, { before, beforePositionId: last?.positionId, limit: outcomesPage });
      setRows((cur) => (before ? [...(cur ?? []), ...os] : os));
      setMore(os.length === outcomesPage);
    } catch (e) {
      setError(e);
    }
  }, [accountId]);
  useEffect(() => { void page(); }, [page]);
  return (
    <InfoCard id="knowledge-outcomes" title="Recent outcomes">
      <p className="small text-secondary">The closed trades of cactusTrade's the records were built from: the plan joined with what happened.</p>
      <ProblemAlert error={error} />
      {rows !== null && rows.length === 0 && <p className="text-secondary mb-0">No outcomes yet.</p>}
      {rows !== null && rows.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm" aria-label="Outcomes">
            <thead>
              <tr><th>Closed</th><th>Share</th><th>Direction</th><th>Playbook</th><th>Regime</th><th className="text-end">Net</th><th className="text-end">Loss at stop</th><th className="text-end">R</th></tr>
            </thead>
            <tbody>
              {rows.map((o) => (
                <tr key={o.positionId}>
                  <td>{new Date(o.closedAt).toLocaleString()}</td>
                  <td>{o.symbol || o.instrumentId}</td>
                  <td>{o.direction}</td>
                  <td>{o.playbook.replaceAll("_", " ")}</td>
                  <td>{o.regime || "—"}</td>
                  <td className="text-end">{amount(o.netCents, currency)}</td>
                  <td className="text-end">{amount(o.riskCents, currency)}</td>
                  <td className="text-end">{r(o.rBp)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {more && rows && <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => void page(rows[rows.length - 1])}>Older outcomes</button>}
    </InfoCard>
  );
}

function Constants({ st }: { st: KnowledgeStatus }) {
  const c = st.constants;
  return (
    <InfoCard id="knowledge-constants" title="Learning parameters">
      <p className="small text-secondary">Fixed in the program (D79); shown, not settings.</p>
      <dl className="row small mb-0" aria-label="Learning parameters">
        <dt className="col-sm-6">Prior strength</dt><dd className="col-sm-6">{c.priorK} trades (score = R sum ÷ (trades + {c.priorK}))</dd>
        <dt className="col-sm-6">Trades before a record may skip or shrink</dt><dd className="col-sm-6">{c.minSample}</dd>
        <dt className="col-sm-6">Trades before a record may enlarge</dt><dd className="col-sm-6">{c.minSampleEnlarge}</dd>
        <dt className="col-sm-6">Skip below a score of</dt><dd className="col-sm-6">{r(c.skipBelowBp)}</dd>
        <dt className="col-sm-6">Enlarge from a score of</dt><dd className="col-sm-6">{r(c.enlargeFromBp)} (full at {r(c.enlargeFullBp)})</dd>
        <dt className="col-sm-6">Size factor</dt><dd className="col-sm-6">{pct(c.minFactorBp)} to {pct(c.maxFactorBp)}</dd>
        <dt className="col-sm-6">Event days (shrink only)</dt><dd className="col-sm-6">release {pct(c.eventReleaseFactorBp)}, company filing {pct(c.eventFilingFactorBp)}</dd>
        <dt className="col-sm-6">Learning starts after the close</dt><dd className="col-sm-6">{c.learnAfterCloseMinutes} minutes</dd>
        <dt className="col-sm-6">Scopes</dt><dd className="col-sm-6">{c.scopes.map((s) => scopeLabel[s] ?? s).join(" · ")}</dd>
      </dl>
    </InfoCard>
  );
}

// ResetDialog asks for the typed phrase; the server checks it and who may.
function ResetDialog({ st, onCancel, onDone }: { st: KnowledgeStatus; onCancel: () => void; onDone: (next: KnowledgeStatus) => void }) {
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<unknown>(null);
  async function reset() {
    setError(null);
    try {
      onDone(await api.resetKnowledge(st.accountId, confirm));
    } catch (e) {
      setError(e);
    }
  }
  return (
    <ConfirmDialog title={"Reset the track records of " + st.accountName + "?"} confirmLabel="Reset" busyLabel="Resetting…" icon="eraser"
      confirmDisabled={confirm.trim() !== st.resetPhrase} onCancel={onCancel} onConfirm={reset}>
      <p>The records start again from the next closed trade. Earlier versions and outcomes are kept for the audit.</p>
      <ProblemAlert error={error} className="py-2 small" />
      <label className="form-label" htmlFor="reset-confirm">Type <code>{st.resetPhrase}</code></label>
      <input id="reset-confirm" className="form-control" autoComplete="off" maxLength={200} value={confirm} onChange={(e) => setConfirm(e.target.value)} />
    </ConfirmDialog>
  );
}
