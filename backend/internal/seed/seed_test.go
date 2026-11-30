package seed_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/access"
	"dentalsaas/internal/identity"
	"dentalsaas/internal/patients"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/testdb"
	"dentalsaas/internal/seed"
)

func TestMain(m *testing.M) { testdb.Main(m) }

// Task 3.1: seeding twice creates each patient once, leaves the counter at 1020, and the owner
// can search the seeded patients.
func TestSeedPatientsIsIdempotent(t *testing.T) {
	env := testdb.Start(t)
	ctx := context.Background()
	for range 2 {
		if err := seed.Run(ctx, env.Pool, "http://localhost:5173", testdb.MFAKey, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	owner := access.WithPrincipal(ctx, access.Principal{UserID: seed.OwnerID, OrgID: seed.OrgID, Role: access.RoleOwner})
	svc := patients.New(env.Pool)
	limit := 200
	all, err := svc.List(owner, patients.ListParams{Limit: &limit, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 20 {
		t.Fatalf("%d seeded patients, want 20", len(all.Items))
	}
	archived, dupes := 0, 0
	for _, p := range all.Items {
		if p.ArchivedAt != nil {
			archived++
		}
		if p.FirstName == "Kiri" && p.LastName == "Lorem" {
			dupes++
		}
		if p.PatientNumber < 1001 || p.PatientNumber > 1020 {
			t.Errorf("patient number %d outside 1001-1020", p.PatientNumber)
		}
		if p.MobilePhone != "" && !strings.HasPrefix(p.MobilePhone, "0491 570 ") {
			t.Errorf("mobile %q is not an ACMA fiction number", p.MobilePhone)
		}
		if !strings.HasSuffix(p.Email, "@example.com") {
			t.Errorf("email %q is not @example.com", p.Email)
		}
	}
	if archived != 1 || dupes != 2 {
		t.Errorf("archived = %d, duplicate pair = %d; want 1 and 2", archived, dupes)
	}

	var counter int32
	if err := env.Pool.InTenantTx(ctx, db.Tenant{OrgID: seed.OrgID}, func(tx *db.Tx) error {
		return tx.PG.QueryRow(ctx, "SELECT last_number FROM patient_number_counters WHERE org_id = $1", seed.OrgID).Scan(&counter)
	}); err != nil {
		t.Fatal(err)
	}
	if counter != 1020 {
		t.Errorf("counter = %d, want 1020", counter)
	}

	q := "sampleton"
	res, err := svc.List(owner, patients.ListParams{Q: &q})
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("search %q = %d results, %v; want 2", q, len(res.Items), err)
	}
	next, err := svc.Create(owner, patients.Input{LastName: patients.Val("Newcomer"), DateOfBirth: patients.Val("2001-01-01")}, false)
	if err != nil || next.PatientNumber != 1021 {
		t.Fatalf("next patient number = %d, %v; want 1021", next.PatientNumber, err)
	}
}

// add-mfa task 4.2: both demo users have MFA with the demo secret, and re-seeding is safe.
func TestSeedEnrolsDemoUsersInMFA(t *testing.T) {
	env := testdb.Start(t)
	ctx := context.Background()
	// The package shares one database, so another test may have seeded already: run once to be
	// sure, then check a re-run enrols nobody again.
	if err := seed.Run(ctx, env.Pool, "http://localhost:5173", testdb.MFAKey, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := seed.Run(ctx, env.Pool, "http://localhost:5173", testdb.MFAKey, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "enrolled MFA") {
		t.Errorf("re-running the seed enrolled MFA again:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "otpauth://totp/") || !strings.Contains(out.String(), seed.DemoTOTPSecret) {
		t.Errorf("seed output lacks the otpauth URI:\n%s", out.String())
	}
	for _, id := range []uuid.UUID{seed.OwnerID, seed.FrontDeskID} {
		err := env.Pool.InTenantTx(ctx, db.Tenant{UserID: id}, func(tx *db.Tx) error {
			m, err := tx.GetUserMFA(ctx, id)
			if err != nil {
				return err
			}
			if m.EnabledAt == nil {
				t.Errorf("user %s: MFA not enabled", id)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("user %s: %v", id, err)
		}
	}
}

// add-mfa task 4.1: the seed refuses a non-localhost APP_ORIGIN.
func TestSeedRefusesNonLocalOrigin(t *testing.T) {
	for _, origin := range []string{"https://app.example.com", "http://192.168.1.10:5173", "", "localhost:5173"} {
		if err := seed.Run(context.Background(), nil, origin, testdb.MFAKey, io.Discard); err != seed.ErrNotLocal {
			t.Errorf("origin %q: err = %v, want ErrNotLocal", origin, err)
		}
	}
	for _, origin := range []string{"http://localhost:5173", "http://127.0.0.1:5173", "http://[::1]:8080", "https://dental.localhost"} {
		if err := seed.CheckLocal(origin); err != nil {
			t.Errorf("origin %q refused: %v", origin, err)
		}
	}
}

// add-mfa task 4.1: `mfa code` works only for demo users, and only locally.
func TestDemoCode(t *testing.T) {
	now := time.Now()
	code, err := seed.DemoCode("http://localhost:5173", "Owner@Demo.Local", now)
	if err != nil || len(code) != 6 {
		t.Fatalf("code = %q, err = %v", code, err)
	}
	want, _ := identity.TOTPCode(seed.DemoTOTPSecret, now)
	if code != want {
		t.Errorf("code = %s, want %s", code, want)
	}
	if _, err := seed.DemoCode("http://localhost:5173", "someone@clinic.com.au", now); err == nil {
		t.Error("mfa code accepted a non-seed user")
	}
	if _, err := seed.DemoCode("https://app.example.com", "owner@demo.local", now); err != seed.ErrNotLocal {
		t.Errorf("non-local origin: err = %v, want ErrNotLocal", err)
	}
}
