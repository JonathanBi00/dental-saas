-- Multi-factor authentication (add-mfa). user_mfa and mfa_recovery_codes have row-level
-- security on user_id = app.user_id: call tx.SetUser(userID) before any of these.

-- name: GetUserMFA :one
SELECT * FROM user_mfa WHERE user_id = $1;

-- name: StartUserMFASetup :exec
-- Creates or replaces an unconfirmed setup. Never touches an enabled one.
INSERT INTO user_mfa (user_id, secret_ciphertext)
VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE
  SET secret_ciphertext = excluded.secret_ciphertext, last_used_step = 0
  WHERE user_mfa.enabled_at IS NULL;

-- name: EnableUserMFA :execrows
UPDATE user_mfa SET enabled_at = $2, last_used_step = $3
WHERE user_id = $1 AND enabled_at IS NULL;

-- name: UseMFAStep :execrows
-- Accepts a TOTP time step only once: 0 rows means it (or a later one) was already used.
UPDATE user_mfa SET last_used_step = $2
WHERE user_id = $1 AND last_used_step < $2;

-- name: DeleteUserMFA :exec
DELETE FROM user_mfa WHERE user_id = $1;

-- name: DeleteRecoveryCodes :exec
DELETE FROM mfa_recovery_codes WHERE user_id = $1;

-- name: CreateRecoveryCode :exec
INSERT INTO mfa_recovery_codes (id, user_id, code_hash) VALUES ($1, $2, $3);

-- name: UseRecoveryCode :execrows
UPDATE mfa_recovery_codes SET used_at = $3
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: CountUnusedRecoveryCodes :one
SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1 AND used_at IS NULL;

-- name: VerifySession :execrows
-- Upgrades a pending session to a full one with a new token (design D1).
UPDATE sessions
SET mfa_state = 'verified', mfa_failures = 0, token_hash = $2, expires_at = $3, last_seen_at = $4
WHERE id = $1 AND mfa_state <> 'verified' AND revoked_at IS NULL;

-- name: RecordSessionMFAFailure :one
UPDATE sessions SET mfa_failures = mfa_failures + 1 WHERE id = $1
RETURNING mfa_failures;
