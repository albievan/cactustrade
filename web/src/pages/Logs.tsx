import { useCallback, useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api, errorText, type LogEntry, type LogLevel } from "../lib/api";

// R82: the server's newest log lines, for an admin to see why something failed. A failed
// request names a reference ("reference 068be1511090"); searching for it shows its lines.

const levels: { value: LogLevel; label: string }[] = [
  { value: "WARN", label: "Warnings and errors" },
  { value: "ERROR", label: "Errors only" },
  { value: "INFO", label: "Info and up" },
  { value: "DEBUG", label: "Everything" },
];

const badge: Record<string, string> = {
  ERROR: "text-bg-danger",
  WARN: "text-bg-warning",
  INFO: "text-bg-secondary",
  DEBUG: "text-bg-light border",
};

const PAGE = 200;
const REFRESH_MS = 5000;

// keys shown first (the error itself), the rest after them in the logged order
const first = ["err", "error", "error_id", "path", "status"];

function ordered(attrs: LogEntry["attrs"]) {
  return [...attrs].sort((a, b) => {
    const ia = first.indexOf(a.key), ib = first.indexOf(b.key);
    return (ia < 0 ? first.length : ia) - (ib < 0 ? first.length : ib);
  });
}

export function Logs() {
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  // a search for a reference shows every level of it; otherwise problems first
  const level = (params.get("level") as LogLevel | null) ?? (q ? "DEBUG" : "WARN");
  const [text, setText] = useState(q);
  const [rows, setRows] = useState<LogEntry[]>([]);
  const [more, setMore] = useState(false);
  const [capacity, setCapacity] = useState(0);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [follow, setFollow] = useState(true);
  const [copied, setCopied] = useState<number | null>(null);
  const older = useRef(false); // older pages loaded: refreshing would drop them

  const load = useCallback(async () => {
    try {
      const page = await api.logs({ level, q: q || undefined, limit: PAGE });
      if (older.current) return;
      setRows(page.entries); setMore(page.more); setCapacity(page.capacity); setError("");
    } catch (e) {
      setError(errorText(e));
    }
  }, [level, q]);

  useEffect(() => {
    older.current = false;
    setBusy(true);
    void load().finally(() => setBusy(false));
  }, [load]);

  useEffect(() => {
    if (!follow) return;
    const id = window.setInterval(() => {
      if (!document.hidden && !older.current) void load();
    }, REFRESH_MS);
    return () => window.clearInterval(id);
  }, [follow, load]);

  async function loadOlder() {
    const last = rows[rows.length - 1];
    if (!last) return;
    older.current = true;
    setBusy(true);
    try {
      const page = await api.logs({ level, q: q || undefined, before: last.seq, limit: PAGE });
      setRows((cur) => [...cur, ...page.entries]); setMore(page.more);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  function set(next: { q?: string; level?: LogLevel }) {
    const p = new URLSearchParams(params);
    const nq = next.q ?? q;
    if (nq) p.set("q", nq); else p.delete("q");
    if (next.level) p.set("level", next.level);
    setParams(p, { replace: true });
  }

  async function copy(e: LogEntry) {
    const line = [e.at, e.level, e.message, ...e.attrs.map((a) => `${a.key}=${a.value}`)].join(" ");
    try {
      await navigator.clipboard.writeText(line);
      setCopied(e.seq);
      window.setTimeout(() => setCopied(null), 1500);
    } catch { /* clipboard unavailable: the line can still be selected */ }
  }

  return (
    <>
      <h1 className="h3">Logs</h1>
      <p className="text-secondary small">
        The server's newest {capacity ? capacity.toLocaleString() : "…"} log lines, kept in memory since it last started.
        When something fails, the message names a reference: search for it here to see the full error.
        Values that look like passwords or keys are shown as [redacted].
      </p>
      <form className="row g-2 align-items-end mb-3" onSubmit={(ev) => { ev.preventDefault(); set({ q: text.trim() }); }}>
        <div className="col-12 col-md-5">
          <label className="form-label small mb-1" htmlFor="log-q">Search</label>
          <input id="log-q" className="form-control form-control-sm" value={text} maxLength={200}
            placeholder="a reference, a path, an account id, any text" onChange={(ev) => setText(ev.target.value)} />
        </div>
        <div className="col-7 col-md-3">
          <label className="form-label small mb-1" htmlFor="log-level">Show</label>
          <select id="log-level" className="form-select form-select-sm" value={level}
            onChange={(ev) => set({ level: ev.target.value as LogLevel })}>
            {levels.map((l) => <option key={l.value} value={l.value}>{l.label}</option>)}
          </select>
        </div>
        <div className="col-5 col-md-4 d-flex flex-wrap gap-2 align-items-center">
          <button className="btn btn-sm btn-primary" type="submit" disabled={busy}><i className="bi bi-search me-1" />Search</button>
          {q && <button className="btn btn-sm btn-outline-secondary" type="button" onClick={() => { setText(""); set({ q: "" }); }}>Clear</button>}
          <div className="form-check form-switch mb-0">
            <input className="form-check-input" type="checkbox" role="switch" id="log-follow" checked={follow}
              onChange={(ev) => setFollow(ev.target.checked)} />
            <label className="form-check-label small" htmlFor="log-follow">Update every 5 s</label>
          </div>
        </div>
      </form>
      {error && <div className="alert alert-danger">{error}</div>}
      {!error && !busy && rows.length === 0 && (
        <div className="alert alert-light border">No log lines {q ? <>with “{q}”</> : null} at this level since the server started.</div>
      )}
      <ul className="list-group log-lines" aria-label="Log lines">
        {rows.map((e) => (
          <li key={e.seq} className="list-group-item py-2">
            <div className="d-flex flex-wrap align-items-center gap-2">
              <span className={`badge ${badge[e.level] ?? "text-bg-secondary"}`}>{e.level}</span>
              <span className="small text-secondary text-nowrap">{new Date(e.at).toLocaleString(undefined, { dateStyle: "short", timeStyle: "medium" })}</span>
              <span className="fw-semibold text-break">{e.message}</span>
              <button className="btn btn-link btn-sm p-0 ms-auto" type="button" onClick={() => void copy(e)} aria-label={`Copy line ${e.seq}`}>
                <i className={`bi ${copied === e.seq ? "bi-check2" : "bi-clipboard"}`} />
              </button>
            </div>
            {e.attrs.length > 0 && (
              <dl className="log-attrs mb-0 mt-1 small">
                {ordered(e.attrs).map((a, i) => (
                  <div key={i} className={a.key === "err" || a.key === "error" ? "log-err" : undefined}>
                    <dt>{a.key}</dt>
                    <dd className="mono">
                      {a.key === "error_id"
                        ? <button className="btn btn-link btn-sm p-0 align-baseline mono" type="button" onClick={() => { setText(a.value); set({ q: a.value }); }}>{a.value}</button>
                        : a.value}
                    </dd>
                  </div>
                ))}
              </dl>
            )}
          </li>
        ))}
      </ul>
      {more && (
        <button className="btn btn-sm btn-outline-secondary mt-3" type="button" disabled={busy} onClick={() => void loadOlder()}>
          Older lines
        </button>
      )}
    </>
  );
}
