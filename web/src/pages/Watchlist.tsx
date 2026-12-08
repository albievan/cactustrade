import { useCallback, useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import {
  amount, api, errorText, platformLabel, WATCHLIST_EXPORT_URL, type Account, type AskJob, type Instrument, type Quote, type Theme, type ThemeProposals, type WatchHolding,
  type PlatformWatchlist, type WatchItem, type WatchlistCopyJob, type WatchlistCount, type WatchlistImportResult, type WatchlistOverview,
} from "../lib/api";
import { useSession } from "../lib/session";
import { useMode, useRefreshMode } from "../lib/mode";
import { usePref } from "../lib/prefs";
import { NeedAccount } from "../components/NeedAccount";
import { StrategyCard } from "../components/StrategyCard";
import { ProblemAlert } from "../components/ProblemAlert";
import { ResearchCard } from "../components/ResearchCard";
import { indent, themeDescendants, themeTree } from "../lib/themeTree";
import { ConfirmDialog } from "../components/ConfirmDialog";

const QUOTE_REFRESH_MS = 15_000; // 4 calls a minute: well inside eToro's market-data quota
const ASK_POLL_MS = 3_000; // a running question is read again this often (R66)
const MAX_FILE_BYTES = 1 << 20; // the server refuses bigger files too (R27)
const COPY_POLL_MS = 2_000; // a running copy is read again this often (R80)
const COPY_SHOWN_MS = 60 * 60_000; // a finished copy is shown for an hour after it ended

// EXCHANGES names a market for people (NYSE stands for NYSE and NASDAQ: same hours).
const EXCHANGES: Record<string, string> = { LSE: "LSE", NYSE: "NYSE / NASDAQ", ASX: "ASX" };

// Filter is the theme filter: every share, one theme's (by id), or those without a theme.
type Filter = { kind: "all" } | { kind: "none" } | { kind: "theme"; id: string };
const ALL: Filter = { kind: "all" };
const isFilter = (v: unknown) => {
  const f = v as { kind?: unknown; id?: unknown } | null;
  return !!f && (f.kind === "all" || f.kind === "none" || (f.kind === "theme" && typeof f.id === "string"));
};

// The instruments the agent may trade. Adding asks eToro whether the share can be bought as a
// real share, long, at leverage 1; anything else is refused with eToro's reason. Themes,
// auto-assign, the JSON file and the holdings (R27) are decided by the server: canEdit comes
// from it, and the page only shows what it answers.
export function Watchlist() {
  const { can } = useSession();
  const status = useMode();
  const access = status?.account?.access;
  const admin = can("agent.control") && (access === "trade" || access === "owner");
  const [items, setItems] = useState<WatchItem[]>([]);
  const [themes, setThemes] = useState<Theme[]>([]);
  const [overview, setOverview] = useState<WatchlistOverview | null>(null);
  const [quotes, setQuotes] = useState<Record<number, Quote>>({});
  // R50: the theme filter is the user's preference; a theme that is gone shows every share
  const [savedFilter, setFilter] = usePref<Filter>("watchlist.themeFilter", ALL, isFilter);
  const [proposals, setProposals] = useState<ThemeProposals | null>(null);
  const [imported, setImported] = useState<WatchlistImportResult | null>(null);
  const [platformLists, setPlatformLists] = useState<PlatformWatchlist[] | null>(null);
  const [copySources, setCopySources] = useState<Account[] | null>(null); // R78: "copy from another account" is open
  // R80: the copy runs on the server; the page follows the latest one, also after coming back
  const [copyJob, setCopyJob] = useState<WatchlistCopyJob | null>(null);
  const [copyDismissed, setCopyDismissed] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [loaded, setLoaded] = useState(false);
  const [confirming, setConfirming] = useState<WatchItem | null>(null);
  const [removing, setRemoving] = useState<WatchItem | null>(null); // R69: removal asks first
  const load = useCallback(() => {
    api.watchlist().then((ws) => { setItems(ws); setLoaded(true); }).catch(setError);
    api.themes().then(setThemes).catch(() => undefined);
    api.watchlistOverview().then(setOverview).catch(() => undefined);
  }, []);
  const accountId = status?.account?.id;
  useEffect(() => { if (accountId) load(); }, [load, accountId]);
  useEffect(() => {
    if (!accountId) return;
    let stop = false;
    const read = () => api.copyJobs().then((js) => {
      if (stop) return;
      const j = js[0] ?? null;
      setCopyJob((prev) => {
        if (prev?.state === "running" && j?.id === prev.id && j.state !== "running") load(); // it just ended
        return j;
      });
    }).catch(() => undefined);
    void read();
    const t = window.setInterval(read, COPY_POLL_MS);
    return () => { stop = true; window.clearInterval(t); };
  }, [accountId, load]);
  const showCopy = !!copyJob && copyJob.id !== copyDismissed &&
    (copyJob.state === "running" || Date.now() - new Date(copyJob.finishedAt ?? copyJob.startedAt).getTime() < COPY_SHOWN_MS);
  useEffect(() => {
    if (items.length === 0) return;
    const tick = () =>
      api.watchlistQuotes()
        .then((qs) => setQuotes(Object.fromEntries(qs.map((q) => [q.instrumentId, q]))))
        .catch(() => undefined);
    tick();
    const t = window.setInterval(tick, QUOTE_REFRESH_MS);
    return () => window.clearInterval(t);
  }, [items]);
  const canEdit = overview?.canEdit === true;
  async function run(f: () => Promise<void>) {
    setBusy(true);
    setError("");
    try { await f(); } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function remove(id: number) {
    await run(async () => {
      try { await api.removeFromWatchlist(id); } finally { setRemoving(null); load(); }
    });
  }
  async function confirmMatch(id: number) {
    await run(async () => { await api.confirmBrokerMatch(id); setConfirming(null); load(); });
  }
  async function assign(pairs: { instrumentId: number; themeId: string }[]) {
    await run(async () => { await api.assignThemes(pairs); load(); });
  }
  // R60: put a share into the theme of that name; a theme that does not exist yet is created
  // first, holding the share (a theme needs search words, an industry or shares).
  async function assignNamed(instrumentId: number, name: string) {
    await run(async () => {
      let t = themes.find((x) => x.name.trim().toLowerCase() === name.trim().toLowerCase());
      if (!t) t = await api.createTheme({ name: name.trim(), keywords: [], industryId: 0, enabled: true, instruments: [instrumentId] });
      await api.assignThemes([{ instrumentId, themeId: t.id }]);
      load();
    });
  }
  if (status && !status.account) return <><h1 className="h3">Watchlist</h1><NeedAccount /></>;
  const t212 = status?.account?.platform === "trading212";
  const owner = access === "owner";
  const cur = overview?.holdings.currency;
  const themeName = (id?: string) => themes.find((t) => t.id === id)?.name;
  const filter: Filter = savedFilter.kind === "theme" && !themes.some((t) => t.id === savedFilter.id) ? ALL : savedFilter;
  // R68: a theme's filter shows its sub-themes' shares too
  const inFilter = filter.kind === "theme" ? new Set([filter.id, ...themeDescendants(themes, filter.id)]) : null;
  const shown = items.filter((w) => {
    switch (filter.kind) {
      case "all": return true;
      case "none": return !w.themeId;
      default: return !!w.themeId && !!inFilter?.has(w.themeId);
    }
  });
  return (
    <>
      <h1 className="h3">Watchlist</h1>
      <p className="text-secondary">
        Shares the agent may trade: London (LSE), New York (NYSE / NASDAQ) and Sydney (ASX) only, bought as the real share at leverage 1.
        A search looks on all three: “BHP” also finds BHP.L and BHP.ASX.
      </p>
      <ProblemAlert error={error} />
      {t212 && (
        <p className="small text-secondary">
          Trading 212 practice account: a share is added only when it matches exactly one Trading 212 instrument (market, symbol,
          currency and type); its owner then confirms the match once, having checked both names and the ISIN. Prices and signals
          come from eToro (the account's price source); orders go to Trading 212.
        </p>
      )}
      {removing && (
        <ConfirmDialog title={`Remove ${removing.instrument.symbol} from the watchlist?`} confirmLabel="Remove" busyLabel="Removing…"
          icon="trash" busy={busy} onCancel={() => setRemoving(null)} onConfirm={() => remove(removing.instrument.instrumentId)}>
          <p className="mb-0">
            The agent stops looking at <strong>{removing.instrument.symbol}</strong> ({removing.instrument.name}) on this account.
 You can add it again at any time.
          </p>
        </ConfirmDialog>
      )}
      {confirming?.brokerMatch && (
        <ConfirmDialog title={`Confirm the Trading 212 match of ${confirming.instrument.symbol}`} confirmLabel="Confirm the match"
          busyLabel="Confirming…" variant="primary" icon="link-45deg" busy={busy} onCancel={() => setConfirming(null)}
          onConfirm={() => confirmMatch(confirming.instrument.instrumentId)}>
          <dl className="row small mb-0">
            <dt className="col-4">eToro</dt><dd className="col-8">{confirming.instrument.symbol} · {confirming.instrument.name}</dd>
            <dt className="col-4">Trading 212</dt><dd className="col-8">{confirming.brokerMatch.ticker} · {confirming.brokerMatch.name ?? "—"}</dd>
            <dt className="col-4">ISIN</dt><dd className="col-8"><code>{confirming.brokerMatch.isin || "—"}</code></dd>
            <dt className="col-4">Currency</dt><dd className="col-8">{confirming.brokerMatch.currency ?? "—"}</dd>
          </dl>
          <p className="small mt-2 mb-0">Confirm only when both are the same company and listing. Nothing is traded in it until you do.</p>
        </ConfirmDialog>
      )}
      {admin && (
        <AddInstrument items={items} themes={themes} canTheme={canEdit} busy={busy} onAdded={load}
          onTheme={(id, themeId) => void assign([{ instrumentId: id, themeId }])} onNewTheme={(id, name) => void assignNamed(id, name)} />
      )}
      {accountId && <ResearchCard accountId={accountId} onChanged={load} />}
      {accountId && <StrategyCard key={accountId + ":" + items.length} />}
      <div className="d-flex flex-wrap align-items-center gap-2 mb-3">
        {items.length > 0 && <ThemeFilter themes={themes} filter={filter} onChange={setFilter} />}
        {canEdit && (
          <div className="btn-group btn-group-sm ms-auto" role="group" aria-label="Watchlist tools">
            <button type="button" className="btn btn-outline-secondary" title="Auto-assign themes" aria-label="Auto-assign themes"
              disabled={busy || items.length === 0} onClick={() => void run(async () => { setProposals(await api.themeProposals()); })}>
              <i className="bi bi-magic" />
            </button>
            <a className="btn btn-outline-secondary" href={WATCHLIST_EXPORT_URL} download
              title="Download the watchlist and themes (one JSON file)" aria-label="Download the watchlist and themes (one JSON file)">
              <i className="bi bi-download" />
            </a>
            <button type="button" className="btn btn-outline-secondary" title="Copy the watchlist and themes from another account"
              aria-label="Copy the watchlist and themes from another account" disabled={busy}
              onClick={() => void run(async () => {
                setImported(null);
                setCopySources((await api.accounts()).filter((a) => a.id !== accountId));
              })}>
              <i className="bi bi-files" />
            </button>
            <button type="button" className="btn btn-outline-secondary" title="Import a watchlist from eToro"
              aria-label="Import a watchlist from eToro" disabled={busy}
              onClick={() => void run(async () => { setImported(null); setPlatformLists(await api.platformWatchlists()); })}>
              <i className="bi bi-cloud-download" />
            </button>
            <ImportButton disabled={busy} onPicked={(file) => void run(async () => {
              setImported(null);
              setImported(await api.importWatchlist(file));
              load();
            })} onError={setError} />
          </div>
        )}
      </div>
      {copySources && (
        <CopyFromAccount sources={copySources} into={status?.account?.name ?? "this account"} busy={busy} onClose={() => setCopySources(null)}
          onCopy={(id) => void run(async () => {
            setImported(null);
            setCopyJob(await api.copyWatchlist(id));
            setCopySources(null);
          })} />
      )}
      {showCopy && copyJob && <CopyProgress job={copyJob} onClose={() => setCopyDismissed(copyJob.id)} />}
      {platformLists && (
        <PlatformImport lists={platformLists} busy={busy} onClose={() => setPlatformLists(null)}
          onImport={(id) => void run(async () => {
            setImported(await api.importPlatformWatchlist(id));
            setPlatformLists(null);
            load();
          })} />
      )}
      {imported && <ImportResult result={imported} onClose={() => setImported(null)} />}
      {proposals && (
        <Proposals proposals={proposals} busy={busy} onClose={() => setProposals(null)}
          onAccept={async (ps) => {
            await assign(ps.map((p) => ({ instrumentId: p.instrumentId, themeId: p.themeId })));
            const left = proposals.proposals.filter((p) => !ps.includes(p));
            setProposals(left.length > 0 || proposals.unmatched.length > 0 ? { ...proposals, proposals: left } : null);
          }} />
      )}
      {overview && items.length > 0 && <HoldingsSummary overview={overview} />}
      {items.length === 0 ? (
        loaded && status?.account && <EmptyWatchlist accountName={status.account.name} />
      ) : (
        <div className="table-responsive">
          <table className="table align-middle">
            <thead><tr>
              <th>Symbol</th><th>Name</th><th>Exchange</th><th className="text-end">Bid</th><th className="text-end">Ask</th>
              <th>{t212 ? "Trading 212" : "Eligibility"}</th><th>Theme</th><th>Holding</th>{admin && <th />}
            </tr></thead>
            <tbody>
              {shown.map((w) => {
                const q = quotes[w.instrument.instrumentId];
                return (
                  <tr key={w.instrument.instrumentId}>
                    <td><span className="fw-semibold">{w.instrument.symbol}</span> <OriginBadge item={w} /></td>
                    <td>{w.instrument.name}</td>
                    <td><ExchangeBadge market={w.instrument.market} /></td>
                    <td className="text-end">{q?.bid ?? "—"}</td>
                    <td className="text-end">{q?.ask ?? "—"}{q?.delayed && <span className="badge text-bg-secondary ms-1">delayed</span>}</td>
                    <td className="small">
                      {w.brokerMatch ? (
                        <MatchCell item={w} canConfirm={owner} busy={busy} onConfirm={() => setConfirming(w)} />
                      ) : (
                        <>
                          {w.eligibility.realLong ? <span className="text-success"><i className="bi bi-check-circle me-1" />real share x1</span> : <span className="text-danger">{w.eligibility.reason}</span>}
                          {w.eligibility.checkedAt && <div className="text-secondary">checked {new Date(w.eligibility.checkedAt).toLocaleDateString()}</div>}
                        </>
                      )}
                    </td>
                    <td>
                      {canEdit ? (
                        <ThemePicker symbol={w.instrument.symbol} value={w.themeId ?? ""} themes={themes} busy={busy}
                          onPick={(themeId) => void assign([{ instrumentId: w.instrument.instrumentId, themeId }])}
                          onNew={(name) => void assignNamed(w.instrument.instrumentId, name)} />
                      ) : (
                        <span className={w.themeId ? "" : "text-secondary"}>{themeName(w.themeId) ?? "—"}</span>
                      )}
                    </td>
                    <td className="small"><HoldingCell holding={w.holding} currency={cur} /></td>
                    {admin && <td className="text-end">
                      {/* the span carries the reason as a tooltip: a disabled button shows none */}
                      <span title={w.inUse ? `Cannot be removed now: ${w.inUse}` : `Remove ${w.instrument.symbol}`}>
                        <button className="btn btn-sm btn-outline-danger" aria-label={`Remove ${w.instrument.symbol}`} disabled={busy || !!w.inUse}
                          onClick={() => setRemoving(w)}><i className={"bi " + (w.inUse ? "bi-lock" : "bi-trash")} /></button>
                      </span>
                    </td>}
                  </tr>
                );
              })}
            </tbody>
          </table>
          {shown.length === 0 && <p className="text-secondary">No share matches this filter.</p>}
        </div>
      )}
    </>
  );
}

// ThemeFilter: compact toggle chips "All", one per theme, "No theme".
function ThemeFilter({ themes, filter, onChange }: { themes: Theme[]; filter: Filter; onChange: (f: Filter) => void }) {
  const chip = (label: string, f: Filter, pressed: boolean, depth = 0) => (
    <button key={label + (f.kind === "theme" ? f.id : "")} type="button" aria-pressed={pressed}
      title={`Show ${label === "All" ? "every share" : label}${depth > 0 || (f.kind === "theme" && themes.some((t) => t.parentId === f.id)) ? " and its sub-themes" : ""}`}
      className={"btn btn-sm rounded-pill " + (pressed ? "btn-primary" : "btn-outline-secondary")} onClick={() => onChange(f)}>
      {depth > 0 && <i className="bi bi-arrow-return-right me-1 opacity-75" aria-hidden="true" />}{label}
    </button>
  );
  return (
    <div className="d-flex flex-wrap gap-1" role="group" aria-label="Filter by theme">
      {chip("All", { kind: "all" }, filter.kind === "all")}
      {themeTree(themes).map(({ theme: t, depth }) => chip(t.name, { kind: "theme", id: t.id }, filter.kind === "theme" && filter.id === t.id, depth))}
      {chip("No theme", { kind: "none" }, filter.kind === "none")}
    </div>
  );
}

// ORIGINS says who put a share on the watchlist, from the server's origin (R29).
const ORIGINS: Record<WatchItem["origin"], { label: string; cls: string }> = {
  user: { label: "you", cls: "text-bg-light border" },
  scanner: { label: "scanner", cls: "text-bg-secondary" },
  research: { label: "research", cls: "text-bg-info" },
};

function OriginBadge({ item }: { item: WatchItem }) {
  const o = ORIGINS[item.origin] ?? ORIGINS.user;
  const who = item.origin === "user" ? item.addedBy : item.origin === "research" ? "web research" : "the scanner";
  return <span className={`badge ${o.cls}`} title={`Added by ${who} on ${new Date(item.addedAt).toLocaleDateString()}`}>{o.label}</span>;
}

function ExchangeBadge({ market }: { market?: string }) {
  if (!market) return <span className="text-secondary">—</span>;
  return <span className="badge text-bg-light border" title={`Listed on ${EXCHANGES[market] ?? market}`}>{EXCHANGES[market] ?? market}</span>;
}

// whoOpened says who opened a holding's positions, as the server counted them.
function whoOpened(h: WatchHolding): string {
  if (h.ours === 0) return "yours";
  return h.ours === h.positions ? "cactusTrade" : "mixed";
}

// MatchCell shows a share's Trading 212 match (D42): ticker, ISIN, whether it is confirmed, and
// the owner's Confirm button while it is not.
function MatchCell({ item: w, canConfirm, busy, onConfirm }: { item: WatchItem; canConfirm: boolean; busy: boolean; onConfirm: () => void }) {
  const m = w.brokerMatch;
  if (!m) return null;
  return (
    <div aria-label={`Trading 212 match of ${w.instrument.symbol}`}>
      <div><span className="fw-semibold">{m.ticker}</span> <code className="text-secondary">{m.isin}</code></div>
      {m.status === "confirmed" && <span className="text-success"><i className="bi bi-check-circle me-1" />confirmed</span>}
      {m.status === "unusable" && <span className="text-danger">{m.reason}</span>}
      {m.status === "unconfirmed" && (
        <div className="d-flex align-items-center gap-1">
          <span className="badge text-bg-warning">not confirmed</span>
          {canConfirm && (
            <button type="button" className="btn btn-sm btn-outline-primary py-0" disabled={busy} onClick={onConfirm}
              aria-label={`Confirm the Trading 212 match of ${w.instrument.symbol}`}>Confirm</button>
          )}
        </div>
      )}
    </div>
  );
}

function HoldingCell({ holding: h, currency: cur }: { holding?: WatchHolding; currency?: string }) {
  if (!h) return <span className="text-secondary">—</span>;
  return (
    <div aria-label={`Holding of ${h.symbol}`}>
      <div>{h.units} sh · {amount(h.valueCents, cur)}</div>
      <div className={h.pnlCents < 0 ? "text-danger" : h.pnlCents > 0 ? "text-success" : "text-secondary"}>P&amp;L {amount(h.pnlCents, cur)}</div>
      <span className={"badge " + (h.ours > 0 ? "text-bg-info" : "text-bg-secondary")}
        title={`${h.positions} position(s), ${h.ours} opened by cactusTrade`}>{whoOpened(h)}</span>
      {h.shorts > 0 && <span className="badge text-bg-warning ms-1">short</span>}
    </div>
  );
}

// HoldingsSummary: what the account holds on watchlist shares, and what it holds elsewhere.
function HoldingsSummary({ overview }: { overview: WatchlistOverview }) {
  const h = overview.holdings;
  const cur = h.currency;
  return (
    <div className="card mb-3" aria-label="Holdings">
      <div className="card-body py-2">
        <div className="d-flex flex-wrap align-items-center gap-2">
          <span className="fw-semibold">Holdings</span>
          {h.known ? (
            <>
              <span>{amount(h.watchlistValueCents, cur)} on watchlist shares ({h.watchlistPositions} position{h.watchlistPositions === 1 ? "" : "s"}, P&amp;L {amount(h.watchlistPnlCents, cur)})</span>
              {h.stale && <span className="badge text-bg-warning" title={h.asOf ? `read ${new Date(h.asOf).toLocaleTimeString()}` : undefined}>stale</span>}
            </>
          ) : (
            <span className="text-secondary">not known: {h.error ?? "no portfolio read yet"}</span>
          )}
        </div>
        {h.known && h.notOnWatchlist.length > 0 && (
          <div className="small mt-1" aria-label="Held but not on the watchlist">
            <span className="text-secondary me-1">Held, not on the watchlist:</span>
            {h.notOnWatchlist.map((x) => (
              <span key={x.instrumentId} className="ticker-chip me-1" title={`${x.name || x.symbol} · ${x.positions} position(s), ${whoOpened(x)}`}>
                <strong>{x.symbol}</strong> {x.units} sh · {amount(x.valueCents, cur)}
                {x.market && <span className="opacity-75"> · {EXCHANGES[x.market] ?? x.market}</span>}
              </span>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

// readText reads a picked file as text (FileReader: every browser, and the test DOM).
function readText(f: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(r.error ?? new Error("read failed"));
    r.readAsText(f);
  });
}

// CopyFromAccount picks another account (any platform) whose watchlist and themes are merged
// into the current account (R78). The server checks every share for this account's platform.
function CopyFromAccount({ sources, into, busy, onCopy, onClose }: {
  sources: Account[]; into: string; busy: boolean; onCopy: (id: string) => void; onClose: () => void;
}) {
  const [from, setFrom] = useState(sources[0]?.id ?? "");
  const label = (a: Account) => `${a.mode === "real" ? "REAL" : "demo"} · ${platformLabel[a.platform ?? "etoro"]} · ${a.name}`;
  return (
    <div className="card mb-3" aria-label="Copy from another account"><div className="card-body py-2">
      <div className="d-flex align-items-center mb-2">
        <strong className="me-auto">Copy the watchlist and themes from another account</strong>
        <button type="button" className="btn-close" aria-label="Close" onClick={onClose} />
      </div>
      {sources.length === 0 ? <p className="text-secondary small mb-0">You have no other account to copy from.</p> : (
        <form className="d-flex flex-wrap align-items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (from) onCopy(from); }}>
          <div className="flex-grow-1" style={{ minWidth: "14rem" }}>
            <label className="form-label small mb-1" htmlFor="copy-from">From</label>
            <select id="copy-from" className="form-select form-select-sm" value={from} onChange={(e) => setFrom(e.target.value)}>
              {sources.map((a) => <option key={a.id} value={a.id}>{label(a)}</option>)}
            </select>
          </div>
          <button className="btn btn-sm btn-success" disabled={busy || !from}>Copy into {into}</button>
          <div className="form-text w-100 mt-0">
            Shares and themes are added to what is already here, nothing is removed. Each share is checked for this account
            (on Trading 212 it needs its match, which you confirm); refused ones are listed. Copying again changes nothing.
          </div>
        </form>
      )}
    </div></div>
  );
}

// CopyProgress follows a copy running on the server (R80): how far it got, then what it
// merged (the import report) or why it failed.
function CopyProgress({ job, onClose }: { job: WatchlistCopyJob; onClose: () => void }) {
  if (job.state === "running") {
    const pct = job.shares > 0 ? Math.round((job.checked / job.shares) * 100) : 0;
    return (
      <div className="card mb-3" role="status" aria-label="Copy in progress"><div className="card-body py-2">
        <div className="d-flex align-items-center gap-2 mb-2">
          <span className="spinner-border spinner-border-sm text-success" aria-hidden="true" />
          <strong className="me-auto">Copying the watchlist and themes from {job.fromName} into {job.intoName}</strong>
        </div>
        <div className="progress mb-1" role="progressbar" aria-label="Shares checked" aria-valuenow={job.checked} aria-valuemin={0} aria-valuemax={job.shares}>
          <div className="progress-bar bg-success" style={{ width: `${pct}%` }} />
        </div>
        <div className="small text-secondary">
          {job.checked} of {job.shares} shares checked. You can leave this page: the copy goes on, and its result shows here and in the notifications.
        </div>
      </div></div>
    );
  }
  return (
    <div aria-label="Copy result">
      {job.state === "failed" && (
        <div className="alert alert-warning d-flex align-items-start gap-2" role="alert">
          <div className="me-auto">Copying from {job.fromName} into {job.intoName} failed: {job.error}</div>
          <button type="button" className="btn-close" aria-label="Close" onClick={onClose} />
        </div>
      )}
      {job.state === "done" && job.result && <ImportResult result={job.result} onClose={onClose} />}
    </div>
  );
}

// ImportButton opens a JSON file and hands its parsed content on. The server checks it.
function ImportButton({ disabled, onPicked, onError }: { disabled: boolean; onPicked: (file: unknown) => void; onError: (e: unknown) => void }) {
  const input = useRef<HTMLInputElement>(null);
  async function picked(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (!f) return;
    if (f.size > MAX_FILE_BYTES) { onError("The file is larger than 1 MiB."); return; }
    let text: string;
    try {
      text = await readText(f);
    } catch {
      onError("The file could not be read.");
      return;
    }
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch {
      onError("The file is not JSON.");
      return;
    }
    onPicked(parsed);
  }
  return (
    <>
      <button type="button" className="btn btn-outline-secondary" title="Import a watchlist and themes file (JSON)" aria-label="Import a watchlist and themes file (JSON)"
        disabled={disabled} onClick={() => input.current?.click()}>
        <i className="bi bi-upload" />
      </button>
      <input ref={input} type="file" accept=".json,application/json" className="d-none" aria-label="Watchlist file" onChange={(e) => void picked(e)} />
    </>
  );
}

// PlatformImport lets the user pick one of their eToro watchlists to import (R46, D38). The
// server reads eToro (never writes) and checks every share like a hand add.
function PlatformImport({ lists, busy, onImport, onClose }: {
  lists: PlatformWatchlist[]; busy: boolean; onImport: (id: string) => void; onClose: () => void;
}) {
  const [id, setId] = useState(() => (lists.find((l) => l.isDefault) ?? lists[0])?.id ?? "");
  const picked = lists.find((l) => l.id === id);
  return (
    <div className="card mb-3" aria-label="Import from eToro"><div className="card-body py-2">
      <div className="d-flex align-items-center mb-2">
        <strong className="me-auto">Import a watchlist from eToro</strong>
        <button type="button" className="btn-close" aria-label="Close" onClick={onClose} />
      </div>
      {lists.length === 0 ? (
        <p className="small text-secondary mb-0">This account has no watchlists on eToro.</p>
      ) : (
        <>
          <div className="input-group input-group-sm" style={{ maxWidth: 480 }}>
            <select className="form-select" aria-label="eToro watchlist" value={id} onChange={(e) => setId(e.target.value)}>
              {lists.map((l) => <option key={l.id} value={l.id}>{l.name} ({l.shares} {l.shares === 1 ? "share" : "shares"})</option>)}
            </select>
            <button type="button" className="btn btn-primary" disabled={busy || !picked || picked.shares === 0} onClick={() => onImport(id)}>Import</button>
          </div>
          <div className="form-text">
            Each share is checked with eToro like adding by hand (exchange, eligibility); refused ones are listed, not added.
            {picked && picked.others > 0 && ` ${picked.others} people on this list are left out.`} Nothing changes on eToro.
          </div>
        </>
      )}
    </div></div>
  );
}

// ImportResult shows what the server merged, in the style of a ProblemAlert.
function ImportResult({ result: r, onClose }: { result: WatchlistImportResult; onClose: () => void }) {
  const problems = r.skipped.length + r.themesSkipped.length;
  const line = (label: string, xs: string[]) => xs.length > 0 && <li>{label}: {xs.join(", ")}</li>;
  return (
    <div className={`alert alert-${problems > 0 ? "warning" : "success"} d-flex gap-2`} role="status" aria-label="Import result">
      <div className="flex-grow-1">
        <strong>Imported:</strong> {r.added.length} share{r.added.length === 1 ? "" : "s"} added, {r.already.length} already there,{" "}
        {r.skipped.length} refused; themes {r.themesCreated.length} created, {r.themesUpdated.length} updated, {r.themesUnchanged.length} unchanged.
        <ul className="mb-0 small">
          {line("Added", r.added)}
          {line("Themes created", r.themesCreated)}
          {line("Themes updated", r.themesUpdated)}
          {r.skipped.map((s) => <li key={"s" + s.name + (s.instrumentId ?? "")}>Not added: <strong>{s.name}</strong> — {s.reason}</li>)}
          {r.themesSkipped.map((s) => <li key={"t" + s.name}>Theme not imported: <strong>{s.name}</strong> — {s.reason}</li>)}
          {r.notes.map((n) => <li key={"n" + n}>{n}</li>)}
        </ul>
      </div>
      <button type="button" className="btn-close" aria-label="Close the import result" onClick={onClose} />
    </div>
  );
}

// Proposals lists auto-assign's suggestions; nothing changes until one is accepted.
function Proposals({ proposals: ps, busy, onAccept, onClose }: {
  proposals: ThemeProposals; busy: boolean;
  onAccept: (ps: ThemeProposals["proposals"]) => Promise<void>; onClose: () => void;
}) {
  return (
    <div className="card mb-3" aria-label="Proposed themes">
      <div className="card-body">
        <div className="d-flex align-items-center gap-2 mb-2">
          <h2 className="h6 mb-0 me-auto">Proposed themes</h2>
          {ps.proposals.length > 0 && (
            <button type="button" className="btn btn-sm btn-success" disabled={busy} onClick={() => void onAccept(ps.proposals)}
              title="Accept every proposal" aria-label="Accept every proposal"><i className="bi bi-check2-all me-1" />Accept all</button>
          )}
          <button type="button" className="btn-close" aria-label="Close the proposals" onClick={onClose} />
        </div>
        {ps.proposals.length === 0 && <p className="text-secondary small mb-2">No share without a theme matches a theme.</p>}
        <ul className="list-group">
          {ps.proposals.map((p) => (
            <li key={p.instrumentId} className="list-group-item d-flex align-items-center gap-2">
              <button type="button" className="btn btn-sm btn-outline-success" disabled={busy} onClick={() => void onAccept([p])}
                title={`Put ${p.symbol} into ${p.themeName}`} aria-label={`Accept ${p.symbol} → ${p.themeName}`}><i className="bi bi-check-lg" /></button>
              <span className="fw-semibold">{p.symbol}</span><i className="bi bi-arrow-right" aria-hidden="true" /><span>{p.themeName}</span>
              <span className="small text-secondary ms-auto">score {p.score}: {p.reasons.join("; ")}</span>
            </li>
          ))}
        </ul>
        {ps.unmatched.length > 0 && <p className="small text-secondary mt-2 mb-0">No theme fits: {ps.unmatched.join(", ")}.</p>}
        {ps.notes.map((n) => <p key={n} className="small text-secondary mt-1 mb-0">{n}</p>)}
      </div>
    </div>
  );
}

// EmptyWatchlist says whose watchlist is empty (R25: a watchlist belongs to one eToro account)
// and names the caller's other accounts that do have shares, from the server's counts, with a
// button that switches to that account. Accounts the caller cannot see are never named.
function EmptyWatchlist({ accountName }: { accountName: string }) {
  const refreshMode = useRefreshMode();
  const [others, setOthers] = useState<WatchlistCount[]>([]);
  useEffect(() => {
    api.watchlistCounts().then((cs) => setOthers(cs.filter((c) => !c.current && c.count > 0))).catch(() => undefined);
  }, [accountName]);
  async function pick(id: string) {
    await api.setCurrentAccount(id);
    await refreshMode(); // the page reloads the new account's watchlist
  }
  return (
    <div className="card mb-3" aria-label="Empty watchlist">
      <div className="card-body">
        <p className="mb-2"><strong>{accountName}</strong> has no shares on its watchlist.</p>
        {others.length > 0 && (
          <p className="mb-2">
            Shares are on the watchlist of{" "}
            {others.map((c, i) => (
              <span key={c.account.id}>
                {i > 0 && ", "}
                <button type="button" className="btn btn-link p-0 align-baseline" title={`Switch to ${c.account.name}`} onClick={() => void pick(c.account.id)}>
                  {c.account.name}
                </button>{" "}
                ({c.count} {c.count === 1 ? "share" : "shares"})
              </span>
            ))}.
          </p>
        )}
        <p className="small text-secondary mb-0">
          Each eToro account has its own watchlist. An account another user owns appears here only after its owner shares it with you.
        </p>
      </div>
    </div>
  );
}

const NEW_THEME = "__new_theme__"; // not a theme id: those are UUIDs

// ThemePicker is a share's theme: none, an existing theme, or "New theme…", which asks for a
// name; the page then uses the theme of that name or creates it (R60).
function ThemePicker({ symbol, value, themes, busy, onPick, onNew }: {
  symbol: string; value: string; themes: Theme[]; busy: boolean; onPick: (themeId: string) => void; onNew: (name: string) => void;
}) {
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState("");
  const close = () => { setNaming(false); setName(""); };
  if (naming) {
    return (
      <form className="d-flex gap-1" onSubmit={(e) => { e.preventDefault(); if (name.trim()) { onNew(name.trim()); close(); } }}>
        <input className="form-control form-control-sm" aria-label={`New theme for ${symbol}`} placeholder="Theme name" maxLength={60}
          value={name} autoFocus onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === "Escape") close(); }} />
        <button className="btn btn-sm btn-primary" disabled={busy || !name.trim()} title={`Put ${symbol} into this theme`}
          aria-label={`Put ${symbol} into this theme`}><i className="bi bi-check-lg" /></button>
        <button type="button" className="btn btn-sm btn-outline-secondary" onClick={close} title="Cancel" aria-label="Cancel"><i className="bi bi-x-lg" /></button>
      </form>
    );
  }
  return (
    <select className="form-select form-select-sm" aria-label={`Theme for ${symbol}`} value={value} disabled={busy}
      onChange={(e) => (e.target.value === NEW_THEME ? setNaming(true) : onPick(e.target.value))}>
      <option value="">— none —</option>
      {themeTree(themes).map(({ theme: t, depth }) => <option key={t.id} value={t.id}>{indent(t.name, depth)}</option>)}
      <option value={NEW_THEME}>+ New theme…</option>
    </select>
  );
}

// AddInstrument searches eToro on every market (the server runs the searches, R60), or asks a
// plain-language question (R61: "the top 10 electric automotive companies", answered by the
// research LLM with web search), and adds a share. The results stay after an add, and a share
// already on the watchlist says so, with its theme picker when the user may set themes. The
// model's reasons and sources are untrusted text, shown as plain text (never links).
function AddInstrument({ items, themes, canTheme, busy: pageBusy, onAdded, onTheme, onNewTheme }: {
  items: WatchItem[]; themes: Theme[]; canTheme: boolean; busy: boolean; onAdded: () => void;
  onTheme: (instrumentId: number, themeId: string) => void; onNewTheme: (instrumentId: number, name: string) => void;
}) {
  const [q, setQ] = useState("");
  const [results, setResults] = useState<Instrument[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [adding, setAdding] = useState<number | null>(null);
  const [added, setAdded] = useState<number[]>([]); // until the reloaded watchlist has them
  // R66: the latest question runs in the background on the server; this page shows it,
  // also after the user comes back to it
  const [job, setJob] = useState<AskJob | null>(null);
  const asking = job?.state === "running";
  const answer = job && job.state !== "running" ? job.answer ?? null : null;
  const shownJob = useRef<string>("");
  const watched = new Map(items.map((w) => [w.instrument.instrumentId, w]));
  const why = new Map((answer?.shares ?? []).map((s) => [s.instrument.instrumentId, s]));
  async function search(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setResults(await api.searchInstruments(q));
      setJob(null);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  // the latest question when the page opens (it may have been asked before leaving it)
  useEffect(() => {
    api.askJobs().then((js) => { if (js[0]) setJob((cur) => cur ?? js[0]); }).catch(() => undefined);
  }, []);
  // while it runs, read it again every few seconds
  useEffect(() => {
    if (!job || job.state !== "running") return;
    const id = job.id;
    const t = window.setInterval(() => {
      if (document.hidden) return;
      api.askJobs().then((js) => { const j = js.find((x) => x.id === id); if (j) setJob(j); }).catch(() => undefined);
    }, ASK_POLL_MS);
    return () => window.clearInterval(t);
  }, [job]);
  // an ended question shows its answer once (a later search replaces it)
  useEffect(() => {
    if (!job || job.state === "running" || shownJob.current === job.id) return;
    shownJob.current = job.id;
    if (!q) setQ(job.question);
    setResults((job.answer?.shares ?? []).map((s) => s.instrument));
    if (job.state === "failed") setError(`The question could not be answered: ${job.answer?.error ?? "unknown error"}`);
  }, [job, q]);
  async function ask() {
    if (q.trim().length < 3) { setError("Ask a question of at least 3 characters, e.g. the top 10 electric automotive companies."); return; }
    setError("");
    setResults([]);
    try {
      setJob(await api.askInstruments(q));
    } catch (err) {
      setError(errorText(err));
    }
  }
  async function add(id: number) {
    setError("");
    setAdding(id);
    try {
      await api.addToWatchlist(id);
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
          <input className="form-control flex-grow-1 w-auto" style={{ flexBasis: "16rem" }} placeholder="A name or symbol (Apple, BHP), or a question: the top 10 electric automotive companies"
            aria-label="Search instruments" value={q} maxLength={300} onChange={(e) => setQ(e.target.value)} required />
          <button className="btn btn-outline-primary text-nowrap" disabled={busy || q.length > 100}
            title={q.length > 100 ? "A name or symbol has at most 100 characters: use Ask for a question" : "Search by name or symbol on every market"}>
            <i className="bi bi-search me-1" />Search
          </button>
          <button type="button" className="btn btn-outline-primary text-nowrap" disabled={busy || asking} onClick={() => void ask()}
            title="Ask in plain words, e.g. the top 10 electric automotive companies. Uses the web research LLM (a paid call with web searches); nothing is added until you click Add.">
            <i className="bi bi-stars me-1" />{asking ? "Asking…" : "Ask"}
          </button>
          {(results.length > 0 || answer) && (
            <button type="button" className="btn btn-outline-secondary" title="Clear the results" aria-label="Clear the results"
              onClick={() => { setResults([]); setQ(""); setAdded([]); setJob(null); }}><i className="bi bi-x-lg" /></button>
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
            {answer.shares.length} share{answer.shares.length === 1 ? "" : "s"} for “{answer.question}”
            {answer.model && <> · answered by {answer.model}</>}{answer.costUsd && <> · cost ${answer.costUsd}</>}.
            {" "}Picked by an LLM from the web: check before adding. Nothing is added until you click Add.
          </p>
        )}
        {error && <div className="alert alert-danger mt-3 mb-0" role="alert">{error}</div>}
        {results.length > 0 && (
          <ul className="list-group mt-3" aria-label="Search results">
            {results.map((r) => {
              const w = watched.get(r.instrumentId);
              return (
                <li className={"list-group-item d-flex flex-wrap align-items-center gap-2" + (w || added.includes(r.instrumentId) ? " list-group-item-light" : "")} key={r.instrumentId}>
                  <span className="fw-semibold">{r.symbol}</span>
                  {r.market && <ExchangeBadge market={r.market} />}
                  <span className="me-auto text-secondary">
                    {r.name} · {r.type}
                    {why.get(r.instrumentId)?.reason && <span className="d-block small">{why.get(r.instrumentId)?.reason}</span>}
                    {why.get(r.instrumentId)?.sources.map((src) => <span key={src} className="d-block small text-break font-monospace">{src}</span>)}
                  </span>
                  {w || added.includes(r.instrumentId) ? (
                    <>
                      <span className="badge text-bg-success" aria-label={`${r.symbol} is on the watchlist`}><i className="bi bi-check-lg me-1" />on the watchlist</span>
                      {w && canTheme && (
                        <span style={{ minWidth: "12rem" }}>
                          <ThemePicker symbol={r.symbol} value={w.themeId ?? ""} themes={themes} busy={pageBusy}
                            onPick={(themeId) => onTheme(r.instrumentId, themeId)} onNew={(name) => onNewTheme(r.instrumentId, name)} />
                        </span>
                      )}
                    </>
                  ) : r.market ? (
                    <button className="btn btn-sm btn-success" disabled={adding !== null} onClick={() => void add(r.instrumentId)}
                      aria-label={`Add ${r.symbol}`}>{adding === r.instrumentId ? "Adding…" : `Add (${r.market})`}</button>
                  ) : (
                    <span className="small text-secondary">not tradable here</span>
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
