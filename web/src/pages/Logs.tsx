import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api, errorText, type Account, type LogEntry, type LogLevel, type LogQuery } from "../lib/api";

// R82: the server's newest log lines, for an admin to see why something failed. A failed
// request names a reference ("reference 068be1511090"); searching for it shows its lines.
// Search and Exclude take plain text, or "rx:" + a regular expression (owner, 2026-12-02).
// Every filter lives in the address, so a filtered view can be bookmarked or shared.

const levels: { value: LogLevel; label: string }[] = [
  { value: "WARN", label: "Warnings and errors" },
  { value: "ERROR", label: "Errors only" },
  { value: "INFO", label: "Info and up" },
  { value: "DEBUG", label: "Everything" },
];

const periods: { value: string; label: string; minutes?: number }[] = [
  { value: "", label: "Since the server started" },
  { value: "15m", label: "Last 15 minutes", minutes: 15 },
  { value: "1h", label: "Last hour", minutes: 60 },
  { value: "6h", label: "Last 6 hours", minutes: 360 },
  { value: "24h", label: "Last 24 hours", minutes: 1440 },
  { value: "custom", label: "From … to …" },
];

// one-click filters for what is looked for most
const presets: { label: string; title: string; set: Record<string, string> }[] = [
  { label: "Failed requests", title: "requests answered with a 5xx status", set: { q: "rx:^status=5\\d\\d$", level: "DEBUG" } },
  { label: "Refused requests", title: "requests answered with a 4xx status", set: { q: "rx:^status=4\\d\\d$", level: "DEBUG" } },
  { label: "With an error reference", title: "lines of failures the app showed a reference for", set: { q: "rx:^error_id=", level: "DEBUG" } },
  { label: "LLM", title: "the LLM reviewer and its profiles", set: { q: "rx:llm|reviewer|ollama|anthropic|openai" } },
  { label: "Brokers", title: "eToro and Trading 212", set: { q: "rx:etoro|trading 212|t212" } },
  { label: "Without TLS noise", title: "leave out browsers refusing the self-signed certificate", set: { exclude: "TLS handshake error" } },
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

// datetime-local value ("2026-12-02T19:30") ↔ ISO time
function toISO(local: string): string | undefined {
  if (!local) return undefined;
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

// isRegex: the search is a regular expression (shown next to the field)
const isRegex = (s: string) => s.trim().startsWith("rx:");

export function Logs() {
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const exclude = params.get("exclude") ?? "";
  const account = params.get("account") ?? "";
  const period = params.get("period") ?? "";
  const from = params.get("from") ?? "";
  const to = params.get("to") ?? "";
  const hideRequests = params.get("requests") === "hide";
  // a search for a reference shows every level of it; otherwise problems first
  const level = (params.get("level") as LogLevel | null) ?? (q ? "DEBUG" : "WARN");

  const [text, setText] = useState(q);
  const [notText, setNotText] = useState(exclude);
  const [rows, setRows] = useState<LogEntry[]>([]);
  const [more, setMore] = useState(false);
  const [capacity, setCapacity] = useState(0);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [follow, setFollow] = useState(true);
  const [copied, setCopied] = useState<number | null>(null);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const older = useRef(false); // older pages loaded: refreshing would drop them

  useEffect(() => { setText(q); }, [q]);
  useEffect(() => { setNotText(exclude); }, [exclude]);
  useEffect(() => { api.accounts().then(setAccounts).catch(() => undefined); }, []);

  // the query; "last N" is counted from each load, so following keeps the window moving
  const query = useCallback((): LogQuery => {
    const f: LogQuery = { level, q: q || undefined, exclude: exclude || undefined, account: account || undefined, hideRequests, limit: PAGE };
    const p = periods.find((x) => x.value === period);
    if (p?.minutes) f.since = new Date(Date.now() - p.minutes * 60_000).toISOString();
    if (period === "custom") { f.since = toISO(from); f.until = toISO(to); }
    return f;
  }, [level, q, exclude, account, hideRequests, period, from, to]);

  const load = useCallback(async () => {
    try {
      const page = await api.logs(query());
      if (older.current) return;
      setRows(page.entries); setMore(page.more); setCapacity(page.capacity); setError("");
    } catch (e) {
      setError(errorText(e));
      setRows([]); setMore(false);
    }
  }, [query]);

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
      const page = await api.logs({ ...query(), before: last.seq });
      setRows((cur) => [...cur, ...page.entries]); setMore(page.more);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  // set changes filters in the address ("" removes one)
  function set(next: Record<string, string>) {
    const p = new URLSearchParams(params);
    for (const [k, v] of Object.entries(next)) {
      if (v) p.set(k, v); else p.delete(k);
    }
    setParams(p, { replace: true });
  }

  const filtered = useMemo(() => ["q", "exclude", "account", "period", "requests", "level"].some((k) => params.has(k)), [params]);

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

      <form className="card card-body mb-3" aria-label="Log filters"
        onSubmit={(ev) => { ev.preventDefault(); set({ q: text.trim(), exclude: notText.trim() }); }}>
        <div className="row g-2">
          <div className="col-12 col-lg-6">
            <label className="form-label small mb-1" htmlFor="log-q">
              Search {isRegex(text) && <span className="badge text-bg-info ms-1">regular expression</span>}
            </label>
            <input id="log-q" className="form-control form-control-sm mono" value={text} maxLength={200}
              placeholder="text, a reference, status=500 — or rx:^status=5\d\d$" onChange={(ev) => setText(ev.target.value)} />
          </div>
          <div className="col-12 col-lg-6">
            <label className="form-label small mb-1" htmlFor="log-x">
              Leave out {isRegex(notText) && <span className="badge text-bg-info ms-1">regular expression</span>}
            </label>
            <input id="log-x" className="form-control form-control-sm mono" value={notText} maxLength={200}
              placeholder="lines matching this are hidden — rx: works here too" onChange={(ev) => setNotText(ev.target.value)} />
          </div>
          <div className="col-6 col-md-3">
            <label className="form-label small mb-1" htmlFor="log-level">Show</label>
            <select id="log-level" className="form-select form-select-sm" value={level} onChange={(ev) => set({ level: ev.target.value })}>
              {levels.map((l) => <option key={l.value} value={l.value}>{l.label}</option>)}
            </select>
          </div>
          <div className="col-6 col-md-3">
            <label className="form-label small mb-1" htmlFor="log-period">When</label>
            <select id="log-period" className="form-select form-select-sm" value={period} onChange={(ev) => set({ period: ev.target.value })}>
              {periods.map((p) => <option key={p.value} value={p.value}>{p.label}</option>)}
            </select>
          </div>
          <div className="col-12 col-md-6">
            <label className="form-label small mb-1" htmlFor="log-account">Account</label>
            <select id="log-account" className="form-select form-select-sm" value={account} onChange={(ev) => set({ account: ev.target.value })}>
              <option value="">Every account and the system</option>
              {accounts.map((a) => <option key={a.id} value={a.id}>{a.name} ({a.platform}, {a.mode})</option>)}
              {account && !accounts.some((a) => a.id === account) && <option value={account}>{account}</option>}
            </select>
          </div>
          {period === "custom" && (
            <>
              <div className="col-6 col-md-3">
                <label className="form-label small mb-1" htmlFor="log-from">From</label>
                <input id="log-from" type="datetime-local" className="form-control form-control-sm" value={from} onChange={(ev) => set({ from: ev.target.value })} />
              </div>
              <div className="col-6 col-md-3">
                <label className="form-label small mb-1" htmlFor="log-to">To</label>
                <input id="log-to" type="datetime-local" className="form-control form-control-sm" value={to} onChange={(ev) => set({ to: ev.target.value })} />
              </div>
            </>
          )}
        </div>
        <div className="d-flex flex-wrap gap-3 align-items-center mt-2">
          <button className="btn btn-sm btn-primary" type="submit" disabled={busy}><i className="bi bi-search me-1" />Search</button>
          {filtered && (
            <button className="btn btn-sm btn-outline-secondary" type="button"
              onClick={() => { setText(""); setNotText(""); setParams(new URLSearchParams(), { replace: true }); }}>
              Clear filters
            </button>
          )}
          <div className="form-check form-switch mb-0">
            <input className="form-check-input" type="checkbox" role="switch" id="log-requests" checked={hideRequests}
              onChange={(ev) => set({ requests: ev.target.checked ? "hide" : "" })} />
            <label className="form-check-label small" htmlFor="log-requests">Hide request lines</label>
          </div>
          <div className="form-check form-switch mb-0">
            <input className="form-check-input" type="checkbox" role="switch" id="log-follow" checked={follow}
              onChange={(ev) => setFollow(ev.target.checked)} />
            <label className="form-check-label small" htmlFor="log-follow">Update every 5 s</label>
          </div>
        </div>
        <div className="d-flex flex-wrap gap-1 mt-2" role="group" aria-label="Quick filters">
          {presets.map((p) => (
            <button key={p.label} type="button" className="btn btn-sm btn-outline-secondary py-0" title={p.title} onClick={() => set(p.set)}>
              {p.label}
            </button>
          ))}
        </div>
        <details className="small text-secondary mt-2">
          <summary>How to search</summary>
          <ul className="mb-0 mt-1">
            <li>Plain text matches anywhere in a line, ignoring case: the message, the level, a value, or <code>key=value</code> (e.g. <code>status=500</code>, <code>path=/api/v1/llm</code>).</li>
            <li>Start with <code>rx:</code> for a regular expression, tried on the message, the level and each <code>key=value</code>: <code>rx:^status=5\d\d$</code>, <code>rx:timeout|refused</code>, <code>rx:^path=/api/v1/(llm|watchlist)</code>.</li>
            <li>Regular expressions ignore case; start with <code>(?-i)</code> to match case. Look-ahead and back-references are not supported (RE2).</li>
            <li><em>Leave out</em> takes the same: e.g. <code>rx:^http$</code> hides the request lines.</li>
          </ul>
        </details>
      </form>

      {error && <div className="alert alert-danger">{error}</div>}
      {!error && !busy && rows.length === 0 && (
        <div className="alert alert-light border">No log lines match these filters{period ? "" : " since the server started"}.</div>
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
                        ? <button className="btn btn-link btn-sm p-0 align-baseline mono" type="button" onClick={() => set({ q: a.value })}>{a.value}</button>
                        : a.key.endsWith("account_id")
                          ? <button className="btn btn-link btn-sm p-0 align-baseline mono" type="button" title="Only this account" onClick={() => set({ account: a.value })}>{a.value}</button>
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
