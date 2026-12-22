-- +goose Up
-- Multi-factor authentication (add-mfa, design D1 and D3).
-- 00005 is reserved for add-reference-data, which can land later (goose runs out of order).

-- One row per user. enabled_at IS NULL means setup was started but not confirmed.
-- The TOTP secret is AES-256-GCM ciphertext (key from MFA_ENCRYPTION_KEY, user ID as
-- additional data), never plain text.
CREATE TABLE user_mfa (
  user_id           uuid PRIMARY KEY REFERENCES users (id),
  secret_ciphertext bytea NOT NULL,
  enabled_at        timestamptz,
  -- Highest TOTP time step accepted, so a code can't be replayed.
  last_used_step    bigint NOT NULL DEFAULT 0,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER user_mfa_updated_at BEFORE UPDATE ON user_mfa
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Single-use recovery codes, stored only as SHA-256 of the normalised code.
CREATE TABLE mfa_recovery_codes (
  id         uuid PRIMARY KEY,
  user_id    uuid NOT NULL REFERENCES users (id),
  code_hash  bytea NOT NULL,
  used_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, code_hash)
);

-- Rows are visible only to the transaction's own user (app.user_id). With no user set,
-- app_user_id() is NULL and nothing matches: fail closed. FORCE applies this to the owner
-- too, so operator commands must also set the user they act on.
ALTER TABLE user_mfa ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_mfa FORCE ROW LEVEL SECURITY;
CREATE POLICY user_mfa_own ON user_mfa
  USING (user_id = app_user_id()) WITH CHECK (user_id = app_user_id());

ALTER TABLE mfa_recovery_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE mfa_recovery_codes FORCE ROW LEVEL SECURITY;
CREATE POLICY mfa_recovery_codes_own ON mfa_recovery_codes
  USING (user_id = app_user_id()) WITH CHECK (user_id = app_user_id());

-- A session is pending until its second factor is verified (design D1).
ALTER TABLE sessions
  ADD COLUMN mfa_state text NOT NULL DEFAULT 'verified'
    CHECK (mfa_state IN ('setup_required', 'verification_required', 'verified')),
  ADD COLUMN mfa_failures int NOT NULL DEFAULT 0;

-- Nobody keeps a session that was created before MFA existed.
UPDATE sessions SET revoked_at = now() WHERE revoked_at IS NULL;

-- The default only filled the existing (now revoked) rows. Without it, a new way of creating
-- sessions must choose a state, so it can't skip MFA by leaving the column out.
ALTER TABLE sessions ALTER COLUMN mfa_state DROP DEFAULT;

-- +goose Down
ALTER TABLE sessions DROP COLUMN mfa_failures, DROP COLUMN mfa_state;
DROP TABLE mfa_recovery_codes;
DROP TABLE user_mfa;
