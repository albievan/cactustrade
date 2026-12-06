import { useEffect, useState, type FormEvent } from "react";
import { api, errorText } from "../lib/api";
import { useSession } from "../lib/session";
import { AuthLayout } from "../components/AuthLayout";

// The sign-in page's views: the form, the help choice, and one form per kind of help (R54).
type View = "signin" | "help" | "password" | "username";

export function Login() {
  const { refresh, expired } = useSession();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [email, setEmail] = useState("");
  const [show, setShow] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState("");
  // Whether the server can e-mail reset links and username reminders: a single boolean, no
  // setup detail before sign-in (OD45).
  const [canMail, setCanMail] = useState(false);
  const [view, setView] = useState<View>("signin");
  const [sent, setSent] = useState(false);
  useEffect(() => {
    api.publicStatus().then((s) => { setVersion(s.version); setCanMail(s.passwordResetAvailable); }).catch(() => undefined);
  }, []);
  const go = (v: View) => { setView(v); setSent(false); setError(""); };
  async function ask(e: FormEvent, f: () => Promise<void>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await f();
      setSent(true);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  const back = <button type="button" className="btn btn-link px-0 mt-3" onClick={() => go("signin")}>Back to sign in</button>;
  if (view === "help") {
    return (
      <AuthLayout version={version}>
        <h2>Forgot password or username?</h2>
        {canMail ? (
          <div className="d-grid gap-2">
            <button type="button" className="btn btn-outline-success btn-lg" onClick={() => go("password")}>I forgot my password</button>
            <button type="button" className="btn btn-outline-success btn-lg" onClick={() => go("username")}>I forgot my username</button>
          </div>
        ) : (
          <div className="alert alert-info" role="status">
            E-mail help is not set up on this server. Ask an administrator to reset your password or tell you your username.
          </div>
        )}
        {back}
      </AuthLayout>
    );
  }
  if (view === "password") {
    return (
      <AuthLayout version={version}>
        <h2>Forgot password</h2>
        {sent ? (
          <div className="alert alert-success" role="status">
            If <strong>{username}</strong> has an e-mail address in cactusTrade, a mail with a link to choose a new password is on its way.
            The link works once, for 30 minutes.
          </div>
        ) : (
          <form onSubmit={(e) => void ask(e, () => api.requestPasswordReset(username))}>
            <div className="mb-3">
              <label className="form-label" htmlFor="fusername">Username</label>
              <input id="fusername" className="form-control form-control-lg" autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required autoFocus />
              <div className="form-text">The link goes to the e-mail address saved for this user.</div>
            </div>
            {error && <div className="alert alert-danger py-2" role="alert">{error}</div>}
            <button className="btn btn-success btn-lg w-100" disabled={busy}>E-mail me a link</button>
          </form>
        )}
        {back}
      </AuthLayout>
    );
  }
  if (view === "username") {
    return (
      <AuthLayout version={version}>
        <h2>Forgot username</h2>
        {sent ? (
          <div className="alert alert-success" role="status">
            If <strong>{email}</strong> is the e-mail address of a user in cactusTrade, a mail with the username is on its way.
          </div>
        ) : (
          <form onSubmit={(e) => void ask(e, () => api.requestUsernameReminder(email))}>
            <div className="mb-3">
              <label className="form-label" htmlFor="femail">E-mail address</label>
              <input id="femail" type="email" className="form-control form-control-lg" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} required autoFocus />
              <div className="form-text">Every username saved with this address is sent to it.</div>
            </div>
            {error && <div className="alert alert-danger py-2" role="alert">{error}</div>}
            <button className="btn btn-success btn-lg w-100" disabled={busy}>E-mail me my username</button>
          </form>
        )}
        {back}
      </AuthLayout>
    );
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.login(username, password);
      await refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <AuthLayout version={version}>
      <h2>Sign in</h2>
      {expired && (
        <div className="alert alert-info" role="status">
          Your session ended, so the agents' state and other live views could not be read. Sign in again to carry on.
        </div>
      )}
      <form onSubmit={submit}>
        <div className="mb-3">
          <label className="form-label" htmlFor="username">Username</label>
          <input id="username" className="form-control form-control-lg" autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required autoFocus />
        </div>
        <div className="mb-3">
          <label className="form-label" htmlFor="password">Password</label>
          <div className="pw">
            <input id="password" type={show ? "text" : "password"} className="form-control form-control-lg" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
            <button type="button" className="eye" onClick={() => setShow(!show)} aria-label={show ? "Hide the password" : "Show the password"}><i className={"bi " + (show ? "bi-eye-slash" : "bi-eye")} /></button>
          </div>
        </div>
        {error && <div className="alert alert-danger py-2" role="alert">{error}</div>}
        <button className="btn btn-success btn-lg w-100" disabled={busy}>Sign in</button>
      </form>
      <button type="button" className="btn btn-link px-0 mt-2" onClick={() => go("help")}>Forgot password or username?</button>
      <p className="form-text mt-3">
        First start: sign in as <code>admin</code> / <code>admin</code>; you will be asked to choose a new password.
      </p>
    </AuthLayout>
  );
}
