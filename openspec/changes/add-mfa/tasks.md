# Tasks

## 0. Before starting

- [x] 0.1 Check whether `add-reference-data` has merged. If it has, rebase onto `main` and keep `00007` as this change's migration number. If it hasn't, confirm `00005` is still unused and goose is configured to allow it to land later (design D3). Verify that `task migrate` runs all migrations in order on a fresh database.

## 1. Schema, config and crypto

- [x] 1.1 Add migration `00007_mfa.sql` (design D1, D3). It contains:
  - the `user_mfa` and `mfa_recovery_codes` tables, with `FORCE ROW LEVEL SECURITY` and a `user_id = app_user_id()` policy;
  - the `mfa_state` and `mfa_failures` columns on `sessions`;
  - revocation of every existing session.

  Verify that `task migrate`, then `task migrate -- down`, then `task migrate` all succeed. Add tests that, as `dental_app`, user A's rows in both tables are invisible and can't be inserted or updated with no user set or with user B set, and are visible with A set.
- [x] 1.2 Add `MFA_ENCRYPTION_KEY` to `internal/platform/config`, `.env.example` (fixed dev key, marked dev only) and the test harness. Verify that the API refuses to start when the key is missing or isn't 32 bytes, with a config unit test.
- [x] 1.3 Add AES-256-GCM secret encryption, with the user ID as additional data, and recovery-code generation and hashing (design D3). Verify with unit tests that a round trip works, a ciphertext fails to decrypt for another user ID, codes are 10 unique `xxxxx-xxxxx` values, and hashing ignores case and hyphens.

## 2. Pending sessions and sign in

- [x] 2.1 Add `mfa_status` to `SessionInfo` and the `/problems/mfa-required` problem type in `api/openapi.yaml` first, then run `task gen`. Verify that generation compiles.
- [x] 2.2 Make `Login` and `AcceptInvitation` create pending sessions (`setup_required` or `verification_required`, 10-minute expiry), and make `Authenticate` and the router allow only `pendingOps` for them (design D1). Verify with API tests for these scenarios in `specs/user-auth/spec.md`:
  - "Successful sign in", "User without MFA signs in" and "Pending session cannot reach organisation data";
  - "Pending session can still sign out" and "Pending session expires";
  - "Accept an invitation as a new user" and "Accept an invitation as an existing user with MFA";
  - the existing auth tests, updated to complete MFA through a harness helper.

## 3. MFA setup, verification and recovery

- [ ] 3.1 Add the `/auth/mfa/setup`, `/auth/mfa/setup/confirm`, `/auth/mfa/verify` and `/auth/mfa/recovery-codes` endpoints to `api/openapi.yaml` first (design D4), then add the sqlc queries and run `task gen`. Verify that generation compiles and the served OpenAPI document includes them.
- [ ] 3.2 Implement setup and confirm with TOTP (design D2). Confirm enables MFA, upgrades and rotates the session token, and returns 10 recovery codes. Write `auth.mfa_enabled` to the audit log. Verify with API tests for "Complete setup", "Wrong code during setup" and "Setup is not available once MFA is set up", using a fake clock to generate codes.
- [ ] 3.3 Implement verify for TOTP and recovery codes:
  - the replay check with `last_used_step`;
  - the 5-failure revoke with `attempts_remaining`;
  - token rotation;
  - the `auth.mfa_verified`, `auth.mfa_failed`, `auth.mfa_session_revoked` and `auth.mfa_recovery_code_used` audit entries.

  Verify with API tests for "Second factor completes sign in", "Too many wrong codes", "Replayed code", "Sign in with a recovery code", and the audit-log scenarios, including that no entry contains a code.
- [ ] 3.4 Implement recovery-code regeneration for full sessions, with `auth.mfa_recovery_codes_regenerated`. Verify with an API test for "Generate new recovery codes" and that a pending session gets 401.
- [ ] 3.5 Verify "Sign in after a password reset" with an API test: reset the password, sign in, and get `verification_required`.

## 4. Operator commands and seed

- [ ] 4.1 Add a localhost guard to `seed`, and add `dentalctl mfa reset <email>` and `dentalctl mfa code <email>` (design D6). Verify with tests that:
  - reset removes MFA, revokes sessions and writes `auth.mfa_reset` ("Reset after a lost device");
  - `mfa code` refuses a non-seed user;
  - `seed` refuses a non-localhost `APP_ORIGIN`.
- [ ] 4.2 Enrol the demo users with the fixed secret and print the `otpauth://` URI from `task seed`. Verify with the seed test that both demo users have MFA enabled and the seed is still safe to re-run.

## 5. Web app

- [ ] 5.1 Add the code step to `login.tsx` (authenticator code, or a recovery code via a toggle), and route on `mfa_status` and on `/problems/mfa-required` in the global 401 handler (design D7). Verify with Vitest tests for each `mfa_status`, a wrong code showing attempts remaining, and the 5th failure returning to sign in.
- [ ] 5.2 Add the `qrcode` package and the `/mfa/setup` route: QR code, secret text, confirm code, then show the recovery codes once with copy and download. Route invitation acceptance through it. Verify with Vitest tests that the QR code renders from `otpauth_uri`, the codes appear after confirm, and continuing lands in the app.
- [ ] 5.3 Add a "Security" page under the user menu with "Generate new recovery codes". Verify with a Vitest test that it shows the new codes and warns that old ones stop working.

## 6. Docs and end-to-end check

- [ ] 6.1 Update the README:
  - sign-in steps with the demo TOTP secret and `dentalctl mfa code`;
  - `MFA_ENCRYPTION_KEY`, and the need to back it up with the database;
  - `dentalctl mfa reset`;
  - the "before any real patient data" note, now marked done.

  Verify that the commands in the README run as written.
- [ ] 6.2 Run these steps:
  1. From a clean dev database, run migrate, then seed, then dev.
  2. Sign in as `owner@demo.local` with a code from `dentalctl mfa code` and reach the patient list.
  3. Run `dentalctl mfa reset frontdesk@demo.local`. Sign in as front desk, set up MFA with an authenticator app, save the recovery codes and reach the app.
  4. Sign out. Sign in with a recovery code, then confirm that the same recovery code is rejected the next time.
  5. Enter 5 wrong codes and confirm you're sent back to sign in.
  6. In Settings → Audit log, confirm the `auth.mfa_*` entries and that none contain a code.

  Then confirm that `task test` and `task lint` pass.

## Workflow follow-up

- Archive with `openspec archive add-mfa` as the last commit of this change's PR, after checking that no other open change modifies the `Sign in` or `Invitations` requirements in `user-auth`.
- Once merged, real patient data is no longer blocked on MFA.
- Follow-ups to propose later: remember this device, WebAuthn or passkeys, owner or admin MFA reset, step-up for sensitive actions, and `MFA_ENCRYPTION_KEY` rotation.
