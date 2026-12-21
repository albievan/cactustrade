import { useCallback, useEffect, useState } from "react";
import {
  api, ApiError, type FinnhubCategory, type FinnhubSetup, type KnowledgeFeed, type KnowledgeNote, type KnowledgeSources, type NoteSource,
  type WatchItem,
} from "../lib/api";
import { InfoCard } from "../components/InfoCard";
import { ProblemAlert } from "../components/ProblemAlert";

// Notes from public sources and their admin settings (PLAN 85.11, D80–D83). A note is public,
// untrusted text: every title, link and summary is rendered as a React text node (escaped),
// never as HTML, and a link is shown as text, not as a clickable anchor. Who may change the
// sources and feeds is the server's rule: the admin panel shows only when the server answers.

const notesPage = 50;

const sourceName: Record<string, string> = { edgar: "SEC EDGAR", fed: "Federal Reserve", bls: "BLS", feeds: "IR feed", finnhub: "Finnhub" };

// when formats an optional time for people ("never" when absent).
function when(at?: string): string {
  return at ? new Date(at).toLocaleString() : "never";
}

type NoteFilter = "all" | "market" | number;

export function Notes({ accountId }: { accountId: string }) {
  const [rows, setRows] = useState<KnowledgeNote[] | null>(null);
  const [more, setMore] = useState(false);
  const [filter, setFilter] = useState<NoteFilter>("all");
  const [shares, setShares] = useState<{ id: number; symbol: string }[]>([]);
  const [error, setError] = useState<unknown>(null);
  const page = useCallback(async (last?: KnowledgeNote) => {
    const instrument = filter === "all" ? undefined : filter === "market" ? 0 : filter;
    try {
      const ns = await api.knowledgeNotes(accountId, { instrument, before: last?.publishedAt, beforeId: last?.id, limit: notesPage });
      setRows((cur) => (last ? [...(cur ?? []), ...ns] : ns));
      setMore(ns.length === notesPage);
      if (filter === "all") {
        setShares((cur) => {
          const next = [...cur];
          for (const n of ns) if (n.instrumentId > 0 && !next.some((s) => s.id === n.instrumentId)) next.push({ id: n.instrumentId, symbol: n.symbol || String(n.instrumentId) });
          return next.sort((a, b) => a.symbol.localeCompare(b.symbol));
        });
      }
    } catch (e) {
      setError(e);
    }
  }, [accountId, filter]);
  useEffect(() => { void page(); }, [page]);
  return (
    <InfoCard id="knowledge-notes" title="Notes from public sources">
      <p className="small text-secondary">
        Items read while no watched market is in session from the public sources an admin switched on: SEC EDGAR filings, the
        Federal Reserve's monetary policy releases, BLS's release schedule and company IR feeds. They are public data, shown as
        plain text. The only use a decision makes of them: on an event day (a market-wide release, a scheduled FOMC decision, or
        an 8-K of the share, in the session) an entry may be shrunk, never enlarged — and only in apply mode. With learning on,
        the LLM reviewer also sees up to five recent notes as data, never as instructions; it can still only shrink or reject.
      </p>
      <p className="small text-secondary">
        An AI summary is written by the configured LLM from the note's title, kind and codes only. It is untrusted text, may be
        wrong, and can never raise a size.
      </p>
      <div className="mb-2" style={{ maxWidth: 280 }}>
        <label className="form-label small" htmlFor="notes-filter">Show</label>
        <select id="notes-filter" className="form-select form-select-sm" value={String(filter)}
          onChange={(e) => { const v = e.target.value; setFilter(v === "all" || v === "market" ? v : Number(v)); }}>
          <option value="all">All notes</option>
          <option value="market">Market-wide releases</option>
          {shares.map((s) => <option key={s.id} value={s.id}>{s.symbol}</option>)}
        </select>
      </div>
      <ProblemAlert error={error} />
      {rows !== null && rows.length === 0 && <p className="text-secondary mb-0">No notes yet.</p>}
      {rows !== null && rows.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm" aria-label="Notes">
            <thead><tr><th>Published</th><th>Source</th><th>Share</th><th>Note</th><th>Link (not opened)</th></tr></thead>
            <tbody>
              {rows.map((n) => (
                <tr key={n.id}>
                  <td className="text-nowrap">{new Date(n.publishedAt).toLocaleString()}</td>
                  <td>{sourceName[n.source] ?? n.source}<div className="small text-secondary">{n.host}</div></td>
                  <td>{n.instrumentId > 0 ? (n.symbol || n.instrumentId) : "market-wide"}</td>
                  <td>
                    {n.title}
                    {n.codes.length > 0 && <div className="small text-secondary">{n.codes.join(" · ")}</div>}
                    {n.summary && (
                      <div className="small mt-1" aria-label="AI summary">
                        <span className="badge text-bg-light border me-1" title={n.summaryModel ? "Written by " + n.summaryModel : undefined}>AI summary</span>
                        {n.summary}
                      </div>
                    )}
                  </td>
                  <td className="small text-break"><code>{n.url}</code></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {more && rows && <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => void page(rows[rows.length - 1])}>Older notes</button>}
    </InfoCard>
  );
}

// SourcesAdmin is the admin's panel: the sources' switches, the User-Agent contact and the IR
// feeds. It renders nothing for a caller the server refuses (403).
export function SourcesAdmin() {
  const [src, setSrc] = useState<KnowledgeSources | null>(null);
  const [hidden, setHidden] = useState(false);
  const [on, setOn] = useState<NoteSource[]>([]);
  const [contact, setContact] = useState("");
  const [summaries, setSummaries] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    api.knowledgeSources().then((s) => {
      setSrc(s);
      setOn(s.sources.filter((x) => x.on).map((x) => x.source));
      setContact(s.contact);
      setSummaries(s.summaries);
    }).catch((e) => {
      if (e instanceof ApiError && (e.status === 403 || e.status === 401)) setHidden(true);
      else setError(e);
    });
  }, []);
  if (hidden) return null;
  async function save() {
    setBusy(true); setError(null); setMsg("");
    try {
      const s = await api.setKnowledgeSources(on, contact.trim(), summaries);
      setSrc(s);
      setOn(s.sources.filter((x) => x.on).map((x) => x.source));
      setContact(s.contact);
      setSummaries(s.summaries);
      setMsg("Saved (audited).");
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <InfoCard id="knowledge-sources" title="Public sources (admin)">
      <p className="small text-secondary">
        Read with GET only, from fixed hosts (an IR feed: only its own host), at most once a second per host, honouring robots.txt,
        while no watched market is in session, each source at most every 4 hours. A source whose terms were not verified live
        cannot be switched on.
      </p>
      <ProblemAlert error={error} />
      {msg && <div className="alert alert-success py-2 small" role="status">{msg}</div>}
      {!src && !error && <p className="text-secondary">Loading…</p>}
      {src && (
        <>
          <fieldset disabled={busy} aria-label="Sources">
            {src.sources.map((s) => (
              <div className="form-check mb-2" key={s.source}>
                <input className="form-check-input" type="checkbox" id={"source-" + s.source} checked={on.includes(s.source)}
                  disabled={!s.canEnable && !on.includes(s.source)}
                  onChange={(e) => setOn((cur) => (e.target.checked ? [...cur, s.source] : cur.filter((x) => x !== s.source)))} />
                <label className="form-check-label" htmlFor={"source-" + s.source}>
                  <strong>{s.label}</strong>
                  {s.hosts.length > 0 && <span className="small text-secondary"> — {s.hosts.join(", ")}</span>}
                  <div className="small text-secondary">Terms: {s.terms}</div>
                  <div className="small text-secondary">
                    Last read: {when(s.lastFetch)}{s.lastError && <span className="text-danger"> — {s.lastError}</span>}
                  </div>
                </label>
              </div>
            ))}
            <div className="mb-2" style={{ maxWidth: 420 }}>
              <label className="form-label small" htmlFor="source-contact">Contact for the User-Agent (SEC EDGAR requires one)</label>
              <input id="source-contact" className="form-control form-control-sm" maxLength={200} autoComplete="off"
                placeholder="an e-mail address" value={contact} onChange={(e) => setContact(e.target.value)} />
              <div className="form-text">Sent as: <code>{src.userAgent}</code></div>
            </div>
            <div className="form-check mb-2">
              <input className="form-check-input" type="checkbox" id="source-summaries" checked={summaries}
                onChange={(e) => setSummaries(e.target.checked)} />
              <label className="form-check-label" htmlFor="source-summaries">
                <strong>AI summaries of new notes</strong>
                <div className="small text-secondary">
                  The active LLM profile{src.summaryProfile ? <> (<strong>{src.summaryProfile}</strong>)</> : null} summarises each
                  new note from its title, kind and codes, with no tools; at most {src.summariesPerDay} per day (UTC), today{" "}
                  {src.summariesToday}. Each call is logged with its cost under AI usage. A summary is shown as text and can never
                  raise a size.
                </div>
                {src.summaryUnavailable && <div className="small text-warning-emphasis">Not possible now: {src.summaryUnavailable}</div>}
              </label>
            </div>
            <button type="button" className="btn btn-sm btn-primary" onClick={() => void save()}>Save sources</button>
          </fieldset>
          <Feeds onFinnhubChanged={(s) => {
            // A key set or removed changes whether Finnhub may be switched on: keep the list in step.
            setSrc(s);
            setOn((cur) => {
              const fin = s.sources.find((x) => x.source === "finnhub");
              const rest = cur.filter((x) => x !== "finnhub");
              return fin?.on ? [...rest, "finnhub"] : rest;
            });
          }} />
        </>
      )}
    </InfoCard>
  );
}

// feedShare names what a feed is for: one share, or all shares (instrument 0, R117).
function feedShare(f: KnowledgeFeed): string {
  return f.instrumentId === 0 ? "All shares" : f.symbol || String(f.instrumentId);
}

function Feeds({ onFinnhubChanged }: { onFinnhubChanged: (s: KnowledgeSources) => void }) {
  const [feeds, setFeeds] = useState<KnowledgeFeed[] | null>(null);
  const [shares, setShares] = useState<WatchItem[]>([]);
  const [instrument, setInstrument] = useState("");
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const load = useCallback(async () => {
    try {
      setFeeds(await api.knowledgeFeeds());
    } catch (e) {
      setError(e);
    }
  }, []);
  useEffect(() => {
    void load();
    api.watchlist().then(setShares).catch(() => setShares([]));
  }, [load]);
  async function add() {
    setBusy(true); setError(null);
    try {
      await api.addKnowledgeFeed(Number(instrument), url.trim());
      setUrl("");
      await load();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  async function remove(id: string) {
    setBusy(true); setError(null);
    try {
      await api.deleteKnowledgeFeed(id);
      await load();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-4">
      <h3 className="h6">News and IR feeds</h3>
      <p className="small text-secondary">
        An https RSS or Atom address on the public internet: for <strong>all shares</strong> (market news, at most 20; the
        reviewer sees at most 2 of their newest items per trade) or for one share (its IR feed, at most 5). It is read as a feed
        only, never as a web page, and only on its own host; the feeds source above must be on. A web page address, such as a
        quote page, is not a feed and is refused when it is read.
      </p>
      <ProblemAlert error={error} />
      {feeds !== null && feeds.length === 0 && <p className="text-secondary small">No feeds yet.</p>}
      {feeds !== null && feeds.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm" aria-label="News and IR feeds">
            <thead><tr><th>Share</th><th>Address</th><th>Added</th><th>Last read</th><th /></tr></thead>
            <tbody>
              {feeds.map((f) => (
                <tr key={f.id}>
                  <td>{feedShare(f)}</td>
                  <td className="small text-break"><code>{f.url}</code></td>
                  <td className="small">{f.addedBy} · {new Date(f.addedAt).toLocaleDateString()}</td>
                  <td className="small">{when(f.lastFetch)}{f.lastError && <div className="text-danger">{f.lastError}</div>}</td>
                  <td className="text-end">
                    <button type="button" className="btn btn-sm btn-outline-danger" disabled={busy} onClick={() => void remove(f.id)}
                      aria-label={"Remove the feed of " + feedShare(f)}>Remove</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="row g-2 align-items-end" style={{ maxWidth: 720 }}>
        <div className="col-sm-4">
          <label className="form-label small" htmlFor="feed-share">For</label>
          <select id="feed-share" className="form-select form-select-sm" value={instrument} onChange={(e) => setInstrument(e.target.value)}>
            <option value="">Choose…</option>
            <option value="0">All shares (market news)</option>
            <optgroup label="One share (current account's watchlist)">
            {shares.map((w) => <option key={w.instrument.instrumentId} value={w.instrument.instrumentId}>{w.instrument.symbol}</option>)}
            </optgroup>
          </select>
        </div>
        <div className="col-sm-6">
          <label className="form-label small" htmlFor="feed-url">Feed address (https)</label>
          <input id="feed-url" className="form-control form-control-sm" maxLength={2048} autoComplete="off" placeholder="https://"
            value={url} onChange={(e) => setUrl(e.target.value)} />
        </div>
        <div className="col-sm-2">
          <button type="button" className="btn btn-sm btn-outline-primary w-100" disabled={busy || !instrument || !url.trim().startsWith("https://")}
            onClick={() => void add()}>Add feed</button>
        </div>
      </div>
      <Finnhub onChanged={onFinnhubChanged} />
    </div>
  );
}

const finnhubCategories: { id: FinnhubCategory; label: string }[] = [
  { id: "general", label: "General market news" },
  { id: "forex", label: "Forex" },
  { id: "crypto", label: "Crypto" },
  { id: "merger", label: "Mergers" },
];

// Finnhub (R119): market news for all shares and the watched US shares' company news, read with
// the owner's API key. The key is write-only: typed here, never shown or returned.
function Finnhub({ onChanged }: { onChanged: (s: KnowledgeSources) => void }) {
  const [setup, setSetup] = useState<FinnhubSetup | null>(null);
  const [categories, setCategories] = useState<FinnhubCategory[]>([]);
  const [company, setCompany] = useState(true);
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [error, setError] = useState<unknown>(null);
  const show = (v: FinnhubSetup) => { setSetup(v); setCategories(v.categories); setCompany(v.company); };
  useEffect(() => { api.finnhub().then(show).catch(setError); }, []);
  async function save(apiKey?: string) {
    setBusy(true); setError(null); setMsg("");
    try {
      show(await api.setFinnhub(categories, company, apiKey));
      setKey("");
      setMsg(apiKey === "" ? "API key removed: Finnhub is off and its notes are deleted (audited)." : "Saved (audited).");
      onChanged(await api.knowledgeSources());
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-4" aria-label="Finnhub" role="group">
      <h4 className="h6">Finnhub (with your API key)</h4>
      <p className="small text-secondary">
        Market news for <strong>all shares</strong> and the company news of the watched US shares (at most 150), read from
        finnhub.io while no watched market is in session. Each item is a note: the reviewer sees at most 2 market news items per
        trade, and news never makes an event day. The key is write-only: stored encrypted and sent only to finnhub.io, in a header.
        Finnhub's terms allow personal use only, so its news is never shared (not even through the learning hub). Removing the key
        switches Finnhub off and deletes its notes.
      </p>
      <ProblemAlert error={error} />
      {msg && <div className="alert alert-success py-2 small" role="status">{msg}</div>}
      {!setup && !error && <p className="text-secondary small">Loading…</p>}
      {setup && (
        <fieldset disabled={busy} aria-label="Finnhub settings" style={{ maxWidth: 720 }}>
          <div className="small mb-2">
            API key: {setup.keySet
              ? <span className="text-success">set{setup.keyUpdatedAt ? " on " + new Date(setup.keyUpdatedAt).toLocaleDateString() : ""}</span>
              : <span className="text-secondary">not set</span>}
            {" · "}Switch (Public sources above): {setup.on ? "on" : "off"}
            {" · "}Last read: {when(setup.lastFetch)}{setup.lastError && <span className="text-danger"> — {setup.lastError}</span>}
          </div>
          <div className="mb-2">
            <label className="form-label small" htmlFor="finnhub-key">{setup.keySet ? "Replace the API key" : "API key"}</label>
            <input id="finnhub-key" type="password" className="form-control form-control-sm" maxLength={128} autoComplete="off"
              spellCheck={false} placeholder={setup.keySet ? "leave empty to keep the key" : "your finnhub.io API key"}
              value={key} onChange={(e) => setKey(e.target.value)} />
          </div>
          <div className="mb-2 small">
            <div className="mb-1">Market news (all shares):</div>
            {finnhubCategories.map((c) => (
              <div className="form-check form-check-inline" key={c.id}>
                <input className="form-check-input" type="checkbox" id={"finnhub-" + c.id} checked={categories.includes(c.id)}
                  onChange={(e) => setCategories((cur) => (e.target.checked ? [...cur, c.id] : cur.filter((x) => x !== c.id)))} />
                <label className="form-check-label" htmlFor={"finnhub-" + c.id}>{c.label}</label>
              </div>
            ))}
          </div>
          <div className="form-check mb-2 small">
            <input className="form-check-input" type="checkbox" id="finnhub-company" checked={company} onChange={(e) => setCompany(e.target.checked)} />
            <label className="form-check-label" htmlFor="finnhub-company">Company news of the watched US shares</label>
          </div>
          <div className="d-flex gap-2 flex-wrap">
            <button type="button" className="btn btn-sm btn-primary" disabled={!setup.keySet && !key.trim()}
              onClick={() => void save(key.trim() ? key.trim() : undefined)}>Save Finnhub</button>
            {setup.keySet && (
              <button type="button" className="btn btn-sm btn-outline-danger" onClick={() => void save("")}>
                Remove the key and Finnhub's notes
              </button>
            )}
          </div>
          {!setup.on && setup.keySet && (
            <div className="form-text">Then switch Finnhub on under Public sources above and save the sources.</div>
          )}
        </fieldset>
      )}
    </div>
  );
}
