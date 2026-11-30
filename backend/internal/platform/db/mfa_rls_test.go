package db_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/ids"
	"dentalsaas/internal/platform/testdb"
)

// add-mfa task 1.1: MFA secrets and recovery codes are visible only to their own user.
// Raw SQL rather than sqlc queries, so the policy is tested on its own.
func TestMFARowsAreLimitedToTheirOwnUser(t *testing.T) {
	env := testdb.Start(t)
	userA := testdb.CreateUser(t, env.Pool, testdb.Email(t, "mfa-a"))
	userB := testdb.CreateUser(t, env.Pool, testdb.Email(t, "mfa-b"))

	// Give user A an MFA row and a recovery code, as user A.
	codeID := ids.New()
	err := env.Pool.InAuthTx(ctx, func(tx *db.Tx) error {
		if err := tx.SetUser(ctx, userA); err != nil {
			return err
		}
		if _, err := tx.PG.Exec(ctx, `INSERT INTO user_mfa (user_id, secret_ciphertext) VALUES ($1, '\x01')`, userA); err != nil {
			return err
		}
		_, err := tx.PG.Exec(ctx, `INSERT INTO mfa_recovery_codes (id, user_id, code_hash) VALUES ($1, $2, '\x02')`, codeID, userA)
		return err
	})
	if err != nil {
		t.Fatalf("own user insert: %v", err)
	}

	// count returns how many of user A's rows a transaction running as `as` can see.
	count := func(t *testing.T, as uuid.UUID) (mfa, codes int) {
		t.Helper()
		err := env.Pool.InAuthTx(ctx, func(tx *db.Tx) error {
			if as != uuid.Nil {
				if err := tx.SetUser(ctx, as); err != nil {
					return err
				}
			}
			if err := tx.PG.QueryRow(ctx, `SELECT count(*) FROM user_mfa WHERE user_id = $1`, userA).Scan(&mfa); err != nil {
				return err
			}
			return tx.PG.QueryRow(ctx, `SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1`, userA).Scan(&codes)
		})
		if err != nil {
			t.Fatal(err)
		}
		return mfa, codes
	}

	t.Run("visible to the user themselves", func(t *testing.T) {
		if mfa, codes := count(t, userA); mfa != 1 || codes != 1 {
			t.Errorf("as user A: got %d MFA rows and %d codes, want 1 and 1", mfa, codes)
		}
	})
	t.Run("invisible with no user set", func(t *testing.T) {
		if mfa, codes := count(t, uuid.Nil); mfa != 0 || codes != 0 {
			t.Errorf("no user: got %d MFA rows and %d codes, want 0 and 0", mfa, codes)
		}
	})
	t.Run("invisible to another user", func(t *testing.T) {
		if mfa, codes := count(t, userB); mfa != 0 || codes != 0 {
			t.Errorf("as user B: got %d MFA rows and %d codes, want 0 and 0", mfa, codes)
		}
	})

	t.Run("another user can't change them", func(t *testing.T) {
		var updated int64
		err := env.Pool.InAuthTx(ctx, func(tx *db.Tx) error {
			if err := tx.SetUser(ctx, userB); err != nil {
				return err
			}
			tag, err := tx.PG.Exec(ctx, `UPDATE user_mfa SET last_used_step = 99 WHERE user_id = $1`, userA)
			updated = tag.RowsAffected()
			if err != nil {
				return err
			}
			tag, err = tx.PG.Exec(ctx, `UPDATE mfa_recovery_codes SET used_at = now() WHERE user_id = $1`, userA)
			updated += tag.RowsAffected()
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if updated != 0 {
			t.Errorf("user B updated %d of user A's rows, want 0", updated)
		}
	})

	for _, tc := range []struct {
		name string
		as   uuid.UUID
	}{{"no user set", uuid.Nil}, {"another user", userB}} {
		t.Run("can't insert rows for user A with "+tc.name, func(t *testing.T) {
			err := env.Pool.InAuthTx(ctx, func(tx *db.Tx) error {
				if tc.as != uuid.Nil {
					if err := tx.SetUser(ctx, tc.as); err != nil {
						return err
					}
				}
				_, err := tx.PG.Exec(ctx, `INSERT INTO mfa_recovery_codes (id, user_id, code_hash) VALUES ($1, $2, '\x03')`, ids.New(), userA)
				return err
			})
			if err == nil || !strings.Contains(err.Error(), "row-level security") {
				t.Errorf("insert: err = %v, want RLS violation", err)
			}
		})
	}
}
