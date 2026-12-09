import { useCallback, useEffect, useState } from "react";
import { api, type LearningHubSetup, type LearningHubView, type LearningSync, type SharedLearningFile } from "../lib/api";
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
  async function setAuto(on: boolean) {
    setBusy("auto"); setMsg(""); setError(null); setSync(null);
    try {
      await api.setLearningHubAuto(accountId, on);
      setMsg(on
        ? `Automatic sync and upload is on for ${accountName || "this account"}: every hour it uploads new learnings and syncs other systems' files.`
        : "Automatic sync and upload is off.");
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
          {!setup.tokenSet && <p className="small text-secondary">Syncing works without a token. To upload your own learnings, follow <em>How to share your knowledge</em> below.</p>}
          <AutoSwitch setup={setup} accountId={accountId} accountName={accountName} busy={!!busy} canSet={can("settings.write")} onChange={(on) => void setAuto(on)} />
          {view.lastSyncAt && <p className="small text-secondary">Last sync {new Date(view.lastSyncAt).toLocaleString()}: {view.lastSync}.</p>}
          <Combined view={view} />
          <Files title="Your uploads" files={view.uploads} empty="Nothing uploaded yet." />
          <Files title={`Imported from other systems (${view.systems})`} files={view.imported} empty="Nothing imported yet." />
        </>
      )}
      {view && setup?.available && <ShareHowTo repo={setup.repo || DEFAULT_HUB_REPO} />}
      {can("settings.write") && view && setup?.available && <HubSettings view={view} onSaved={load} />}
    </InfoCard>
  );
}

// DEFAULT_HUB_REPO is the hub every system uses until an admin sets another (owner,
// 2026-12-09; app.HubDefaultRepo).
const DEFAULT_HUB_REPO = "albievan/cactustrade-learnings";

// ShareHowTo tells a user how to share their knowledge with others (owner, 2026-12-09: "add
// instructions to the tile if the user wants to share any knowledge with others"). Syncing a
// public hub needs nothing; uploading needs write access to the repository and a token.
function ShareHowTo({ repo }: { repo: string }) {
  const gh = `https://github.com/${repo}`;
  const isDefault = repo === DEFAULT_HUB_REPO;
  return (
    <details className="border-top pt-2 mt-3" aria-label="How to share your knowledge">
      <summary className="small fw-semibold">How to share your knowledge with others</summary>
      <div className="small mt-2">
        <p className="mb-2">
          Everyone can <strong>sync</strong> from <a href={gh} target="_blank" rel="noreferrer noopener">{repo}</a> without a token: it is a
          public repository. To <strong>upload</strong> your own learnings so others get them, GitHub needs your permission to add files:
        </p>
        <ol className="ps-3 mb-2">
          <li className="mb-1">
            Have a GitHub account (free: <a href="https://github.com/signup" target="_blank" rel="noreferrer noopener">github.com/signup</a>).
          </li>
          <li className="mb-1">
            Ask for write access to <code>{repo}</code>:{" "}
            <a href={`${gh}/issues/new?title=${encodeURIComponent("Write access to share cactusTrade learnings")}`} target="_blank" rel="noreferrer noopener">open an issue</a>{" "}
            with your GitHub username. {isDefault ? "The owner adds you as a collaborator;" : "The repository's owner adds you as a collaborator;"} accept the invitation from
            your e-mail or <a href={`${gh}/invitations`} target="_blank" rel="noreferrer noopener">{repo}/invitations</a>.
          </li>
          <li className="mb-1">
            Create a token:{" "}
            <a href="https://github.com/settings/tokens/new?scopes=public_repo&description=cactusTrade%20learning%20hub" target="_blank" rel="noreferrer noopener">
              github.com/settings/tokens/new
            </a>{" "}
            — a <em>classic</em> token with only the <code>public_repo</code> scope and an expiry date. (A fine-grained token cannot write to a
            repository another person owns.) Copy it; GitHub shows it once.
          </li>
          <li className="mb-1">
            An admin of this cactusTrade pastes it in <em>Settings (admin)</em> below, leaves the repository as <code>{repo}</code>, and saves.
            It is stored encrypted and never shown again.
          </li>
          <li>
            Click <strong>Upload learnings</strong>, or switch on <strong>Auto sync &amp; upload</strong>.
          </li>
        </ol>
        <p className="mb-0 text-secondary">
          What is shared: track records as trades, wins and R-multiples, and watchlist shares — never money, account names or ids. Every
          upload is a new file in your system's own folder; nothing anyone uploaded is ever replaced. Prefer your own group? Create a public
          repository, set it in Settings, and share its name.
        </p>
      </div>
    </details>
  );
}

// AutoSwitch is the automatic hourly sync and upload (R110; owner, 2026-12-09: "a switch on the
// learning hub tile"). It runs for one account at a time: switching it on here chooses this one.
function AutoSwitch({ setup, accountId, accountName, busy, canSet, onChange }: {
  setup: LearningHubSetup; accountId: string; accountName: string; busy: boolean; canSet: boolean; onChange: (on: boolean) => void;
}) {
  const here = setup.auto && setup.autoAccountId === accountId;
  const elsewhere = setup.auto && !here;
  return (
    <div className="mb-3">
      <div className="form-check form-switch">
        <input
          id="hub-auto" className="form-check-input" type="checkbox" role="switch"
          checked={here} disabled={busy || !accountId || !canSet}
          onChange={(e) => onChange(e.target.checked)}
        />
        <label className="form-check-label small" htmlFor="hub-auto">
          Auto sync &amp; upload every hour{accountName ? " for " + accountName : ""}
        </label>
      </div>
      {elsewhere && <div className="small text-secondary">On for another account; switching it on here moves it to {accountName || "this account"}.</div>}
      {!canSet && <div className="small text-secondary">An admin switches this.</div>}
      {setup.auto && !setup.tokenSet && <div className="small text-warning-emphasis">No token: it syncs but cannot upload.</div>}
      {setup.autoAt && (
        <div className={"small " + (setup.autoFailed ? "text-danger" : "text-secondary")}>
          Last automatic run {new Date(setup.autoAt).toLocaleString()}: {setup.autoSummary}.
        </div>
      )}
    </div>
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
