# ADR-006: Sign-in, roles, API keys and the default administrator

**Status:** accepted (2026-11-22); amended 2026-11-29 for names, e-mail, invitations and
forgot username (D46, PLAN R54)

**Decision.**
- argon2id passwords (64 MiB, t=3, p=2), at least 12 characters.
- Server-side sessions: a random token in an HttpOnly, Secure, SameSite=Strict cookie, with
  only its SHA-256 stored. Limits are 12 h absolute and 1 h idle.
- CSRF: a per-session token sent in `X-CSRF-Token` on every cookie-authenticated mutation,
  plus a check of the `Origin` header.
- Roles admin ⊃ operator ⊃ viewer, with permissions defined in `internal/domain/roles.go`.
  Every use case checks its permission. Handlers and React only hide or show things.
- API keys are `ctk_<id>_<secret>` bearer tokens, stored hashed. A key's role is capped by its
  owner's role. Keys cannot create keys or change credentials.
- First start (no users): the server creates `admin` / `admin` flagged *must change password*
  (owner's choice, 2026-11-23; this replaced a one-time setup token). Until the password is
  changed, the account (and any API key it owns) can only read `/auth/me`, change its
  password or sign out; everything else is 403 "Password change required". Creation is
  atomic across replicas (`CreateFirst`).
- Sign-in is rate-limited per IP and per (username, IP), counted before the password is
  hashed; a username is only slowed down across addresses, never locked out everywhere. At
  most 3 argon2 hashes run at once (PLAN 7.1.4, 7.1.5; ARCHITECTURE "Rate limits").
- User management (create, update, delete users) needs a web session: API keys are refused
  (PLAN 7.1.1).
- **Names, e-mail and invitations (D46, OD41–OD49, PLAN R54; 2026-11-28).** Users have a
  first and last name (required when a user is created, 1–64 characters, no control
  characters; optional on existing users) and an e-mail address set by an admin. A new user
  created with an e-mail while account e-mail is available gets no password: they are
  *pending activation* and receive a one-time invitation link (`/activate#token=…`, 72 h).
  Until it is used they cannot sign in: a pending user's sign-in is checked against a dummy
  hash and answered exactly like a wrong password. Without an e-mail, or with account e-mail
  off, the admin sets a password as before and is told why. An admin setting a password for a
  pending user activates them and cancels their links. An admin may resend an invitation
  (web session; the user pending, enabled, with an address, e-mail available), at most 3 per
  address per hour, counted from the outbox (so restarts and replicas do not reset it; two
  invited users on one address share the 3). An invited admin does not count as an enabled
  admin for the last-admin rule (OD49).
- **Link tokens (OD47).** 256-bit random, only the SHA-256 stored, single use, carried in the
  URL fragment, each with a purpose: `reset` (30 min, at most 3 per user per hour) or `invite`
  (72 h). Every password change (self, reset link, admin) and every e-mail change (self or
  admin) deletes all of the user's open links. A reset link also activates a pending user;
  an invitation used on a user who is no longer pending is refused as "already used".
- **Who changes an e-mail (OD42).** An admin may set or change *another* user's address (web
  session; audited `user.email_changed` with both addresses masked). The old address is told
  (`EmailChangedMail`), the user's open links are cancelled and a pending user gets a fresh
  invitation at the new address when e-mail is available. An admin cannot change their *own*
  address on the Users page (403): that stays under Your account with the current password
  (PLAN 7.1.11), which now also tells the old address and cancels open links.
- **Forgot username (OD43, OD44).** `POST /api/v1/public/username-reminder` takes an address
  and answers 202 whether 0, 1 or many users match. One mail goes to that address listing
  every enabled username on it (pending ones marked "not activated yet"; disabled users never
  listed), with a sign-in link and no token. Addresses may be shared. Limits: 20 per IP per
  15 min and 5 per address per hour at HTTP (own buckets, never sign-in failures), plus at
  most 3 reminder mails per address per hour counted from the outbox.
- **One gate for the three account e-mails (OD45, OD46).** Password reset, username
  reminders and invitations need `CACTUSTRADE_PUBLIC_URL` and a mail server that reaches users
  (not the Mailpit test mailbox, unless `CACTUSTRADE_SMTP_TEST_MAILBOX_RESETS=true`). Before
  sign-in only a boolean (`passwordResetAvailable`) and a generic 503 ("E-mail help is not set
  up on this server; ask an administrator") are shown; admins read the reason in
  `GET /api/v1/users/account-mail` (PLAN R54 C19). The sign-in page always offers "Forgot
  password or username?" and, when e-mail is off, says to ask an administrator.
- **Scrubbed link mails.** A mail carrying a reset or invitation link is marked `scrub`: its
  body is replaced by `[link removed after sending]` in the same statement that marks it sent,
  and an unsent one that was given up or is older than 72 h is blanked and given up, so a mail
  whose link has expired is never sent later. No token, link or mail body is ever logged.

**Consequences.** The last enabled admin cannot be deleted, disabled or demoted. Anyone who
reads a user's mailbox can choose that user's password (as with any e-mailed reset); the
short link lifetimes, single use and cancellation on every credential change bound that.
