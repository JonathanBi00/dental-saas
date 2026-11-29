package patients_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/access"
	"dentalsaas/internal/patients"
	"dentalsaas/internal/platform/apperr"
	"dentalsaas/internal/platform/audit"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/testdb"
	"dentalsaas/internal/store"
)

func TestMain(m *testing.M) { testdb.Main(m) }

type fixture struct {
	env *testdb.Env
	svc *patients.Service
	org uuid.UUID
	ctx context.Context // signed in as a front desk member
}

func setup(t *testing.T) fixture {
	t.Helper()
	env := testdb.Start(t)
	org := testdb.CreateOrg(t, env.Pool, "Patients "+t.Name())
	return fixture{env: env, svc: patients.New(env.Pool), org: org, ctx: signIn(t, env, org, access.RoleFrontDesk)}
}

func signIn(t *testing.T, env *testdb.Env, org uuid.UUID, role access.Role, locations ...uuid.UUID) context.Context {
	t.Helper()
	m := testdb.CreateMember(t, env.Pool, org, role, locations...)
	return access.WithPrincipal(context.Background(), access.Principal{
		UserID: m.UserID, Email: m.Email, OrgID: org, Role: role, LocationIDs: locations,
	})
}

func person(first, last, dob string) patients.Input {
	in := patients.Input{LastName: patients.Val(last), DateOfBirth: patients.Val(dob)}
	if first != "" {
		in.FirstName = patients.Val(first)
	}
	return in
}

func (f fixture) create(t *testing.T, in patients.Input) store.Patient {
	t.Helper()
	p, err := f.svc.Create(f.ctx, in, true)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return p
}

func wantFieldError(t *testing.T, err error, field string) {
	t.Helper()
	e, ok := apperr.As(err)
	if !ok || e.Kind != apperr.KindValidation {
		t.Fatalf("err = %v, want a validation error on %s", err, field)
	}
	if !slices.ContainsFunc(e.Fields, func(fe apperr.FieldError) bool { return fe.Field == field }) {
		t.Fatalf("fields = %+v, want one on %s", e.Fields, field)
	}
}

func wantKind(t *testing.T, err error, kind apperr.Kind) {
	t.Helper()
	if !apperr.Is(err, kind) {
		t.Fatalf("err = %v, want kind %d", err, kind)
	}
}

func details(t *testing.T, row store.ListAuditEventsRow) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(row.Details, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func numbers(ps []store.Patient) []int32 {
	out := make([]int32, len(ps))
	for i, p := range ps {
		out[i] = p.PatientNumber
	}
	return out
}

func names(ps []store.Patient) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.FirstName + " " + p.LastName
	}
	return out
}

// ------------------------------------------------------------------------ create (task 2.3)

func TestCreateAssignsSequentialNumbersPerOrganisation(t *testing.T) {
	f := setup(t)
	a := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	b := f.create(t, person("", "Madonna", "1958-08-16"))
	if a.PatientNumber != 1001 || b.PatientNumber != 1002 {
		t.Fatalf("numbers = %d, %d, want 1001, 1002", a.PatientNumber, b.PatientNumber)
	}
	if b.FirstName != "" || b.LastName != "Madonna" || b.Sex != patients.SexNotStated {
		t.Errorf("single-name patient stored as %+v", b)
	}
	ev := testdb.AssertAudited(t, f.env.Pool, f.org, "patient.created", &a.ID)
	d := details(t, ev)
	if d["patient_number"] != float64(1001) {
		t.Errorf("audit details = %v, want patient_number 1001", d)
	}
	if ch, _ := d["changes"].(map[string]any); ch["last_name"] == nil {
		t.Errorf("audit changes = %v, want last_name", d["changes"])
	}

	other := setup(t)
	c := other.create(t, person("Linh", "Nguyen", "1988-03-14"))
	if c.PatientNumber != 1001 {
		t.Errorf("other organisation's first patient got %d, want 1001", c.PatientNumber)
	}
}

func TestConcurrentCreatesGetDistinctNumbers(t *testing.T) {
	f := setup(t)
	const n = 8
	got := make([]int32, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := f.svc.Create(f.ctx, person("Same", "Moment", "2000-01-01"), true)
			got[i], errs[i] = p.PatientNumber, err
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(got)
	for i, num := range got {
		if num != int32(1001+i) {
			t.Fatalf("numbers = %v, want 1001..%d with no repeats or gaps", got, 1000+n)
		}
	}
}

func TestPossibleDuplicate(t *testing.T) {
	f := setup(t)
	orig := f.create(t, person("Linh", "Nguyen", "1988-03-14"))

	_, err := f.svc.Create(f.ctx, person("linh", "nguyen ", "1988-03-14"), false)
	if !patients.IsPossibleDuplicate(err) {
		t.Fatalf("err = %v, want possible duplicate", err)
	}
	e, _ := apperr.As(err)
	matches, _ := e.Extensions["matches"].([]patients.Match)
	if len(matches) != 1 || matches[0].ID != orig.ID || matches[0].PatientNumber != orig.PatientNumber ||
		matches[0].FirstName != "Linh" || matches[0].LastName != "Nguyen" || matches[0].DateOfBirth != "1988-03-14" {
		t.Fatalf("matches = %+v, want the original patient", matches)
	}

	dup, err := f.svc.Create(f.ctx, person("linh", "nguyen ", "1988-03-14"), true)
	if err != nil {
		t.Fatalf("confirmed create: %v", err)
	}
	// The rejected attempt must not have used up a number.
	if dup.PatientNumber != orig.PatientNumber+1 {
		t.Errorf("confirmed duplicate got %d, want %d", dup.PatientNumber, orig.PatientNumber+1)
	}
	if d := details(t, testdb.AssertAudited(t, f.env.Pool, f.org, "patient.created", &dup.ID)); d["confirmed_not_duplicate"] != true {
		t.Errorf("audit details = %v, want confirmed_not_duplicate", d)
	}

	// A different date of birth is not a match.
	if _, err := f.svc.Create(f.ctx, person("Linh", "Nguyen", "1990-01-01"), false); err != nil {
		t.Errorf("different date of birth: %v", err)
	}
}

func TestArchivedMatchIsNotADuplicate(t *testing.T) {
	f := setup(t)
	old := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	if _, err := f.svc.Archive(f.ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(f.ctx, person("Linh", "Nguyen", "1988-03-14"), false); err != nil {
		t.Fatalf("create with only an archived match: %v", err)
	}
}

func TestHomeLocationMustBeActiveInSameOrganisation(t *testing.T) {
	f := setup(t)
	other := testdb.CreateOrg(t, f.env.Pool, "Other "+t.Name())
	foreign := testdb.CreateLocation(t, f.env.Pool, other, "Foreign")
	own := testdb.CreateLocation(t, f.env.Pool, f.org, "Own")
	archived := testdb.CreateLocation(t, f.env.Pool, f.org, "Closed")
	ownerCtx := signIn(t, f.env, f.org, access.RoleOwner)
	if _, err := f.archiveLocation(ownerCtx, archived); err != nil {
		t.Fatal(err)
	}

	for name, id := range map[string]uuid.UUID{"other org": foreign, "missing": uuid.New(), "archived": archived} {
		in := person("Linh", "Nguyen", "1988-03-14")
		in.HomeLocationID = patients.Val(id)
		_, err := f.svc.Create(f.ctx, in, true)
		t.Run(name, func(t *testing.T) { wantFieldError(t, err, "home_location_id") })
	}

	in := person("Linh", "Nguyen", "1988-03-14")
	in.HomeLocationID = patients.Val(own)
	p := f.create(t, in)
	if p.HomeLocationID == nil || *p.HomeLocationID != own {
		t.Fatalf("home location = %v, want %s", p.HomeLocationID, own)
	}

	// Updating to an archived location is rejected too.
	_, err := f.svc.Update(f.ctx, p.ID, patients.Input{HomeLocationID: patients.Val(archived)})
	wantFieldError(t, err, "home_location_id")
}

// archiveLocation archives a location directly through the store.
func (f fixture) archiveLocation(ctx context.Context, id uuid.UUID) (struct{}, error) {
	p, _ := access.FromContext(ctx)
	return struct{}{}, f.env.Pool.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		_, err := tx.ArchiveLocation(ctx, id)
		return err
	})
}

func TestPractitionerCannotManage(t *testing.T) {
	f := setup(t)
	p := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	pract := signIn(t, f.env, f.org, access.RolePractitioner)

	_, err := f.svc.Create(pract, person("New", "Person", "2000-01-01"), true)
	wantKind(t, err, apperr.KindForbidden)
	_, err = f.svc.Update(pract, p.ID, patients.Input{Suburb: patients.Val("Westmead")})
	wantKind(t, err, apperr.KindForbidden)
	_, err = f.svc.Archive(pract, p.ID)
	wantKind(t, err, apperr.KindForbidden)
	_, err = f.svc.Restore(pract, p.ID)
	wantKind(t, err, apperr.KindForbidden)
	if _, err := f.svc.Get(pract, p.ID); err != nil {
		t.Errorf("practitioner get: %v", err)
	}
}

// ------------------------------------------------- get, update, archive, restore (task 2.4)

func TestGetIsAudited(t *testing.T) {
	f := setup(t)
	p := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	pract := signIn(t, f.env, f.org, access.RolePractitioner)
	pr, _ := access.FromContext(pract)

	got, err := f.svc.Get(pract, p.ID)
	if err != nil || got.ID != p.ID {
		t.Fatalf("get = %v, %v", got.ID, err)
	}
	ev := testdb.AssertAudited(t, f.env.Pool, f.org, "patient.viewed", &p.ID)
	if ev.ActorUserID == nil || *ev.ActorUserID != pr.UserID {
		t.Errorf("viewed actor = %v, want the practitioner %s", ev.ActorUserID, pr.UserID)
	}
}

func TestFailedAuditWriteFailsTheRequest(t *testing.T) {
	f := setup(t)
	p := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	broken := *f.svc
	broken.Record = func(context.Context, *db.Tx, audit.Event) error { return errors.New("audit insert failed") }

	got, err := broken.Get(f.ctx, p.ID)
	if err == nil || got.ID != uuid.Nil {
		t.Fatalf("get with failing audit = %+v, %v; want an error and no patient", got, err)
	}
	res, err := broken.List(f.ctx, patients.ListParams{})
	if err == nil || len(res.Items) != 0 {
		t.Fatalf("list with failing audit = %d items, %v; want an error and no patients", len(res.Items), err)
	}
	if _, err := broken.Update(f.ctx, p.ID, patients.Input{Suburb: patients.Val("Westmead")}); err == nil {
		t.Fatal("update with failing audit succeeded")
	}
	if _, err := broken.Create(f.ctx, person("Not", "Created", "2000-01-01"), true); err == nil {
		t.Fatal("create with failing audit succeeded")
	}

	after, err := f.svc.Get(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Suburb != "" {
		t.Errorf("update was kept although its audit failed: suburb %q", after.Suburb)
	}
	next := f.create(t, person("Next", "Patient", "2000-01-01"))
	if next.PatientNumber != p.PatientNumber+1 {
		t.Errorf("failed create used a number: next is %d, want %d", next.PatientNumber, p.PatientNumber+1)
	}
}

func TestUpdatePatient(t *testing.T) {
	f := setup(t)
	in := person("Linh", "Nguyen", "1988-03-14")
	in.Suburb = patients.Val("Parramatta")
	in.MobilePhone = patients.Val("0491 570 006")
	p := f.create(t, in)

	upd, err := f.svc.Update(f.ctx, p.ID, patients.Input{MobilePhone: patients.Val("0491 570 156")})
	if err != nil {
		t.Fatal(err)
	}
	if upd.MobilePhone != "0491 570 156" || !upd.UpdatedAt.After(p.UpdatedAt) {
		t.Fatalf("mobile %q updated_at %v (was %v)", upd.MobilePhone, upd.UpdatedAt, p.UpdatedAt)
	}
	if upd.Suburb != "Parramatta" || upd.FirstName != "Linh" || upd.PatientNumber != p.PatientNumber {
		t.Errorf("other fields changed: %+v", upd)
	}

	// Address change is audited with old and new values.
	if _, err := f.svc.Update(f.ctx, p.ID, patients.Input{Suburb: patients.Val("Westmead")}); err != nil {
		t.Fatal(err)
	}
	ev := testdb.AssertAudited(t, f.env.Pool, f.org, "patient.updated", &p.ID)
	ch, _ := details(t, ev)["changes"].(map[string]any)
	if got, _ := json.Marshal(ch); string(got) != `{"suburb":{"new":"Westmead","old":"Parramatta"}}` {
		t.Errorf("changes = %s, want only suburb Parramatta -> Westmead", got)
	}

	// null clears an optional field.
	upd, err = f.svc.Update(f.ctx, p.ID, patients.Input{Suburb: patients.Null[string]()})
	if err != nil || upd.Suburb != "" {
		t.Fatalf("clear suburb: %q, %v", upd.Suburb, err)
	}

	_, err = f.svc.Update(f.ctx, p.ID, patients.Input{LastName: patients.Null[string]()})
	wantFieldError(t, err, "last_name")
	_, err = f.svc.Update(f.ctx, p.ID, patients.Input{LastName: patients.Val("")})
	wantFieldError(t, err, "last_name")
	_, err = f.svc.Update(f.ctx, p.ID, patients.Input{PatientNumberSent: true})
	wantFieldError(t, err, "patient_number")
	_, err = f.svc.Update(f.ctx, p.ID, patients.Input{DateOfBirth: patients.Val(time.Now().AddDate(0, 0, 2).Format("2006-01-02"))})
	wantFieldError(t, err, "date_of_birth")
}

func TestArchiveAndRestore(t *testing.T) {
	f := setup(t)
	p := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	keep := f.create(t, person("Kept", "Active", "1990-01-01"))

	arch, err := f.svc.Archive(f.ctx, p.ID)
	if err != nil || arch.ArchivedAt == nil {
		t.Fatalf("archive: %+v, %v", arch.ArchivedAt, err)
	}
	testdb.AssertAudited(t, f.env.Pool, f.org, "patient.archived", &p.ID)

	// Retrying is safe and returns the patient unchanged.
	again, err := f.svc.Archive(f.ctx, p.ID)
	if err != nil || again.ArchivedAt == nil || !again.ArchivedAt.Equal(*arch.ArchivedAt) {
		t.Fatalf("second archive: %v, %v", again.ArchivedAt, err)
	}
	if n := len(testdb.AuditEvents(t, f.env.Pool, f.org, "patient.archived", &p.ID)); n != 1 {
		t.Errorf("%d patient.archived entries, want 1", n)
	}

	res, err := f.svc.List(f.ctx, patients.ListParams{})
	if err != nil {
		t.Fatal(err)
	}
	if got := numbers(res.Items); !slices.Equal(got, []int32{keep.PatientNumber}) {
		t.Errorf("default list = %v, want only %d", got, keep.PatientNumber)
	}
	res, err = f.svc.List(f.ctx, patients.ListParams{IncludeArchived: true})
	if err != nil || len(res.Items) != 2 {
		t.Errorf("list with archived = %d items, %v; want 2", len(res.Items), err)
	}
	if got, err := f.svc.Get(f.ctx, p.ID); err != nil || got.ArchivedAt == nil {
		t.Errorf("archived patient by id: %v", err)
	}

	// Restoring when an active duplicate now exists still works.
	dup, err := f.svc.Create(f.ctx, person("Linh", "Nguyen", "1988-03-14"), false)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := f.svc.Restore(f.ctx, p.ID)
	if err != nil || rest.ArchivedAt != nil || rest.PatientNumber != p.PatientNumber || rest.ID != p.ID {
		t.Fatalf("restore: %+v, %v", rest, err)
	}
	testdb.AssertAudited(t, f.env.Pool, f.org, "patient.restored", &p.ID)
	if _, err := f.svc.Restore(f.ctx, p.ID); err != nil {
		t.Errorf("second restore: %v", err)
	}
	if n := len(testdb.AuditEvents(t, f.env.Pool, f.org, "patient.restored", &p.ID)); n != 1 {
		t.Errorf("%d patient.restored entries, want 1", n)
	}
	res, _ = f.svc.List(f.ctx, patients.ListParams{})
	if len(res.Items) != 3 || !slices.Contains(numbers(res.Items), dup.PatientNumber) {
		t.Errorf("default list after restore = %v", numbers(res.Items))
	}
}

func TestOtherOrganisationsPatientIsNotFound(t *testing.T) {
	f := setup(t)
	theirs := setup(t).create(t, person("Linh", "Nguyen", "1988-03-14"))

	_, err := f.svc.Get(f.ctx, theirs.ID)
	wantKind(t, err, apperr.KindNotFound)
	_, err = f.svc.Update(f.ctx, theirs.ID, patients.Input{Suburb: patients.Val("X")})
	wantKind(t, err, apperr.KindNotFound)
	_, err = f.svc.Archive(f.ctx, theirs.ID)
	wantKind(t, err, apperr.KindNotFound)
	_, err = f.svc.Restore(f.ctx, theirs.ID)
	wantKind(t, err, apperr.KindNotFound)
	_, err = f.svc.Get(f.ctx, uuid.New())
	wantKind(t, err, apperr.KindNotFound)
}

// ------------------------------------------------------------ list and search (task 2.5)

func TestListOrderAndPagination(t *testing.T) {
	f := setup(t)
	for _, n := range [][2]string{{"Zoe", "Adams"}, {"Amy", "Brown"}, {"Ben", "Adams"}, {"Cat", "Brown"}, {"Dan", "Clark"}} {
		f.create(t, person(n[0], n[1], "1990-01-01"))
	}
	var got []string
	var cursor *string
	for page := 0; page < 5; page++ {
		limit := 2
		res, err := f.svc.List(f.ctx, patients.ListParams{Limit: &limit, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, names(res.Items)...)
		if cursor = res.NextCursor; cursor == nil {
			break
		}
	}
	want := []string{"Ben Adams", "Zoe Adams", "Amy Brown", "Cat Brown", "Dan Clark"}
	if !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}

	bad := "not-a-cursor"
	_, err := f.svc.List(f.ctx, patients.ListParams{Cursor: &bad})
	wantFieldError(t, err, "cursor")
}

func TestListFilters(t *testing.T) {
	f := setup(t)
	locA := testdb.CreateLocation(t, f.env.Pool, f.org, "Parramatta")
	locB := testdb.CreateLocation(t, f.env.Pool, f.org, "Chatswood")
	a := person("At", "Parramatta", "1990-01-01")
	a.HomeLocationID = patients.Val(locA)
	b := person("At", "Chatswood", "1990-01-01")
	b.HomeLocationID = patients.Val(locB)
	pa, pb := f.create(t, a), f.create(t, b)
	f.create(t, person("No", "Home", "1990-01-01"))

	res, err := f.svc.List(f.ctx, patients.ListParams{HomeLocationID: &locB})
	if err != nil || len(res.Items) != 1 || res.Items[0].ID != pb.ID {
		t.Fatalf("home_location_id filter = %v, %v", names(res.Items), err)
	}

	// A member restricted to Parramatta still finds the Chatswood patient.
	restricted := signIn(t, f.env, f.org, access.RoleFrontDesk, locA)
	q := "chats"
	res, err = f.svc.List(restricted, patients.ListParams{Q: &q})
	if err != nil || len(res.Items) != 1 || res.Items[0].ID != pb.ID {
		t.Fatalf("restricted member search = %v, %v", names(res.Items), err)
	}
	if _, err := f.svc.Get(restricted, pb.ID); err != nil {
		t.Errorf("restricted member get: %v", err)
	}

	// updated_since returns archived changes in modification order, and rejects q.
	since := time.Now().Add(-time.Minute)
	if _, err := f.svc.Archive(f.ctx, pa.ID); err != nil {
		t.Fatal(err)
	}
	res, err = f.svc.List(f.ctx, patients.ListParams{UpdatedSince: &since})
	if err != nil || len(res.Items) != 3 || res.SyncUntil == nil {
		t.Fatalf("updated_since = %d items, sync %v, %v", len(res.Items), res.SyncUntil, err)
	}
	if last := res.Items[len(res.Items)-1]; last.ID != pa.ID || last.ArchivedAt == nil {
		t.Errorf("last modified = %s, want the archived patient", last.FirstName+" "+last.LastName)
	}
	_, err = f.svc.List(f.ctx, patients.ListParams{UpdatedSince: &since, Q: &q})
	wantFieldError(t, err, "q")
}

func TestSearch(t *testing.T) {
	f := setup(t)
	linh := f.create(t, person("Linh", "Nguyen", "1988-03-14"))
	lindsay := f.create(t, person("Lindsay", "Ng", "1975-06-30"))
	mob := person("Mobile", "Person", "1960-01-01")
	mob.MobilePhone = patients.Val("0412 345 678")
	mobile := f.create(t, mob)
	// Its phone contains 1001, the first patient's number.
	ph := person("Home", "Phone", "1970-01-01")
	ph.HomePhone = patients.Val("(02) 9100 1001")
	f.create(t, ph)
	pref := person("Robert", "Smith", "1950-01-01")
	pref.PreferredName = patients.Val("Bob")
	bob := f.create(t, pref)
	pct := f.create(t, person("100%", "Under_score", "1990-01-01"))
	f.create(t, person("100x", "Underxscore", "1990-01-01"))

	cases := []struct {
		q    string
		want []uuid.UUID
	}{
		{"ng", []uuid.UUID{lindsay.ID, linh.ID}},
		{"NGUY", []uuid.UUID{linh.ID}},
		{"lin", []uuid.UUID{lindsay.ID, linh.ID}},
		{"bob", []uuid.UUID{bob.ID}},
		{"1001", []uuid.UUID{linh.ID}}, // four digits: number only, not the phone containing 1001
		{"0412345678", []uuid.UUID{mobile.ID}},
		{"345678", []uuid.UUID{mobile.ID}},
		{"0412 345-678", []uuid.UUID{mobile.ID}},
		{"1988-03-14", []uuid.UUID{linh.ID}},
		{"100%", []uuid.UUID{pct.ID}},
		{"under_", []uuid.UUID{pct.ID}},
		{"  linh  ", []uuid.UUID{linh.ID}},
		{"zzz", nil},
	}
	for _, tc := range cases {
		t.Run(tc.q, func(t *testing.T) {
			q := tc.q
			res, err := f.svc.List(f.ctx, patients.ListParams{Q: &q})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]uuid.UUID, len(res.Items))
			for i, p := range res.Items {
				got[i] = p.ID
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("search %q = %v, want %v", tc.q, names(res.Items), tc.want)
			}
		})
	}

	// Date search skips archived patients.
	if _, err := f.svc.Archive(f.ctx, linh.ID); err != nil {
		t.Fatal(err)
	}
	q := "1988-03-14"
	if res, _ := f.svc.List(f.ctx, patients.ListParams{Q: &q}); len(res.Items) != 0 {
		t.Errorf("date search returned archived patient")
	}
}

func TestListIsAudited(t *testing.T) {
	f := setup(t)
	for _, first := range []string{"A", "B", "C", "D", "E"} {
		f.create(t, person(first, "Nguyen", "1990-01-01"))
	}
	f.create(t, person("Other", "Person", "1990-01-01"))
	q := " nguyen "
	res, err := f.svc.List(f.ctx, patients.ListParams{Q: &q})
	if err != nil || len(res.Items) != 5 {
		t.Fatalf("search = %d, %v", len(res.Items), err)
	}
	rows := testdb.AuditEvents(t, f.env.Pool, f.org, "patient.listed", nil)
	if len(rows) != 1 {
		t.Fatalf("%d patient.listed entries, want 1", len(rows))
	}
	d := details(t, rows[0])
	if d["q"] != "nguyen" || d["returned"] != float64(5) || d["include_archived"] != false {
		t.Errorf("details = %v", d)
	}
	if rows[0].TargetType == nil || *rows[0].TargetType != "patient" || rows[0].TargetID != nil {
		t.Errorf("target = %v / %v, want type patient and no id", rows[0].TargetType, rows[0].TargetID)
	}
}
