# Design

## Context

See proposal.md for why. Sign-in today (`identity.Service.Login`) checks the password and lockout, then calls `createSession`, which inserts a full `sessions` row and returns the token as the `ds_session` cookie. `AcceptInvitation` also calls `createSession`. On every non-public request, `Authenticate` loads the session by token hash, checks idle and absolute expiry, and builds the principal. The router has two op lists: `publicOps` (no session) and `sessionOps` (session needed but no organisation). The Phase 0 design (D7) left room for a "pending MFA" step in this session layer.

Users, sessions and login attempts are global auth tables, read through `InAuthTx` as the `dental_auth` role, not tenant-owned. MFA data belongs to the user, so it follows the same pattern.

## Goals / Non-Goals

**Goals:**
- One session row and one cookie throughout. MFA is a state on the session, not a second token.
- Pending sessions are blocked centrally in `Authenticate` and the router, not by checks in each handler.
- TOTP secrets are useless in a database dump on their own.

**Non-Goals:**
- A general "authentication methods" framework. TOTP and recovery codes are the only methods. WebAuthn can add a table later.
- Rate limiting beyond the per-session limit and the existing per-email lockout.

## Decisions

### D1. Session state column, not a separate pending token

Add `mfa_state text NOT NULL DEFAULT 'verified' CHECK (mfa_state IN ('setup_required', 'verification_required', 'verified'))` and `mfa_failures int NOT NULL DEFAULT 0` to `sessions`.
- `Login` and `AcceptInvitation` create the session as `setup_required` or `verification_required`, depending on whether the user has MFA. A pending session's `expires_at` is created + 10 minutes.
- Verifying (or completing setup) sets `mfa_state = 'verified'`, resets `expires_at` to now + `AbsoluteTimeout`, and rotates the token, issuing a new cookie, so a pending token seen in transit can't become a full session.
- `Authenticate` gains a parameter for what the op allows. For a pending session, any op outside a new `pendingOps` list (`GetSession`, `Logout`, `StartMfaSetup`, `ConfirmMfaSetup`, `VerifyMfa`) returns 401 with problem type `/problems/mfa-required` and the session's `mfa_state`. The frontend uses this to route to the right step.
- The column default is `verified`, so the migration is simple. The migration also revokes all existing sessions (`UPDATE sessions SET revoked_at = now() WHERE revoked_at IS NULL`), so nobody keeps a pre-MFA full session.

*Alternatives:* a short-lived signed "MFA challenge" token separate from the session. It needs a second token format and its own revocation, and gains nothing over a state column.

### D2. TOTP parameters and library

- `github.com/pquerna/otp/totp`: SHA-1, 6 digits, 30-second period, accepting ±1 step for clock skew. These are what every authenticator app supports.
- Issuer `Dental SaaS`, account name = the user's email.
- Replay protection: store `last_used_step` per user. Accept a code only if its matched step is greater than `last_used_step`, then update it in the same transaction.

### D3. Storage and encryption

New migration `00007_mfa.sql`. Number 00005 is reserved for `add-reference-data`, which has to run with goose's allow-missing mode or be renumbered when it lands. Its owner decides that; it's noted in tasks.
- `user_mfa (user_id uuid PK REFERENCES users, secret_ciphertext bytea NOT NULL, enabled_at timestamptz, last_used_step bigint NOT NULL DEFAULT 0, created_at, updated_at)`. A row with `enabled_at IS NULL` is an unconfirmed setup. Starting setup again replaces it.
- `mfa_recovery_codes (id uuid PK, user_id uuid NOT NULL REFERENCES users, code_hash bytea NOT NULL, used_at timestamptz, created_at)`.
- Both are global auth tables like `sessions`, with no `org_id`. The API connects only as `dental_app` (`InAuthTx` is a transaction with no tenant set, not a separate role), so `dental_app` keeps its default access. Instead, rows are limited to their own user: both tables have `ENABLE` and `FORCE ROW LEVEL SECURITY` with a policy `user_id = app_user_id()` for every command. With no user set, `app_user_id()` is NULL and no rows match, so access fails closed.
- Which user's MFA is checked always comes from the pending session row (`sessions.user_id`), never from the request. Every MFA read and write calls `tx.SetUser(session.UserID)` first. The row policy is a second layer: a query that forgets to filter by user still can't see another user's secret or codes. It doesn't protect against setting the wrong user, which is why the user comes from the session. Tests cover both: a code for user A is rejected in user B's pending session, and with no user or another user set, `dental_app` sees none of A's rows.
- `dentalctl mfa reset` and the seed run as the owner, which `FORCE` also subjects to the policy, so they set `app.user_id` to the target user in their transaction.
- The secret is encrypted with AES-256-GCM using `MFA_ENCRYPTION_KEY` (32 bytes, base64, from config), with a random nonce prepended. The user ID is the additional data, so a ciphertext can't be moved to another user. The API fails to start if the key is missing or the wrong length. `.env.example` ships a fixed dev key, clearly marked as dev only.
- Recovery codes: 10 codes, each 10 characters from an unambiguous alphabet, shown as `xxxxx-xxxxx`. They're stored as SHA-256 of the normalised code (lower case, hyphen removed). That's enough because they're random with about 50 bits each, unlike passwords, so a slow hash isn't needed.

*Alternatives:* storing the secret in plain text (a database dump would then defeat MFA); argon2 for recovery codes (slow, and unnecessary for random codes).

### D4. API shape

All under `/auth/mfa/`, `cookieAuth`, same-origin rules as today:
- `POST /auth/mfa/setup`: pending session with `setup_required` only. Creates or replaces the unconfirmed secret and returns `{ secret, otpauth_uri }`. Returns 409 if MFA is already enabled.
- `POST /auth/mfa/setup/confirm` `{ code }`: enables MFA, upgrades the session, and returns `SessionInfo` plus `recovery_codes`.
- `POST /auth/mfa/verify` `{ code }`: accepts a 6-digit code or a recovery code. The format tells them apart. Upgrades the session and returns `SessionInfo`.
- `POST /auth/mfa/recovery-codes`: full session only. Replaces the codes and returns the new ones.
- `SessionInfo` gains `mfa_status: setup_required | verification_required | verified`. For a pending session, `GetSession` returns the user but no memberships or permissions.
- Wrong code: 422 on `setup/confirm`, 401 `/problems/mfa-invalid-code` on `verify`, with `attempts_remaining`. On the 5th failure the session is revoked and the cookie cleared.

### D5. Interaction with the existing lockout

A wrong code doesn't count against the per-email `login_attempts` lockout. Reaching the code step already needed the password, and the per-session limit of 5 plus the 10-minute expiry keep guessing slow: at most 5 guesses per password entry, against 1 in a million per code. If code failures show up in the audit log as a pattern, adding them to the email lockout is a small follow-up.

### D6. Operator commands and seed

- `dentalctl mfa reset <email>`: runs as the migration (owner) connection. Deletes `user_mfa` and the recovery codes, revokes the sessions, and writes the `auth.mfa_reset` audit entry with a null org and null actor.
- Seed: each demo user gets MFA enabled with one fixed, documented base32 secret, printed by `task seed` as an `otpauth://` URI. Recovery codes aren't seeded.
- `dentalctl mfa code <email>`: prints the current code. It refuses any user that isn't one of the seed's fixed demo user IDs, so it can't become a bypass for real accounts. It exists for local sign-in and the end-to-end check.

### D7. Frontend

- `login.tsx`: after a 200, read `mfa_status`. `verification_required` → code step on the same screen (one input, with a "Use a recovery code" toggle). `setup_required` → `/mfa/setup`.
- New route `/mfa/setup`: QR code (`qrcode` npm package, rendered client-side from `otpauth_uri`, so the secret is never sent to a third party), the secret as text for manual entry, and a code input. On success it shows the recovery codes once, with copy and download as `.txt`, then a button to continue to the app.
- Invitation acceptance follows the same `mfa_status` routing.
- The global 401 handler checks the problem type: `/problems/mfa-required` → the MFA step, anything else → `/login`.
- New "Security" section under the user menu (not org settings) with "Generate new recovery codes".

## Risks / Trade-offs

- **[A lost `MFA_ENCRYPTION_KEY` locks out every user]** → All secrets would be unreadable. The README documents that the key must be backed up with the database. Recovery is `dentalctl mfa reset` per user. Key rotation is a follow-up.
- **[No self-service recovery once both device and codes are lost]** → The operator reset covers it while practices are few. Owner or admin reset is a listed follow-up.
- **[Every user must have a smartphone or password manager]** → That's standard for health software. SMS is deliberately left out because it's weaker and costs money.
- **[Demo TOTP secret in the repo]** → It's tied to fixed seed user IDs, and the helper command refuses non-seed users. The seed has no environment guard today, so this change adds one: `seed` and `mfa code` refuse to run unless `APP_ORIGIN` is a localhost origin.
- **[Existing users must enrol on next sign-in]** → Intended. There's no real data yet, so the impact is the developers only.

## Migration Plan

1. Deploy: run `task migrate`. It creates the tables, adds the session columns, and revokes existing sessions. Set `MFA_ENCRYPTION_KEY` before starting the API.
2. Every user is asked to set up MFA at their next sign-in.
3. Rollback: the down migration drops the new tables and columns. The previous API version ignores them anyway, so rolling back the binary alone is also safe. TOTP setups would be lost, which is acceptable before real data.
