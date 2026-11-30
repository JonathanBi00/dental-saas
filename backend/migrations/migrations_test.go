package migrations_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"dentalsaas/internal/platform/testdb"
	"dentalsaas/migrations"
)

func TestMain(m *testing.M) { testdb.Main(m) }

func sqlFile(table string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE " + table + " (id int);\n-- +goose Down\nDROP TABLE " + table + ";\n")}
}

// A migration numbered below one that's already applied (00005 merging after 00007) must
// still be applied, not rejected as missing.
func TestLateLowerNumberedMigrationIsApplied(t *testing.T) {
	env := testdb.Start(t)
	ctx := context.Background()

	// Work in a scratch database so the shared test database's goose history is untouched.
	admin, err := pgx.Connect(ctx, env.SuperuserURL())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := "late_mig_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" OWNER dental_owner"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)") })

	ownerURL := env.OwnerURL[:strings.LastIndex(env.OwnerURL, "/")+1] + name + "?sslmode=disable"

	fsys := fstest.MapFS{"00001_a.sql": sqlFile("mig_a"), "00003_c.sql": sqlFile("mig_c")}
	if err := migrations.RunFS(ctx, ownerURL, fsys, "up"); err != nil {
		t.Fatalf("first up: %v", err)
	}

	fsys["00002_b.sql"] = sqlFile("mig_b")
	if err := migrations.RunFS(ctx, ownerURL, fsys, "up"); err != nil {
		t.Fatalf("up with a late 00002: %v", err)
	}

	conn, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass('mig_b') IS NOT NULL").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("late migration 00002 was not applied")
	}
}
