import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { api, errorText, type AccountMailStatus, type CreateUserRequest, type Role, type UpdateUserRequest, type User } from "../lib/api";
import { useSession } from "../lib/session";
import { ConfirmDialog } from "../components/ConfirmDialog";

const roles: Role[] = ["viewer", "operator", "admin"];

type Dialog = { kind: "delete" | "password" | "edit"; user: User };
type Edit = { firstName: string; lastName: string; email: string };

const emptyForm = { username: "", firstName: "", lastName: "", email: "", password: "", role: "viewer" as Role };

// sameEmail compares two addresses as the server does: trimmed, without case (display only).
const sameEmail = (a: string, b: string) => a.trim() !== "" && a.trim().toLowerCase() === b.trim().toLowerCase();

const fullName = (u: User) => `${u.firstName} ${u.lastName}`.trim();

// sharedWith names the other users who already have this address (allowed, OD43: a username
// reminder to it lists them all). A hint only; the server decides.
function sharedWith(users: User[], email: string, except?: string): string[] {
  return users.filter((u) => u.id !== except && sameEmail(u.email, email)).map((u) => u.username);
}

function SharedWarning({ names }: { names: string[] }) {
  if (names.length === 0) return null;
  return (
    <div className="form-text text-warning-emphasis" role="note">
      <i className="bi bi-exclamation-triangle me-1" />
      Already the e-mail address of {names.join(", ")}. That is allowed: a username reminder to it lists every user on it.
    </div>
  );
}

function Status({ u }: { u: User }) {
  if (u.disabled) return <span className="badge text-bg-warning">disabled</span>;
  if (u.pendingActivation) return <span className="badge text-bg-info">invited, waiting</span>;
  return <span className="badge text-bg-success">active</span>;
}

export function Users() {
  const { me } = useSession();
  const [users, setUsers] = useState<User[]>([]);
  // null: not known (not loaded or refused); the add form then asks for a password.
  const [mail, setMail] = useState<AccountMailStatus | null>(null);
  const [error, setError] = useState("");
  const [msg, setMsg] = useState("");
  const [form, setForm] = useState(emptyForm);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [newPassword, setNewPassword] = useState("");
  const [edit, setEdit] = useState<Edit>({ firstName: "", lastName: "", email: "" });
  const load = useCallback(() => {
    api.users().then(setUsers).catch((e) => setError(errorText(e)));
    api.accountMail().then(setMail).catch(() => setMail(null));
  }, []);
  useEffect(load, [load]);
  async function act(f: () => Promise<unknown>) {
    setError("");
    setMsg("");
    try {
      await f();
      load();
    } catch (e) {
      setError(errorText(e));
    }
  }
  const ask = (kind: Dialog["kind"], user: User) => {
    setNewPassword("");
    setEdit({ firstName: user.firstName, lastName: user.lastName, email: user.email });
    setDialog({ kind, user });
  };
  async function confirmed(f: () => Promise<unknown>) {
    await act(f);
    setDialog(null);
    setNewPassword("");
  }
  // The add form asks for a password when the user will not get an invitation: no e-mail
  // address, or account e-mails not available (the server says why).
  const invites = form.email.trim() !== "" && mail?.available === true;
  async function create(e: FormEvent) {
    e.preventDefault();
    await act(async () => {
      const req: CreateUserRequest = { username: form.username, firstName: form.firstName, lastName: form.lastName, role: form.role };
      if (form.email.trim() !== "") req.email = form.email.trim();
      if (!invites) req.password = form.password;
      const u = await api.createUser(req);
      setForm(emptyForm);
      setMsg(u.pendingActivation
        ? `${u.username} is invited: a link to choose a password is on its way to ${u.email} (it works once, for 72 hours).`
        : `${u.username} is added. Give them the password yourself.`);
    });
  }
  function saveEdit(u: User) {
    const own = u.id === me?.user.id;
    const patch: UpdateUserRequest = {};
    if (edit.firstName !== u.firstName) patch.firstName = edit.firstName;
    if (edit.lastName !== u.lastName) patch.lastName = edit.lastName;
    if (!own && edit.email.trim() !== u.email) patch.email = edit.email.trim();
    if (Object.keys(patch).length === 0) { setDialog(null); return Promise.resolve(); }
    return confirmed(() => api.updateUser(u.id, patch));
  }
  const resend = (u: User) => act(async () => {
    await api.resendInvitation(u.id);
    setMsg(`A new invitation is on its way to ${u.email}; earlier links stop working.`);
  });
  return (
    <>
      <h1 className="h3">Users</h1>
      <p className="text-secondary">Viewers read; operators can also start, stop and pull the kill switch; admins manage everything.</p>
      {error && <div className="alert alert-danger">{error}</div>}
      {msg && <div className="alert alert-success" role="status">{msg}</div>}
      <table className="table align-middle">
        <thead><tr><th><span className="visually-hidden">Actions</span></th><th>Username</th><th>Name</th><th>E-mail</th><th>Role</th><th>Status</th></tr></thead>
        <tbody>
          {users.map((u) => (
            <tr key={u.id}>
              <td className="text-nowrap" style={{ width: "1%" }}>
                <div className="btn-group btn-group-sm" role="group" aria-label={`Actions for ${u.username}`}>
                  <button className="btn btn-outline-secondary" title="Edit" aria-label={`Edit ${u.username}`} onClick={() => ask("edit", u)}>
                    <i className="bi bi-pencil" /></button>
                  <button className="btn btn-outline-secondary" title={u.disabled ? "Enable" : "Disable"} aria-label={`${u.disabled ? "Enable" : "Disable"} ${u.username}`}
                    onClick={() => void act(() => api.updateUser(u.id, { disabled: !u.disabled }))}>
                    <i className={"bi " + (u.disabled ? "bi-person-check" : "bi-person-slash")} /></button>
                  {u.pendingActivation && mail?.available && !u.disabled && u.email !== "" && (
                    <button className="btn btn-outline-secondary" title="Resend invitation" aria-label={`Resend the invitation to ${u.username}`} onClick={() => void resend(u)}>
                      <i className="bi bi-envelope-arrow-up" /></button>
                  )}
                  <button className="btn btn-outline-secondary" title="Reset password" aria-label={`Reset the password of ${u.username}`} onClick={() => ask("password", u)}>
                    <i className="bi bi-key" /></button>
                  {u.id !== me?.user.id && (
                    <button className="btn btn-outline-danger" title="Delete" aria-label={`Delete ${u.username}`} onClick={() => ask("delete", u)}>
                      <i className="bi bi-trash" /></button>
                  )}
                </div>
              </td>
              <td>{u.username}{u.id === me?.user.id && <span className="badge text-bg-secondary ms-2">you</span>}</td>
              <td>{fullName(u) || <span className="text-secondary">—</span>}</td>
              <td>{u.email || <span className="text-secondary">—</span>}</td>
              <td>
                <select className="form-select form-select-sm w-auto" aria-label={`Role of ${u.username}`} value={u.role} onChange={(e) => void act(() => api.updateUser(u.id, { role: e.target.value as Role }))}>
                  {roles.map((r) => <option key={r}>{r}</option>)}
                </select>
              </td>
              <td><Status u={u} /></td>
            </tr>
          ))}
        </tbody>
      </table>
      {dialog?.kind === "delete" && (
        <ConfirmDialog title={`Delete ${dialog.user.username}?`} confirmLabel="Delete" busyLabel="Deleting…" icon="trash"
          onCancel={() => setDialog(null)} onConfirm={() => confirmed(() => api.deleteUser(dialog.user.id))}>
          <p className="mb-0">Their sessions and API keys stop working. This cannot be undone.</p>
        </ConfirmDialog>
      )}
      {dialog?.kind === "password" && (
        <ConfirmDialog title={`New password for ${dialog.user.username}`} confirmLabel="Set password" busyLabel="Setting…" icon="key" variant="primary"
          confirmDisabled={newPassword === ""} onCancel={() => setDialog(null)}
          onConfirm={() => confirmed(() => api.updateUser(dialog.user.id, { password: newPassword }))}>
          <label className="form-label" htmlFor="new-password">New password (12+ characters)</label>
          <input id="new-password" className="form-control" type="password" autoComplete="new-password" autoFocus
            value={newPassword} onChange={(e) => setNewPassword(e.target.value)} />
          <div className="form-text">Open password-reset and invitation links of this user stop working{dialog.user.pendingActivation ? "; the invited user becomes active" : ""}.</div>
        </ConfirmDialog>
      )}
      {dialog?.kind === "edit" && (() => {
        const u = dialog.user;
        const own = u.id === me?.user.id;
        return (
          <ConfirmDialog title={`Edit ${u.username}`} confirmLabel="Save" busyLabel="Saving…" icon="check-lg" variant="primary"
            onCancel={() => setDialog(null)} onConfirm={() => saveEdit(u)}>
            <div className="row g-2">
              <div className="col-sm-6">
                <label className="form-label" htmlFor="edit-first">First name</label>
                <input id="edit-first" className="form-control" maxLength={64} autoFocus value={edit.firstName} onChange={(e) => setEdit({ ...edit, firstName: e.target.value })} />
              </div>
              <div className="col-sm-6">
                <label className="form-label" htmlFor="edit-last">Last name</label>
                <input id="edit-last" className="form-control" maxLength={64} value={edit.lastName} onChange={(e) => setEdit({ ...edit, lastName: e.target.value })} />
              </div>
              <div className="col-12">
                <label className="form-label" htmlFor="edit-email">E-mail address</label>
                <input id="edit-email" type="email" className="form-control" maxLength={254} value={edit.email} readOnly={own}
                  onChange={(e) => setEdit({ ...edit, email: e.target.value })} />
                {own ? (
                  <div className="form-text">Change your own address under <Link to="/account">Your account</Link> (it asks for your password).</div>
                ) : (
                  <>
                    <div className="form-text">
                      When the address changes, the old address is told and open links stop working (password reset, invitation).
                      {u.pendingActivation && " An invited user gets a new invitation at the new address."}
                    </div>
                    <SharedWarning names={sharedWith(users, edit.email, u.id)} />
                  </>
                )}
              </div>
            </div>
          </ConfirmDialog>
        );
      })()}
      <h2 className="h5 mt-4">Add a user</h2>
      <form className="row g-2" onSubmit={create}>
        <div className="col-md-4">
          <label className="form-label" htmlFor="add-username">Username</label>
          <input id="add-username" className="form-control" value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} required />
        </div>
        <div className="col-md-4">
          <label className="form-label" htmlFor="add-first">First name</label>
          <input id="add-first" className="form-control" maxLength={64} value={form.firstName} onChange={(e) => setForm({ ...form, firstName: e.target.value })} required />
        </div>
        <div className="col-md-4">
          <label className="form-label" htmlFor="add-last">Last name</label>
          <input id="add-last" className="form-control" maxLength={64} value={form.lastName} onChange={(e) => setForm({ ...form, lastName: e.target.value })} required />
        </div>
        <div className="col-md-6">
          <label className="form-label" htmlFor="add-email">E-mail address</label>
          <input id="add-email" type="email" className="form-control" maxLength={254} value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
          {invites
            ? <div className="form-text">The user gets an e-mail with a link to choose a password (it works once, for 72 hours) and cannot sign in until then.</div>
            : <div className="form-text">Optional. With an address the user can get password-reset links and username reminders.</div>}
          <SharedWarning names={sharedWith(users, form.email)} />
        </div>
        <div className="col-md-3">
          <label className="form-label" htmlFor="add-role">Role</label>
          <select id="add-role" className="form-select" value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value as Role })}>{roles.map((r) => <option key={r}>{r}</option>)}</select>
        </div>
        {!invites && (
          <div className="col-md-3">
            <label className="form-label" htmlFor="add-password">Password (12+)</label>
            <input id="add-password" className="form-control" type="password" minLength={12} autoComplete="new-password" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} required />
          </div>
        )}
        {!invites && form.email.trim() !== "" && (
          <div className="col-12">
            <div className="alert alert-light border small mb-0 d-flex flex-wrap align-items-center gap-2" role="note">
              <span className="flex-grow-1">
                Invitations by e-mail are off.{mail?.reason ? <> {mail.reason}.</> : ""} Set a password and give it to the user yourself.
              </span>
              <Link className="btn btn-sm btn-outline-primary" to="/email">Set up e-mail</Link>
            </div>
          </div>
        )}
        <div className="col-12"><button className="btn btn-success">{invites ? "Add and invite" : "Add"}</button></div>
      </form>
    </>
  );
}
