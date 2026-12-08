import { useCallback, useEffect, useState } from "react";
import { api, type LearningHubView, type LearningSync, type SharedLearningFile } from "../lib/api";
import { useCan } from "../lib/session";
import { InfoCard } from "../components/InfoCard";
import { ProblemAlert } from "../components/ProblemAlert";

// LearningHubCard is the learning hub (PLAN R109; owner, 2026-12-08: "commit learnings to
// github … click a sync learning button and add all the new learnings from other systems").
// Upload writes a NEW file to the GitHub repository (never replacing one); Sync imports the
// files of other systems not imported yet. Every rule is the server's: who may upload, sync or
// set the repository, and what is shared.

// r formats R with two places ("−0.25 R").
function r(bp: number): string {
  return (bp / 10_000).toFixed(2).replace("-", "−") + " R";
}

const scopeLabel: Record<string, string> = {
  instrument: "Share",
  playbook_regime: "Playbook / regime",
  direction_market: "Direction / market",
};

export function LearningHubCard({ accountId, accountName }: { accountId: string; accountName: string }) {
  const can = useCan();
  const [view, setView] = useState<LearningHubView | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState("");
  const [msg, setMsg] = useState("");
  const [sync, setSync] = useState<LearningSync | null>(null);
  const load = useCallback(() => {
    api.learningHub().then((v) => { setView(v); setError(null); }).catch(setError);
  }, []);
  useEffect(load, [load]);

  async function upload() {
    setBusy("upload"); setMsg(""); setError(null); setSync(null);
    try {
      const up = await api.uploadLearnings(accountId);
      setMsg(up.already
        ? "These learnings were uploaded before; nothing was replaced."
        : `Uploaded ${up.records} track records and ${up.shares} watchlist shares as a new file (${up.path}).`);
      load();
    } catch (e) {
      setError(e);
    } finally {
      setBusy("");
    }
  }
  async function doSync() {
    setBusy("sync"); setMsg(""); setError(null); setSync(null);
    try {
      setSync(await api.syncLearnings(accountId));
      load();
    } catch (e) {
      setError(e);
    } finally {
      setBusy("");
    }
  }

  const setup = view?.setup;
  const ready = !!setup?.available && !!setup.repo;
  return (
    <InfoCard id="knowledge-hub" title="Learning hub (GitHub)">
      <p className="small text-secondary">
        Share learnings with every cactusTrade system through one GitHub repository. <strong>Upload</strong> adds a new file with the
        account's track records (trades, wins and R-multiples — never money) and its watchlist shares (no account name). It never
        replaces a file, yours or anyone else's. <strong>Sync</strong> imports the files other systems uploaded since the last sync and
        adds their shares to this account's watchlist after the usual eToro check. What other systems learnt is shown here only: it
        never sizes, skips or ranks a trade — only this account's own closed trades do.
      </p>
      <ProblemAlert error={error} className="py-2 small" />
      {msg && <div className="alert alert-success py-2 small" role="status">{msg}</div>}
      {sync && <SyncResult sync={sync} />}
      {view && !setup?.available && <p className="text-secondary small">The learning hub is not available in this deployment.</p>}
      {view && setup?.available && !setup.repo && <p className="text-secondary small">No repository is set yet{can("settings.write") ? ": set it below." : ": an admin sets it on this page."}</p>}
      {ready && view && (
        <>
          <p className="small mb-2">
            Repository <a href={`https://github.com/${setup.repo}`} target="_blank" rel="noreferrer noopener">{setup.repo}</a>, branch <code>{setup.branch}</code>
            {setup.system && <> · this system uploads to <code>learnings/{setup.system}/</code></>}
            {!setup.tokenSet && <> · no token: sync only (public repository)</>}
          </p>
          <div className="d-flex flex-wrap gap-2 mb-3">
            <button type="button" className="btn btn-sm btn-primary" disabled={!!busy || !accountId || !setup.tokenSet} onClick={() => void upload()}>
              <i className="bi bi-cloud-upload me-1" aria-hidden="true" />{busy === "upload" ? "Uploading…" : "Upload learnings" + (accountName ? " of " + accountName : "")}
            </button>
            <button type="button" className="btn btn-sm btn-outline-primary" disabled={!!busy || !accountId} onClick={() => void doSync()}>
              <i className="bi bi-arrow-repeat me-1" aria-hidden="true" />{busy === "sync" ? "Syncing…" : "Sync learnings"}
            </button>
          </div>
          {view.lastSyncAt && <p className="small text-secondary">Last sync {new Date(view.lastSyncAt).toLocaleString()}: {view.lastSync}.</p>}
          <Combined view={view} />
          <Files title="Your uploads" files={view.uploads} empty="Nothing uploaded yet." />
          <Files title={`Imported from other systems (${view.systems})`} files={view.imported} empty="Nothing imported yet." />
        </>
      )}
      {can("settings.write") && view && setup?.available && <HubSettings view={view} onSaved={load} />}
    </InfoCard>
  );
}

function SyncResult({ sync }: { sync: LearningSync }) {
  return (
    <div className="alert alert-success py-2 small" role="status" aria-label="Sync result">
      <div>{sync.summary}.</div>
      {sync.shares.added.length > 0 && <div>Added to the watchlist: {sync.shares.added.join(", ")}.</div>}
      {sync.shares.skipped.length > 0 && (
        <div>Not added: {sync.shares.skipped.map((s) => `${s.name} (${s.reason})`).join("; ")}.</div>
      )}
      {sync.skipped.length > 0 && <div>Files skipped: {sync.skipped.map((s) => `${s.name} (${s.reason})`).join("; ")}.</div>}
    </div>
  );
}

function Combined({ view }: { view: LearningHubView }) {
  if (view.combined.length === 0) return null;
  return (
    <div className="table-responsive mb-3">
      <table className="table table-sm" aria-label="Learnings from other systems">
        <caption className="caption-top small">What other systems learnt (each system's latest upload, added up). Past results only; not a forecast.</caption>
        <thead>
          <tr><th>Scope</th><th>Record</th><th className="text-end">Trades</th><th className="text-end">Wins</th><th className="text-end">Score</th><th className="text-end">Systems</th></tr>
        </thead>
        <tbody>
          {view.combined.map((c) => (
            <tr key={c.scope + "/" + c.key}>
              <td>{scopeLabel[c.scope] ?? c.scope}</td>
              <td>{c.symbol || c.key.replaceAll("_", " ")}</td>
              <td className="text-end">{c.trades}</td>
              <td className="text-end">{c.wins}</td>
              <td className="text-end">{r(Math.round(c.scoreR * 10_000))}</td>
              <td className="text-end">{c.systems}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Files({ title, files, empty }: { title: string; files: SharedLearningFile[]; empty: string }) {
  return (
    <details className="mb-2">
      <summary className="small">{title}: {files.length === 0 ? empty : `${files.length} file${files.length === 1 ? "" : "s"}`}</summary>
      {files.length > 0 && (
        <ul className="list-unstyled small mt-1 mb-0">
          {files.map((f) => (
            <li key={f.path}><code>{f.path}</code> · {new Date(f.uploadedAt).toLocaleString()} · {f.records} records, {f.shares} shares</li>
          ))}
        </ul>
      )}
    </details>
  );
}

// HubSettings is the admin's form: repository, branch and the write-only token.
function HubSettings({ view, onSaved }: { view: LearningHubView; onSaved: () => void }) {
  const [repo, setRepo] = useState(view.setup.repo);
  const [branch, setBranch] = useState(view.setup.branch || "main");
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [error, setError] = useState<unknown>(null);
  async function save(clearToken = false) {
    setBusy(true); setMsg(""); setError(null);
    try {
      await api.setLearningHub(repo.trim(), branch.trim(), clearToken ? "" : token.trim() || undefined);
      setToken("");
      setMsg(clearToken ? "Token removed." : "Saved.");
      onSaved();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="border-top pt-3 mt-3" aria-label="Learning hub settings" onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <h3 className="h6">Settings (admin)</h3>
      <p className="small text-secondary">
        A GitHub repository every system can read. The token needs only this repository's <em>Contents: read and write</em> permission
        (a fine-grained token); it is stored encrypted and never shown again.
      </p>
      <ProblemAlert error={error} className="py-2 small" />
      {msg && <div className="alert alert-success py-2 small" role="status">{msg}</div>}
      <div className="row g-2">
        <div className="col-sm-5">
          <label className="form-label small" htmlFor="hub-repo">Repository (owner/name)</label>
          <input id="hub-repo" className="form-control form-control-sm" maxLength={141} placeholder="owner/cactustrade-learnings" value={repo} onChange={(e) => setRepo(e.target.value)} />
        </div>
        <div className="col-sm-3">
          <label className="form-label small" htmlFor="hub-branch">Branch</label>
          <input id="hub-branch" className="form-control form-control-sm" maxLength={100} value={branch} onChange={(e) => setBranch(e.target.value)} />
        </div>
        <div className="col-sm-4">
          <label className="form-label small" htmlFor="hub-token">Token {view.setup.tokenSet ? "(set; leave empty to keep)" : ""}</label>
          <input id="hub-token" type="password" className="form-control form-control-sm" autoComplete="off" maxLength={255} value={token} onChange={(e) => setToken(e.target.value)} />
        </div>
      </div>
      <div className="d-flex gap-2 mt-2">
        <button type="submit" className="btn btn-sm btn-outline-primary" disabled={busy}>Save</button>
        {view.setup.tokenSet && <button type="button" className="btn btn-sm btn-outline-danger" disabled={busy} onClick={() => void save(true)}>Remove token</button>}
      </div>
    </form>
  );
}
