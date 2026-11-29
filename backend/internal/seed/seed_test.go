package seed_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"dentalsaas/internal/access"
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
		if err := seed.Run(ctx, env.Pool, io.Discard); err != nil {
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
