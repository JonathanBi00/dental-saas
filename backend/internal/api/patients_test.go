package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/access"
	"dentalsaas/internal/api/gen"
	"dentalsaas/internal/platform/testdb"
)

func patientIDs(l gen.PatientList) []uuid.UUID {
	out := make([]uuid.UUID, len(l.Items))
	for i, x := range l.Items {
		out[i] = x.Id
	}
	return out
}

func newPatient(first, last, dob string) map[string]any {
	return map[string]any{"first_name": first, "last_name": last, "date_of_birth": dob}
}

// Task 2.1: the served OpenAPI document includes the patient endpoints.
func TestOpenAPIIncludesPatients(t *testing.T) {
	h := newHarness(t)
	r, err := http.Get(h.srv.URL + "/api/v1/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	for _, path := range []string{"/patients:", "/patients/{patientId}:", "/patients/{patientId}/archive:", "/patients/{patientId}/restore:", "PossibleDuplicateProblem:"} {
		if !strings.Contains(string(b), path) {
			t.Errorf("served spec has no %s", path)
		}
	}
}

// Task 2.6 / access-control "Patient permissions".
func TestPatientPermissions(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "HTTP Patient Permissions")
	fd := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleFrontDesk).Email)
	pr := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RolePractitioner).Email)

	var p gen.Patient
	expect(t, fd.post("/api/v1/patients", newPatient("Linh", "Nguyen", "1988-03-14")), http.StatusCreated, &p)
	if p.PatientNumber != 1001 || p.DateOfBirth.String() != "1988-03-14" || p.Sex != gen.SexNotStated {
		t.Fatalf("created = %+v", p)
	}
	id := p.Id.String()

	expect(t, pr.get("/api/v1/patients/"+id), http.StatusOK, &p)
	var list gen.PatientList
	expect(t, pr.get("/api/v1/patients"), http.StatusOK, &list)

	expectProblem(t, pr.post("/api/v1/patients", newPatient("New", "Person", "2000-01-01")), http.StatusForbidden, "permission_denied")
	expectProblem(t, pr.patch("/api/v1/patients/"+id, map[string]any{"suburb": "Westmead"}), http.StatusForbidden, "permission_denied")
	expectProblem(t, pr.post("/api/v1/patients/"+id+"/archive", nil), http.StatusForbidden, "permission_denied")
	expectProblem(t, pr.post("/api/v1/patients/"+id+"/restore", nil), http.StatusForbidden, "permission_denied")
}

// Task 2.6: create validation and PATCH semantics over HTTP.
func TestPatientCreateAndPatch(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "HTTP Patient Patch")
	c := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleFrontDesk).Email)

	// Missing required fields are a 422 naming each field, not a 400.
	pb := expectProblem(t, c.post("/api/v1/patients", map[string]any{"first_name": "Linh"}), http.StatusUnprocessableEntity, "validation_failed")
	var fields []string
	for _, e := range pb.Errors {
		fields = append(fields, e.Field)
	}
	if !slices.Contains(fields, "last_name") || !slices.Contains(fields, "date_of_birth") {
		t.Errorf("fields = %v, want last_name and date_of_birth", fields)
	}
	expectProblem(t, c.post("/api/v1/patients", map[string]any{"last_name": "X", "date_of_birth": "1990-01-01", "sex": "unknown"}),
		http.StatusUnprocessableEntity, "validation_failed")

	in := newPatient("Linh", "Nguyen", "1988-03-14")
	in["suburb"], in["mobile_phone"], in["state"] = "Parramatta", "0491 570 006", "NSW"
	var p gen.Patient
	expect(t, c.post("/api/v1/patients", in), http.StatusCreated, &p)
	path := "/api/v1/patients/" + p.Id.String()

	var got gen.Patient
	expect(t, c.patch(path, map[string]any{"mobile_phone": "0491 570 156", "suburb": nil}), http.StatusOK, &got)
	if got.MobilePhone != "0491 570 156" || got.Suburb != "" || got.State != gen.StateNSW || got.FirstName != "Linh" {
		t.Errorf("after patch = %+v", got)
	}
	expectProblem(t, c.patch(path, map[string]any{"last_name": nil}), http.StatusUnprocessableEntity, "validation_failed")
	pb = expectProblem(t, c.patch(path, map[string]any{"patient_number": 2000}), http.StatusUnprocessableEntity, "validation_failed")
	if len(pb.Errors) != 1 || pb.Errors[0].Field != "patient_number" {
		t.Errorf("errors = %+v, want patient_number", pb.Errors)
	}
}

// Task 2.6 / patients "Possible duplicate detection": the 409 problem body.
func TestPatientPossibleDuplicateProblem(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "HTTP Patient Duplicate")
	c := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleFrontDesk).Email)

	var orig gen.Patient
	expect(t, c.post("/api/v1/patients", newPatient("Linh", "Nguyen", "1988-03-14")), http.StatusCreated, &orig)

	r := c.post("/api/v1/patients", newPatient("linh", "nguyen ", "1988-03-14"))
	var pb gen.PossibleDuplicateProblem
	expectProblem(t, r, http.StatusConflict, "possible-duplicate")
	if err := json.Unmarshal(r.Body, &pb); err != nil {
		t.Fatal(err)
	}
	if len(pb.Matches) != 1 {
		t.Fatalf("matches = %+v, want 1", pb.Matches)
	}
	m := pb.Matches[0]
	if m.Id != orig.Id || m.PatientNumber != orig.PatientNumber || m.FirstName != "Linh" || m.LastName != "Nguyen" || m.DateOfBirth.String() != "1988-03-14" {
		t.Errorf("match = %+v", m)
	}

	in := newPatient("linh", "nguyen ", "1988-03-14")
	in["confirm_not_duplicate"] = true
	var dup gen.Patient
	expect(t, c.post("/api/v1/patients", in), http.StatusCreated, &dup)
	if dup.PatientNumber != orig.PatientNumber+1 {
		t.Errorf("confirmed duplicate number %d, want %d", dup.PatientNumber, orig.PatientNumber+1)
	}
}

// Task 2.6 / patients "Restricted member finds a patient from another location".
func TestRestrictedMemberSeesOtherLocationsPatients(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "HTTP Patient Locations")
	parra := testdb.CreateLocation(t, h.env.Pool, org, "Parramatta")
	chats := testdb.CreateLocation(t, h.env.Pool, org, "Chatswood")
	owner := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner).Email)
	restricted := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleFrontDesk, parra).Email)

	in := newPatient("Linh", "Nguyen", "1988-03-14")
	in["home_location_id"] = chats
	var p gen.Patient
	expect(t, owner.post("/api/v1/patients", in), http.StatusCreated, &p)

	var list gen.PatientList
	expect(t, restricted.get("/api/v1/patients?q=nguyen"), http.StatusOK, &list)
	if !slices.Equal(patientIDs(list), []uuid.UUID{p.Id}) {
		t.Fatalf("restricted search = %v, want %s", patientIDs(list), p.Id)
	}
	var got gen.Patient
	expect(t, restricted.patch("/api/v1/patients/"+p.Id.String(), map[string]any{"mobile_phone": "0491 570 110"}), http.StatusOK, &got)
	if got.HomeLocationId == nil || *got.HomeLocationId != chats {
		t.Errorf("home location changed: %v", got.HomeLocationId)
	}
}

// Task 2.6: delta sync pages through changes, including an archive.
func TestPatientDeltaSyncAfterArchive(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "HTTP Patient Sync")
	c := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, org, access.RoleFrontDesk).Email)

	since := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	var created []gen.Patient
	for _, n := range []string{"Adams", "Brown", "Clark"} {
		var p gen.Patient
		expect(t, c.post("/api/v1/patients", newPatient("Pat", n, "1990-01-01")), http.StatusCreated, &p)
		created = append(created, p)
	}
	var archived gen.Patient
	expect(t, c.post("/api/v1/patients/"+created[0].Id.String()+"/archive", nil), http.StatusOK, &archived)
	if archived.ArchivedAt == nil {
		t.Fatal("archive response has no archived_at")
	}
	expect(t, c.post("/api/v1/patients/"+created[0].Id.String()+"/archive", nil), http.StatusOK, &archived)

	var got []uuid.UUID
	url := "/api/v1/patients?limit=2&updated_since=" + since
	for page := 0; page < 3; page++ {
		var list gen.PatientList
		expect(t, c.get(url), http.StatusOK, &list)
		if list.SyncUntil == nil {
			t.Fatal("no sync_until in delta sync")
		}
		got = append(got, patientIDs(list)...)
		if list.NextCursor == nil {
			break
		}
		url = "/api/v1/patients?limit=2&updated_since=" + since + "&cursor=" + *list.NextCursor
	}
	want := []uuid.UUID{created[1].Id, created[2].Id, created[0].Id} // archived one was modified last
	if !slices.Equal(got, want) {
		t.Errorf("delta pages = %v, want %v", got, want)
	}

	expectProblem(t, c.get("/api/v1/patients?q=adams&updated_since="+since), http.StatusUnprocessableEntity, "validation_failed")
}

// Task 2.6 / patients "Read another organisation's patient".
func TestOtherOrganisationsPatientIs404(t *testing.T) {
	h := newHarness(t)
	orgA := testdb.CreateOrg(t, h.env.Pool, "HTTP Patients A")
	orgB := testdb.CreateOrg(t, h.env.Pool, "HTTP Patients B")
	a := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, orgA, access.RoleOwner).Email)
	b := h.signedIn(t, testdb.CreateMember(t, h.env.Pool, orgB, access.RoleOwner).Email)

	var p gen.Patient
	expect(t, a.post("/api/v1/patients", newPatient("Linh", "Nguyen", "1988-03-14")), http.StatusCreated, &p)
	path := "/api/v1/patients/" + p.Id.String()

	expectProblem(t, b.get(path), http.StatusNotFound, "not_found")
	expectProblem(t, b.patch(path, map[string]any{"suburb": "X"}), http.StatusNotFound, "not_found")
	expectProblem(t, b.post(path+"/archive", nil), http.StatusNotFound, "not_found")
	expectProblem(t, b.post(path+"/restore", nil), http.StatusNotFound, "not_found")

	var list gen.PatientList
	expect(t, b.get("/api/v1/patients?q=nguyen"), http.StatusOK, &list)
	if len(list.Items) != 0 {
		t.Errorf("organisation B sees %d of A's patients", len(list.Items))
	}
}
