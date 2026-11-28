import type { ReactNode } from "react";
import type { BackupStatus } from "../lib/api";
import { usePref } from "../lib/prefs";

// Step-by-step help for setting up scheduled backups (owner, 2026-11-28). Each step is ticked
// from the server's answer, so the guide shows what is still to do; it only explains, it
// changes nothing. Open or closed follows the user (R50).

function go(id: string) {
  const el = document.getElementById(id);
  el?.scrollIntoView?.({ behavior: "smooth", block: "center" });
  el?.focus();
}

interface Step { done: boolean; title: string; target?: string; body: ReactNode }

export function BackupGuide({ st }: { st: BackupStatus }) {
  const [open, setOpen] = usePref("backups.guideOpen", true);
  const restore = st.driver === "mariadb" ? <code>./deploy.sh --restore</code> : <code>cactustrade restore</code>;
  const steps: Step[] = [
    {
      done: st.recipients.length > 0,
      title: "Create an encryption key",
      target: "keypair-button",
      body: (
        <ol type="a" className="mb-0 ps-3">
          <li>In <b>Encryption keys</b> below, click <b>Generate a key pair</b>.</li>
          <li>Click <b>Download</b> (or <b>Copy</b>) to save the <b>private key</b>, the line starting with <code>AGE-SECRET-KEY-</code>. Keep it off this machine, for example in your password manager or on a USB stick. Without it no backup can be read, and cactusTrade never keeps a copy.</li>
          <li>Tick <b>I have saved the private key somewhere off this machine</b>.</li>
          <li>Click <b>Add the public key</b>. The key appears in the box, and every administrator gets an e-mail about it.</li>
        </ol>
      ),
    },
    {
      done: st.schedule.kind !== "off",
      title: "Choose when backups run",
      target: "kind",
      body: (
        <ol type="a" className="mb-0 ps-3">
          <li>In <b>Schedule</b>, choose <b>Daily at a time</b> (or <b>Every hour</b> / <b>Every N hours</b>).</li>
          <li>For a daily backup, set <b>At</b> to a time outside market hours, for example <code>02:30</code>.</li>
          <li>Set <b>Time zone</b>, for example <code>Europe/London</code>.</li>
          <li>Set <b>Keep newest</b>, for example <code>14</code>: older backups are deleted. <code>0</code> keeps all of them.</li>
          <li>Click <b>Save schedule</b>. <b>Next scheduled backup</b> shows when the first one runs.</li>
        </ol>
      ),
    },
    {
      done: st.last?.ok === true,
      title: "Test it once",
      target: "backup-now",
      body: <>Click <b>Back up now</b>. A new file appears in <b>Backup files</b>, and <b>Last</b> shows <span className="text-success">OK</span>. If it shows <span className="text-danger">failed</span>, the reason is next to it.</>,
    },
    {
      done: false,
      title: "Check on it now and then",
      body: <>Look at <b>Last</b> from time to time. Download a backup sometimes and keep it with your private key. To restore one you need that private key and {restore} (README, &ldquo;Backups and restore&rdquo;).</>,
    },
  ];
  const left = steps.slice(0, 3).filter((s) => !s.done).length;

  return (
    <div className="card mb-4" data-testid="backup-guide">
      <div className="card-body">
        <div className="d-flex align-items-center gap-2">
          <div className="fw-semibold me-auto">
            <i className="bi bi-list-check me-1" />How to set up scheduled backups
            <span className={`ms-2 badge ${left === 0 ? "text-bg-success" : "text-bg-warning"}`} data-testid="backup-guide-left">
              {left === 0 ? "set up" : `${left} of 3 steps to do`}
            </span>
          </div>
          <button type="button" className="btn btn-sm btn-link" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? "Hide steps" : "Show steps"}
          </button>
        </div>
        {open && (
          <ol className="list-unstyled mb-0 mt-3">
            {steps.map((s, i) => (
              <li key={s.title} className="d-flex gap-2 mb-3" data-testid={`backup-step-${i + 1}`} data-done={s.done ? "yes" : "no"}>
                <span className={`badge rounded-pill align-self-start ${s.done ? "text-bg-success" : "text-bg-secondary"}`} style={{ minWidth: "1.8rem" }}>
                  {s.done ? <i className="bi bi-check-lg" aria-label="done" /> : i + 1}
                </span>
                <div className="flex-grow-1">
                  <div className="fw-semibold">
                    Step {i + 1}: {s.title}
                    {s.target && !s.done && (
                      <button type="button" className="btn btn-sm btn-link py-0" onClick={() => go(s.target!)}>Go there</button>
                    )}
                  </div>
                  <div className="small">{s.body}</div>
                </div>
              </li>
            ))}
          </ol>
        )}
      </div>
    </div>
  );
}
