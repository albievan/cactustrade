import { useCallback, useEffect, useRef, useState } from "react";
import { api, errorText, type UpgradeJob, type UpgradeStatus } from "../lib/api";
import { waitUntilBack } from "../lib/restart";
import { ConfirmDialog } from "./ConfirmDialog";

// UpgradeCard (R84): upgrade the cactustrade program to a newer release, the same way on
// Linux, macOS and Windows. The server decides everything (newer, installable here, nothing
// trading, a backup possible); the card shows it, starts the job and follows it until the
// server restarts, then reloads the page.

const stateText: Record<UpgradeJob["state"], string> = {
  downloading: "Downloading", checking: "Checking the signature, checksum and version", backing_up: "Backing up the database",
  installing: "Installing", restarting: "Restarting with the new version", failed: "Failed",
};

const mib = (n: number) => `${(n / (1 << 20)).toFixed(1)} MiB`;

export function UpgradeCard() {
  const [st, setSt] = useState<UpgradeStatus | null>(null);
  const [error, setError] = useState("");
  const [checking, setChecking] = useState(false);
  const [asking, setAsking] = useState(false);
  const [following, setFollowing] = useState(false);
  const [offline, setOffline] = useState(false);
  const [files, setFiles] = useState<{ program?: File; sums?: File; sig?: File }>({});
  const back = useRef(false);

  const load = useCallback(async (refresh: boolean) => {
    try {
      const s = await api.upgradeStatus(refresh);
      setSt(s);
      setError("");
      return s;
    } catch (e) {
      setError(errorText(e));
      return null;
    }
  }, []);

  useEffect(() => { void load(false); }, [load]);

  // Follow a running job: once it restarts, wait for the server and reload.
  const job = st?.job;
  const running = !!job && job.state !== "failed";
  useEffect(() => {
    if (!running && !following) return;
    if (job?.state === "restarting") {
      if (!back.current) {
        back.current = true;
        waitUntilBack().catch((e) => setError(errorText(e)));
      }
      return;
    }
    const t = setTimeout(() => { void load(false).then((s) => { if (s?.job?.state === "failed") setFollowing(false); }); }, 1000);
    return () => clearTimeout(t);
  }, [running, following, job, load]);

  async function check() {
    setChecking(true);
    await load(true);
    setChecking(false);
  }

  async function start() {
    setAsking(false); setError(""); setFollowing(true);
    try {
      const j = await api.startUpgrade(st?.latest);
      setSt((s) => (s ? { ...s, job: j } : s));
    } catch (e) {
      setError(errorText(e));
      setFollowing(false);
    }
  }

  async function upload() {
    if (!files.program || !files.sums || !files.sig) return;
    setError(""); setFollowing(true);
    try {
      const j = await api.uploadUpgrade(files.program, files.sums, files.sig);
      setSt((s) => (s ? { ...s, job: j } : s));
    } catch (e) {
      setError(errorText(e));
      setFollowing(false);
      void load(false);
    }
  }

  const trading = st?.trading ?? [];
  const blockers = !st ? [] : [
    ...(!st.canInstall && st.reason ? [st.reason] : []),
    ...(trading.length > 0 ? [`Not while trading: ${trading.join("; ")}. Stop the agents, or upgrade after the markets close.`] : []),
    ...(!st.backupReady ? ["A database backup is taken before every upgrade: set up backups (a backup key under Backups) first."] : []),
  ];
  const ready = !!st && blockers.length === 0 && !running;
  const pct = job?.total ? Math.min(100, Math.round(((job.done ?? 0) / job.total) * 100)) : null;

  return (
    <div className="card mt-3"><div className="card-body">
      <div className="d-flex flex-wrap gap-3 align-items-center">
        <div className="me-auto">
          <div className="fw-semibold">Upgrade cactusTrade</div>
          <div className="small text-secondary">
            Downloads the newest release for this computer ({st?.asset ?? "…"}), checks its signature and checksum, backs the
            database up, keeps the current program as <code>cactustrade.old</code> and restarts with the new one. The same on
            Linux, macOS and Windows. In a container, use <code>./deploy.sh --upgrade</code> instead.
          </div>
        </div>
        <button className="btn btn-outline-secondary" onClick={() => void check()} disabled={checking || running}>
          <i className="bi bi-arrow-clockwise me-1" />{checking ? "Checking…" : "Check for updates"}
        </button>
      </div>

      {st && (
        <dl className="row small mt-3 mb-0" aria-label="Versions">
          <dt className="col-5 col-sm-3 text-secondary fw-normal">This version</dt>
          <dd className="col-7 col-sm-9 mb-1">{st.current} (build {st.build})</dd>
          <dt className="col-5 col-sm-3 text-secondary fw-normal">Newest release</dt>
          <dd className="col-7 col-sm-9 mb-1">
            {st.latest
              ? <>{st.latest} {st.newer ? <span className="badge text-bg-success ms-1">newer</span> : <span className="text-secondary">(up to date)</span>}</>
              : <span className="text-secondary">{st.latestError ?? "unknown"}</span>}
          </dd>
        </dl>
      )}

      {job && (
        <div className={"alert py-2 mt-3 mb-0 small " + (job.state === "failed" ? "alert-danger" : "alert-info")} role="status" aria-label="Upgrade progress">
          <div className="fw-semibold">{stateText[job.state]}{job.to ? ` — ${job.from} → ${job.to}` : ""}</div>
          {job.state === "downloading" && pct !== null && (
            <div className="progress mt-1" role="progressbar" aria-label="Download" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
              <div className="progress-bar" style={{ width: `${pct}%` }}>{mib(job.done ?? 0)} of {mib(job.total ?? 0)}</div>
            </div>
          )}
          {job.backup && <div>Backup taken first: {job.backup}</div>}
          {job.previous && <div>The previous program is kept as <code>{job.previous}</code>.</div>}
          {job.state === "restarting" && <div>The page reloads by itself when cactusTrade is back. On start-up it reconciles with the brokers before anything else.</div>}
          {job.error && <div>{job.error}</div>}
        </div>
      )}

      {blockers.length > 0 && st?.newer && (
        <ul className="small text-secondary mt-3 mb-0 ps-3" aria-label="What holds the upgrade back">
          {blockers.map((b) => <li key={b}>{b}</li>)}
        </ul>
      )}
      {error && <div className="alert alert-danger py-2 mt-3 mb-0 small" role="alert">{error}</div>}

      {st?.newer && (
        <button className="btn btn-success mt-3" onClick={() => setAsking(true)} disabled={!ready}>
          <i className="bi bi-cloud-arrow-down me-1" />Upgrade to {st.latest}
        </button>
      )}

      {st?.canInstall && (
        <details className="mt-3 small" open={offline} onToggle={(e) => setOffline((e.target as HTMLDetailsElement).open)}>
          <summary>No internet on this server? Send the release files</summary>
          <p className="text-secondary mt-2 mb-2">
            From the release page, download <code>{st.asset}</code>, <code>SHA256SUMS</code> and <code>SHA256SUMS.sig</code> and choose
            them here. They are checked exactly like a download: a file that is not signed by the cactusTrade release key is never installed.
          </p>
          <div className="row g-2">
            {([["program", "Program", st.asset], ["sums", "SHA256SUMS", "SHA256SUMS"], ["sig", "SHA256SUMS.sig", "SHA256SUMS.sig"]] as const).map(([k, label, hint]) => (
              <div className="col-12 col-md-4" key={k}>
                <label className="form-label mb-1" htmlFor={"upgrade-" + k}>{label}</label>
                <input id={"upgrade-" + k} type="file" className="form-control form-control-sm" title={hint}
                  onChange={(e) => { const f = e.target.files?.[0]; setFiles((x) => ({ ...x, [k]: f })); }} />
              </div>
            ))}
          </div>
          <button className="btn btn-outline-success btn-sm mt-2" onClick={() => void upload()}
            disabled={!files.program || !files.sums || !files.sig || running || (st && blockers.length > 0)}>
            <i className="bi bi-upload me-1" />Check and install
          </button>
        </details>
      )}

      {asking && st && (
        <ConfirmDialog title={`Upgrade to cactusTrade ${st.latest}?`} confirmLabel="Upgrade" icon="cloud-arrow-down" variant="success"
          onCancel={() => setAsking(false)} onConfirm={() => void start()}>
          <p>cactusTrade downloads and checks {st.latest}, backs the database up, and restarts with it: everyone is
            disconnected for a moment and the agents stop until the restart (they resume as after any restart).</p>
          <p className="mb-0">The current program is kept as <code>cactustrade.old</code>: to go back, stop cactusTrade and rename it.</p>
        </ConfirmDialog>
      )}
    </div></div>
  );
}
