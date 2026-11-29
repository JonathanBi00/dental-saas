# Proposal

## Why

A practice's patient records are protected only by a password today, so one stolen or reused password exposes every patient in the organisation. The Phase 0 design and the `add-patients` proposal both made multi-factor authentication a condition for storing real patient data. Patients have now shipped, so this is what stands between the app and real use.

## What Changes

- **Authenticator-app codes (TOTP)** are the second factor: 6-digit, 30-second codes from apps such as Google Authenticator, Microsoft Authenticator or 1Password.
- **MFA is required for every user.** There is no opt-out and no per-organisation setting. A user without MFA must set it up the next time they sign in, before they can reach any organisation data.
- **Two-step sign-in.** A correct email and password now gives a *pending* session. The pending session can do only three things: set up MFA, verify a code, or sign out. It expires after 10 minutes. A valid code upgrades it to a full session. **BREAKING** for API clients: a successful `POST /auth/login` no longer gives access to organisation data on its own. The only client is our web app, which this change updates.
- **Accepting an invitation** also gives a pending session, so new members set up MFA before they get in.
- **Recovery codes.** Setting up MFA shows 10 single-use recovery codes, once. A recovery code works in place of an authenticator code. Users can generate a new set, which replaces the old one.
- **Guessing limits.** 5 wrong codes on one pending session revokes it, and a used code can't be reused within its time window.
- **Operator reset.** If a user loses both their device and their recovery codes, a server operator runs `dentalctl mfa reset <email>`. That clears their MFA and revokes their sessions, and they set MFA up again at next sign-in. Organisation owners and admins cannot reset MFA, because a user account can belong to several organisations.
- **Password reset doesn't bypass MFA.** After a reset the user still needs their second factor.
- **Audit**: setting up MFA, a successful or failed code, use of a recovery code, generating new recovery codes, and operator resets are all audited.
- **Seed**: demo users are enrolled with a fixed, documented TOTP secret so local sign-in stays quick. `dentalctl mfa code <email>` prints the current code for a seeded user and only works against seeded demo accounts.

**Not in this change** (follow-ups):
- "Remember this device" for 30 days.
- WebAuthn or passkeys, and SMS or email codes.
- Owner or admin reset of a member's MFA, and a per-organisation MFA policy.
- Requiring a fresh code for sensitive actions (step-up).
- Showing the user their own recent sign-ins.

## Capabilities

### New Capabilities

None. MFA is part of how a user signs in, so it belongs in `user-auth`.

### Modified Capabilities

- `user-auth`:
  - **Sign in** (MODIFIED): a correct password now leads to a second-factor step instead of a full session.
  - **Invitations** (MODIFIED): accepting an invitation leads to MFA setup instead of signing straight in.
  - **New requirements** (ADDED): MFA enrolment, second-factor verification, recovery codes, and operator reset.

  What breaks: any client that treats a 200 from `POST /auth/login` or from invitation acceptance as a full sign-in. Who is affected: only our web app (no third-party API clients exist yet), and existing users, who must set up MFA at their next sign-in. Migration: the web app ships the two-step flow in this same change. Existing sessions are revoked when the migration runs, so everyone goes through the new flow once.
- `audit-log` (ADDED requirement only): MFA events are audited. The existing "Recorded events" requirement is not modified.

## Impact

- **Database**: new migration. Adds a user MFA table (encrypted TOTP secret, enrolment time, last used time step), a recovery-codes table (hashed), and an MFA state and failure count on `sessions`. These are global auth tables like `sessions`, not tenant-owned.
- **Config**: new `MFA_ENCRYPTION_KEY` (32 bytes, base64) in `.env` / `.env.example`, used to encrypt TOTP secrets at rest.
- **API** (`api/openapi.yaml`): `SessionInfo` gains an MFA status. New endpoints under `/auth/mfa/` to start and confirm setup, verify a code, and regenerate recovery codes. The router allows only those endpoints, plus `GetSession` and `Logout`, for a pending session.
- **Backend**: `identity` service (login, invitation acceptance, session checks), a new TOTP dependency (`github.com/pquerna/otp`), the `dentalctl` CLI, and seed data.
- **Frontend**: login flow gets a code step and an MFA setup screen (QR code, recovery codes). Invitation acceptance goes to setup. Adds a QR code library.
- **Docs**: README sign-in instructions, and the "before any real patient data" note can be cleared once this merges.
- **Depends on**: none. `add-reference-data` is open but touches different requirements.
