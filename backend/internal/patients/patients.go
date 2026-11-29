// Package patients manages patient records: registration with patient numbers and duplicate
// detection, updates, archive and restore, and list/search.
//
// Every read of patient data is audited in the same transaction as the read (design P6), so the
// store's patient queries must only be called from this package.
package patients

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	_ "time/tzdata" // IANA zone database embedded so "today" works on every OS

	"github.com/google/uuid"

	"dentalsaas/internal/access"
	"dentalsaas/internal/platform/apperr"
	"dentalsaas/internal/platform/audit"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/httpx"
	"dentalsaas/internal/platform/ids"
	"dentalsaas/internal/store"
)

type Service struct {
	DB  *db.Pool
	Now func() time.Time
	// Record writes audit entries; tests replace it to simulate a failed audit write.
	Record func(ctx context.Context, tx *db.Tx, e audit.Event) error
}

func New(pool *db.Pool) *Service {
	return &Service{DB: pool, Now: time.Now, Record: audit.Record}
}

// calendarZone decides which calendar day "today" is for date-of-birth checks. Sydney is ahead
// of every mainland Australian zone, so a baby born today anywhere in Australia is accepted.
var calendarZone, _ = time.LoadLocation("Australia/Sydney")

func (s *Service) today() time.Time {
	y, m, d := s.Now().In(calendarZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Match is one possible duplicate, returned in the 409 problem's matches.
type Match struct {
	ID            uuid.UUID `json:"id"`
	PatientNumber int32     `json:"patient_number"`
	FirstName     string    `json:"first_name"`
	LastName      string    `json:"last_name"`
	DateOfBirth   string    `json:"date_of_birth"`
}

const possibleDuplicate = "possible-duplicate"

// IsPossibleDuplicate reports whether err is the 409 returned for a possible duplicate.
func IsPossibleDuplicate(err error) bool {
	e, ok := apperr.As(err)
	return ok && e.Kind == apperr.KindConflict && e.Code == possibleDuplicate
}

// get loads a patient; other organisations' patients are hidden by RLS and look missing.
func get(ctx context.Context, tx *db.Tx, id uuid.UUID) (store.Patient, error) {
	pat, err := tx.GetPatient(ctx, id)
	if db.IsNoRows(err) {
		return store.Patient{}, apperr.NotFound("Patient")
	}
	return pat, err
}

// checkHomeLocation requires a non-archived location of the caller's organisation. Location
// restrictions do not apply: patients are organisation-wide (design P7).
func checkHomeLocation(ctx context.Context, tx *db.Tx, id uuid.UUID) error {
	loc, err := tx.GetLocation(ctx, id)
	if db.IsNoRows(err) {
		return apperr.Validation(apperr.FieldError{Field: "home_location_id", Message: "is not a location of this organisation"})
	}
	if err != nil {
		return err
	}
	if loc.ArchivedAt != nil {
		return apperr.Validation(apperr.FieldError{Field: "home_location_id", Message: "is an archived location"})
	}
	return nil
}

// changes lists the fields that differ between old and new with their before/after values.
func changes(old, new Fields) audit.Changes {
	ch := audit.Changes{}
	o, n := old.auditValues(), new.auditValues()
	for i := range o {
		ch.Diff(o[i].name, o[i].v, n[i].v)
	}
	return ch
}

func (s *Service) event(p access.Principal, action string, id uuid.UUID, details map[string]any) audit.Event {
	return audit.Event{
		OrgID: p.OrgID, ActorID: p.UserID, Action: action,
		TargetType: "patient", TargetID: id, Details: details,
	}
}

// Create registers a patient. Unless confirmNotDuplicate is set, an active patient with the
// same first name, last name and date of birth makes it fail with a possible-duplicate 409.
func (s *Service) Create(ctx context.Context, in Input, confirmNotDuplicate bool) (store.Patient, error) {
	p, err := access.Require(ctx, access.PermPatientsManage)
	if err != nil {
		return store.Patient{}, err
	}
	f, err := NewFields().Apply(in, s.today())
	if err != nil {
		return store.Patient{}, err
	}

	var pat store.Patient
	err = s.DB.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		if f.HomeLocationID != uuid.Nil {
			if err := checkHomeLocation(ctx, tx, f.HomeLocationID); err != nil {
				return err
			}
		}
		if !confirmNotDuplicate {
			rows, err := tx.FindPossibleDuplicates(ctx, store.FindPossibleDuplicatesParams{
				FirstName: f.FirstName, LastName: f.LastName, DateOfBirth: f.DateOfBirth,
			})
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				matches := make([]Match, len(rows))
				for i, r := range rows {
					matches[i] = Match{r.ID, r.PatientNumber, r.FirstName, r.LastName, r.DateOfBirth.Format(dateLayout)}
				}
				return apperr.Conflict(possibleDuplicate,
					"An active patient has the same name and date of birth. Confirm this is a different person to create them.").
					WithExtension("matches", matches)
			}
		}
		number, err := tx.NextPatientNumber(ctx, p.OrgID)
		if err != nil {
			return err
		}
		pat, err = tx.CreatePatient(ctx, store.CreatePatientParams{
			ID: ids.New(), OrgID: p.OrgID, PatientNumber: number,
			Title: f.Title, FirstName: f.FirstName, MiddleNames: f.MiddleNames, LastName: f.LastName,
			PreferredName: f.PreferredName, DateOfBirth: f.DateOfBirth, Sex: f.Sex,
			MobilePhone: f.MobilePhone, HomePhone: f.HomePhone, Email: f.Email,
			AddressLine1: f.AddressLine1, AddressLine2: f.AddressLine2, Suburb: f.Suburb,
			State: f.State, Postcode: f.Postcode, HomeLocationID: f.homeLocation(),
		})
		if err != nil {
			return err
		}
		details := map[string]any{"patient_number": number, "changes": changes(Fields{}, f)}
		if confirmNotDuplicate {
			details["confirmed_not_duplicate"] = true
		}
		return s.Record(ctx, tx, s.event(p, "patient.created", pat.ID, details))
	})
	return pat, err
}

// Get returns one patient and records that the caller viewed it.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (store.Patient, error) {
	p, err := access.Require(ctx, access.PermPatientsRead)
	if err != nil {
		return store.Patient{}, err
	}
	var pat store.Patient
	err = s.DB.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		if pat, err = get(ctx, tx, id); err != nil {
			return err
		}
		return s.Record(ctx, tx, s.event(p, "patient.viewed", id, nil))
	})
	if err != nil {
		return store.Patient{}, err
	}
	return pat, nil
}

// Update applies a PATCH. A request that changes nothing still returns the patient, so it is
// audited as a view.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in Input) (store.Patient, error) {
	p, err := access.Require(ctx, access.PermPatientsManage)
	if err != nil {
		return store.Patient{}, err
	}
	var pat store.Patient
	err = s.DB.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		cur, err := get(ctx, tx, id)
		if err != nil {
			return err
		}
		old := fieldsOf(cur)
		f, err := old.Apply(in, s.today())
		if err != nil {
			return err
		}
		if f == old {
			pat = cur
			return s.Record(ctx, tx, s.event(p, "patient.viewed", id, nil))
		}
		if f.HomeLocationID != old.HomeLocationID && f.HomeLocationID != uuid.Nil {
			if err := checkHomeLocation(ctx, tx, f.HomeLocationID); err != nil {
				return err
			}
		}
		pat, err = tx.UpdatePatient(ctx, store.UpdatePatientParams{
			ID: id, Title: f.Title, FirstName: f.FirstName, MiddleNames: f.MiddleNames,
			LastName: f.LastName, PreferredName: f.PreferredName, DateOfBirth: f.DateOfBirth,
			Sex: f.Sex, MobilePhone: f.MobilePhone, HomePhone: f.HomePhone, Email: f.Email,
			AddressLine1: f.AddressLine1, AddressLine2: f.AddressLine2, Suburb: f.Suburb,
			State: f.State, Postcode: f.Postcode, HomeLocationID: f.homeLocation(),
		})
		if err != nil {
			return err
		}
		return s.Record(ctx, tx, s.event(p, "patient.updated", id, map[string]any{"changes": changes(old, f)}))
	})
	if err != nil {
		return store.Patient{}, err
	}
	return pat, nil
}

// Archive hides a patient from default lists. Archiving an archived patient returns it
// unchanged (audited as a view), so retries are safe.
func (s *Service) Archive(ctx context.Context, id uuid.UUID) (store.Patient, error) {
	return s.setArchived(ctx, id, true)
}

// Restore returns an archived patient to default lists. Restoring an active patient returns it
// unchanged. The duplicate check does not apply.
func (s *Service) Restore(ctx context.Context, id uuid.UUID) (store.Patient, error) {
	return s.setArchived(ctx, id, false)
}

func (s *Service) setArchived(ctx context.Context, id uuid.UUID, archive bool) (store.Patient, error) {
	p, err := access.Require(ctx, access.PermPatientsManage)
	if err != nil {
		return store.Patient{}, err
	}
	var pat store.Patient
	err = s.DB.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		cur, err := get(ctx, tx, id)
		if err != nil {
			return err
		}
		if (cur.ArchivedAt != nil) == archive {
			pat = cur
			return s.Record(ctx, tx, s.event(p, "patient.viewed", id, nil))
		}
		action := "patient.restored"
		if archive {
			action = "patient.archived"
			pat, err = tx.ArchivePatient(ctx, id)
		} else {
			pat, err = tx.RestorePatient(ctx, id)
		}
		if err != nil {
			return err
		}
		return s.Record(ctx, tx, s.event(p, action, id, map[string]any{"patient_number": cur.PatientNumber}))
	})
	if err != nil {
		return store.Patient{}, err
	}
	return pat, nil
}

type ListParams struct {
	Limit           *int
	Cursor          *string
	UpdatedSince    *time.Time
	IncludeArchived bool
	HomeLocationID  *uuid.UUID
	Q               *string
}

type ListResult struct {
	Items      []store.Patient
	NextCursor *string
	SyncUntil  *time.Time // set in delta-sync mode
}

// nameKey is the cursor key for the name ordering.
type nameKey struct {
	Last  string `json:"l"`
	First string `json:"f"`
}

// List returns a page of patients, optionally searched, and records one patient.listed entry.
func (s *Service) List(ctx context.Context, params ListParams) (ListResult, error) {
	var res ListResult
	p, err := access.Require(ctx, access.PermPatientsRead)
	if err != nil {
		return res, err
	}
	limit, err := httpx.Limit(params.Limit)
	if err != nil {
		return res, err
	}
	cur, err := httpx.DecodeCursor(params.Cursor)
	if err != nil {
		return res, err
	}
	q := ""
	if params.Q != nil {
		q = strings.TrimSpace(*params.Q)
	}
	if q != "" && params.UpdatedSince != nil {
		return res, apperr.Validation(apperr.FieldError{Field: "q", Message: "cannot be combined with updated_since"})
	}

	err = s.DB.InTenantTx(ctx, p.Tenant(), func(tx *db.Tx) error {
		var err error
		if params.UpdatedSince != nil {
			err = s.listUpdatedSince(ctx, tx, params, limit, cur, &res)
		} else {
			err = s.listByName(ctx, tx, params, q, limit, cur, &res)
		}
		if err != nil {
			return err
		}
		details := map[string]any{
			"q": nilIfEmpty(q), "include_archived": params.IncludeArchived,
			"updated_since": params.UpdatedSince, "home_location_id": params.HomeLocationID,
			"limit": limit, "returned": len(res.Items),
		}
		return s.Record(ctx, tx, s.event(p, "patient.listed", uuid.Nil, details))
	})
	if err != nil {
		return ListResult{}, err
	}
	return res, nil
}

func (s *Service) listByName(ctx context.Context, tx *db.Tx, params ListParams, q string, limit int32, cur *httpx.Cursor, res *ListResult) error {
	arg := store.ListPatientsByNameParams{
		IncludeArchived: params.IncludeArchived, HomeLocationID: params.HomeLocationID, RowLimit: limit + 1,
	}
	if q != "" {
		sr := parseSearch(q)
		arg.Dob, arg.Number, arg.PhoneDigits, arg.NamePrefix = sr.DOB, sr.Number, sr.PhoneDigits, sr.NamePrefix
	}
	if cur != nil {
		var k nameKey
		if err := json.Unmarshal([]byte(cur.Key), &k); err != nil {
			return apperr.Validation(apperr.FieldError{Field: "cursor", Message: "is invalid"})
		}
		arg.AfterLast, arg.AfterFirst, arg.AfterID = &k.Last, &k.First, &cur.ID
	}
	rows, err := tx.ListPatientsByName(ctx, arg)
	if err != nil {
		return err
	}
	var more bool
	res.Items, more = httpx.Page(rows, limit)
	if more {
		last := res.Items[len(res.Items)-1]
		key, _ := json.Marshal(nameKey{last.LastName, last.FirstName})
		res.NextCursor = httpx.EncodeCursor(string(key), last.ID)
	}
	return nil
}

func (s *Service) listUpdatedSince(ctx context.Context, tx *db.Tx, params ListParams, limit int32, cur *httpx.Cursor, res *ListResult) error {
	arg := store.ListPatientsUpdatedSinceParams{
		UpdatedSince: *params.UpdatedSince, HomeLocationID: params.HomeLocationID, RowLimit: limit + 1,
	}
	if cur != nil {
		t, err := httpx.ParseTimeKey(cur)
		if err != nil {
			return err
		}
		arg.AfterUpdated, arg.AfterID = t, &cur.ID
	}
	syncUntil := s.Now().Add(-httpx.SyncMargin).UTC()
	rows, err := tx.ListPatientsUpdatedSince(ctx, arg)
	if err != nil {
		return err
	}
	var more bool
	res.Items, more = httpx.Page(rows, limit)
	res.SyncUntil = &syncUntil
	if more {
		last := res.Items[len(res.Items)-1]
		res.NextCursor = httpx.EncodeCursor(httpx.TimeKey(last.UpdatedAt), last.ID)
	}
	return nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
