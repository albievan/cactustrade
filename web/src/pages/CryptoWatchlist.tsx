import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { api, errorText, type AskJob, type Instrument, type WatchItem } from "../lib/api";
import { useSession } from "../lib/session";
import { useMode } from "../lib/mode";
import { NeedAccount } from "../components/NeedAccount";
import { ProblemAlert } from "../components/ProblemAlert";
import { ConfirmDialog } from "../components/ConfirmDialog";

const ASK_POLL_MS = 3_000; // a running question is read again this often (as on the share watchlist, R66)

// The crypto watchlist (R96, owner's decision D91: "must work the same as the stock watch list
// i.e. ask and search"): the coins the account's crypto agent may trade, with the share
// watchlist's search and Ask limited to coins. The server decides everything (coins only, the
// coin itself at leverage 1, who may add or remove, Trading 212 refused); this page shows it.
// A coin's stop minimum is eToro's: every crypto stop is at least that far below the entry.
export function CryptoWatchlist() {
  const { can } = useSession();
  const status = useMode();
  const account = status?.account;
  const access = account?.access;
  const trader = can("agent.control") && (access === "trade" || access === "owner");
  const [items, setItems] = useState<WatchItem[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState<WatchItem | null>(null);
  const t212 = account?.platform === "trading212";
  const load = useCallback(() => {
    api.cryptoWatchlist().then((ws) => { setItems(ws); setLoaded(true); }).catch(setError);
  }, []);
  const accountId = account?.id;
  useEffect(() => { if (accountId && !t212) load(); }, [load, accountId, t212]);

  async function remove(id: number) {
    setBusy(true);
    setError(null);
    try {
      await api.removeFromCryptoWatchlist(id);
    } catch (e) {
      setError(e);
    } finally {
      setRemoving(null);
      setBusy(false);
      load();
    }
  }

  if (status && !account) return <><h1 className="h3">Crypto watchlist</h1><NeedAccount /></>;
  if (t212) {
    return (
      <>
        <h1 className="h3">Crypto watchlist</h1>
        <div className="alert alert-secondary" role="status">
          <i className="bi bi-info-circle me-1" />Crypto is traded on eToro accounts only: Trading 212 offers no crypto through its
          API. Switch to an eToro account to see its crypto watchlist.
        </div>
      </>
    );
  }
  return (
    <>
      <h1 className="h3">Crypto watchlist</h1>
      <p className="text-secondary">
        The coins the crypto agent may trade on this account: the coin itself, long only, at leverage 1 — never a CFD, never short,
        never a pair such as Bitcoin/Euro. Crypto is traded only while the <Link to="/risk">crypto lever</Link> is on and this list
        has at least one coin, within the crypto cap of the risk limits. On a real-money account crypto also needs every real-money
        condition: the owner's consent, the armed real-money gate, real trading switched on, and the crypto agent started by a person.
      </p>
      <ProblemAlert error={error} />
      {removing && (
        <ConfirmDialog title={`Remove ${removing.instrument.symbol} from the crypto watchlist?`} confirmLabel="Remove" busyLabel="Removing…"
          icon="trash" busy={busy} onCancel={() => setRemoving(null)} onConfirm={() => remove(removing.instrument.instrumentId)}>
          <p className="mb-0">
            The crypto agent stops looking at <strong>{removing.instrument.symbol}</strong> ({removing.instrument.name}) on this
            account. You can add it again at any time.
          </p>
        </ConfirmDialog>
      )}
      {trader && <FindCoins items={items} onAdded={load} />}
      {items.length === 0 ? (
        loaded && (
          <div className="card"><div className="card-body">
            <h2 className="h5">No coins yet</h2>
            <p className="mb-0 text-secondary">
              The crypto agent of {account?.name} trades nothing until a coin is added here. Search for a coin by name or symbol
              (Bitcoin, ETH), or Ask, e.g. “the five largest coins”.
            </p>
          </div></div>
        )
      ) : (
        <div className="table-responsive">
          <table className="table align-middle" aria-label="Coins">
            <thead><tr>
              <th>Symbol</th><th>Name</th><th>Eligibility</th><th title="eToro's smallest stop distance below the entry">Stop minimum</th>
              <th>Added</th>{trader && <th />}
            </tr></thead>
            <tbody>
              {items.map((w) => (
                <tr key={w.instrument.instrumentId}>
                  <td><span className="fw-semibold">{w.instrument.symbol}</span> <span className="badge text-bg-warning">crypto</span></td>
                  <td>{w.instrument.name}</td>
                  <td className="small">
                    {w.eligibility.realLong
                      ? <span className="text-success"><i className="bi bi-check-circle me-1" />the coin itself x1</span>
                      : <span className="text-danger">{w.eligibility.reason}</span>}
                    {w.eligibility.checkedAt && <div className="text-secondary">checked {new Date(w.eligibility.checkedAt).toLocaleDateString()}</div>}
                  </td>
                  <td className="small" aria-label={`Stop minimum of ${w.instrument.symbol}`}>
                    {w.eligibility.longStopMinBp !== undefined
                      ? <>{percent(w.eligibility.longStopMinBp)} below the entry</>
                      : <span className="text-secondary" title="Not read from eToro yet: the risk engine refuses this coin's entries until it is">not known</span>}
                  </td>
                  <td className="small text-secondary">{w.addedBy} · {new Date(w.addedAt).toLocaleDateString()}</td>
                  {trader && (
                    <td className="text-end">
                      <button className="btn btn-sm btn-outline-danger" aria-label={`Remove ${w.instrument.symbol}`} title={`Remove ${w.instrument.symbol}`}
                        disabled={busy} onClick={() => setRemoving(w)}><i className="bi bi-trash" /></button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

// percent shows basis points as a percentage, e.g. 1000 → "10 %", 1050 → "10.5 %".
function percent(bp: number): string {
  return `${Number((bp / 100).toFixed(2))} %`;
}

// FindCoins searches eToro for coins and asks the web research LLM for coins, as the share
// watchlist's search does (R61, R66): the question runs on the server, this follows it, also
// after coming back to the page. Nothing is added until a coin's Add is clicked.
function FindCoins({ items, onAdded }: { items: WatchItem[]; onAdded: () => void }) {
  const [q, setQ] = useState("");
  const [results, setResults] = useState<Instrument[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [searched, setSearched] = useState(false);
  const [adding, setAdding] = useState<number | null>(null);
  const [added, setAdded] = useState<number[]>([]);
  const [job, setJob] = useState<AskJob | null>(null);
  const asking = job?.state === "running";
  const answer = job && job.state !== "running" ? job.answer ?? null : null;
  const shownJob = useRef("");
  const watched = new Set(items.map((w) => w.instrument.instrumentId));
  const why = new Map((answer?.shares ?? []).map((s) => [s.instrument.instrumentId, s]));
  async function search(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setResults(await api.searchCrypto(q));
      setSearched(true);
      setJob(null);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    api.cryptoAskJobs().then((js) => { if (js[0]) setJob((cur) => cur ?? js[0]); }).catch(() => undefined);
  }, []);
  useEffect(() => {
    if (!job || job.state !== "running") return;
    const id = job.id;
    const t = window.setInterval(() => {
      if (document.hidden) return;
      api.cryptoAskJobs().then((js) => { const j = js.find((x) => x.id === id); if (j) setJob(j); }).catch(() => undefined);
    }, ASK_POLL_MS);
    return () => window.clearInterval(t);
  }, [job]);
  useEffect(() => {
    if (!job || job.state === "running" || shownJob.current === job.id) return;
    shownJob.current = job.id;
    if (!q) setQ(job.question);
    setResults((job.answer?.shares ?? []).map((s) => s.instrument));
    if (job.state === "failed") setError(`The question could not be answered: ${job.answer?.error ?? "unknown error"}`);
  }, [job, q]);
  async function ask() {
    if (q.trim().length < 3) { setError("Ask a question of at least 3 characters, e.g. the five largest coins."); return; }
    setError("");
    setResults([]);
    setSearched(false);
    try {
      setJob(await api.askCrypto(q));
    } catch (err) {
      setError(errorText(err));
    }
  }
  async function add(id: number) {
    setError("");
    setAdding(id);
    try {
      await api.addToCryptoWatchlist(id);
      setAdded((a) => [...a, id]);
      onAdded();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setAdding(null);
    }
  }
  return (
    <div className="card mb-4">
      <div className="card-body">
        <form className="d-flex flex-wrap gap-2" onSubmit={search}>
          <input className="form-control flex-grow-1 w-auto" style={{ flexBasis: "16rem" }} placeholder="A coin's name or symbol (Bitcoin, ETH), or a question: the five largest coins"
            aria-label="Search coins" value={q} maxLength={300} onChange={(e) => setQ(e.target.value)} required />
          <button className="btn btn-outline-primary text-nowrap" disabled={busy || q.length > 100}
            title={q.length > 100 ? "A name or symbol has at most 100 characters: use Ask for a question" : "Search eToro's coins by name or symbol"}>
            <i className="bi bi-search me-1" />Search
          </button>
          <button type="button" className="btn btn-outline-primary text-nowrap" disabled={busy || asking} onClick={() => void ask()}
            title="Ask in plain words, e.g. the five largest coins. Uses the web research LLM (a paid call with web searches); nothing is added until you click Add.">
            <i className="bi bi-stars me-1" />{asking ? "Asking…" : "Ask"}
          </button>
          {(results.length > 0 || answer || searched) && (
            <button type="button" className="btn btn-outline-secondary" title="Clear the results" aria-label="Clear the results"
              onClick={() => { setResults([]); setQ(""); setAdded([]); setJob(null); setSearched(false); }}><i className="bi bi-x-lg" /></button>
          )}
        </form>
        {asking && job && (
          <p className="small text-secondary mt-2 mb-0" role="status">
            <span className="spinner-border spinner-border-sm me-2" aria-hidden="true" />
            Searching the web for “{job.question}”; this can take a minute or two. You can leave this page: the answer
            appears here and in the bell <i className="bi bi-bell" aria-hidden="true" /> when it is ready.
          </p>
        )}
        {answer && !answer.error && (
          <p className="small text-secondary mt-2 mb-0" aria-label="About the answer">
            {answer.shares.length} coin{answer.shares.length === 1 ? "" : "s"} for “{answer.question}”
            {answer.model && <> · answered by {answer.model}</>}{answer.costUsd && <> · cost ${answer.costUsd}</>}.
            {" "}Picked by an LLM from the web: check before adding. Nothing is added until you click Add.
          </p>
        )}
        {error && <div className="alert alert-danger mt-3 mb-0" role="alert">{error}</div>}
        {searched && results.length === 0 && !error && <p className="small text-secondary mt-2 mb-0">No coin found (pairs, ETFs and shares are not listed here).</p>}
        {results.length > 0 && (
          <ul className="list-group mt-3" aria-label="Coins found">
            {results.map((r) => {
              const on = watched.has(r.instrumentId) || added.includes(r.instrumentId);
              const w = why.get(r.instrumentId);
              return (
                <li className={"list-group-item d-flex flex-wrap align-items-center gap-2" + (on ? " list-group-item-light" : "")} key={r.instrumentId}>
                  <span className="fw-semibold">{r.symbol}</span>
                  <span className="badge text-bg-warning">crypto</span>
                  <span className="me-auto text-secondary">
                    {r.name}
                    {w?.reason && <span className="d-block small">{w.reason}</span>}
                    {w?.sources.map((src) => <span key={src} className="d-block small text-break font-monospace">{src}</span>)}
                  </span>
                  {on ? (
                    <span className="badge text-bg-success" aria-label={`${r.symbol} is on the crypto watchlist`}><i className="bi bi-check-lg me-1" />on the crypto watchlist</span>
                  ) : (
                    <button className="btn btn-sm btn-success" disabled={adding !== null} onClick={() => void add(r.instrumentId)}
                      aria-label={`Add ${r.symbol}`}>{adding === r.instrumentId ? "Adding…" : "Add"}</button>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {answer && answer.refused.length > 0 && (
          <details className="small mt-2">
            <summary>{answer.refused.length} named but not shown</summary>
            <ul className="mb-0">{answer.refused.map((x, i) => <li key={x.symbol + i}><strong>{x.symbol}</strong>: {x.reason}</li>)}</ul>
          </details>
        )}
      </div>
    </div>
  );
}
