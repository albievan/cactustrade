import { useEffect, useState, type FormEvent } from "react";
import { api, errorText } from "../lib/api";
import { AuthLayout } from "../components/AuthLayout";

// The page's wording per link: a reset mail links to /reset-password, an invitation to
// /activate (R54). Both confirm with the same call; the server reads the token's purpose.
const texts = {
  reset: {
    path: "/reset-password",
    title: "Choose a new password",
    done: "Your password is changed. You were signed out everywhere.",
    button: "Set password",
  },
  activate: {
    path: "/activate",
    title: "Welcome — choose your password",
    done: "Your account is active; sign in with your username and the new password.",
    button: "Activate my account",
  },
} as const;

// ResetPassword is the page a reset e-mail (/reset-password#token=…) or an invitation
// (/activate#token=…, mode "activate") links to. The token is in the fragment, so it never
// reaches server logs or Referer headers, and it is removed from the address bar and history.
export function ResetPassword({ mode = "reset" }: { mode?: "reset" | "activate" }) {
  const t = texts[mode];
  const [token] = useState(() => new URLSearchParams(window.location.hash.slice(1)).get("token") ?? "");
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [error, setError] = useState("");
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState("");
  useEffect(() => {
    api.publicStatus().then((s) => setVersion(s.version)).catch(() => undefined);
    // drop the token from the address bar and history
    window.history.replaceState(null, "", t.path);
  }, [t.path]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (password !== again) { setError("The two passwords differ."); return; }
    setBusy(true); setError("");
    try { await api.confirmPasswordReset(token, password); setDone(true); } catch (err) { setError(errorText(err)); } finally { setBusy(false); }
  }
  return (
    <AuthLayout version={version}>
      <h2>{t.title}</h2>
      {done ? (
        <div className="alert alert-success" role="status">{t.done}</div>
      ) : !token ? (
        <div className="alert alert-warning">
          {mode === "activate"
            ? "This link is incomplete. Ask an administrator to send the invitation again."
            : "This link is incomplete. Ask for a new one on the sign-in page."}
        </div>
      ) : (
        <form onSubmit={submit}>
          <label className="form-label" htmlFor="newpw">Password (12 or more characters)</label>
          <input id="newpw" className="form-control form-control-lg mb-2" type="password" placeholder="new password (12+)" minLength={12} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} required autoFocus />
          <label className="form-label" htmlFor="againpw">The same again</label>
          <input id="againpw" className="form-control form-control-lg mb-3" type="password" placeholder="the same again" minLength={12} autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} required />
          {error && <div className="alert alert-danger py-2" role="alert">{error}</div>}
          <button className="btn btn-success btn-lg w-100" disabled={busy}>{t.button}</button>
        </form>
      )}
      <a className="btn btn-link px-0 mt-3" href="/">Go to sign in</a>
    </AuthLayout>
  );
}
