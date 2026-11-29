package patients

import (
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/platform/apperr"
	"dentalsaas/internal/store"
)

// Opt is one input field: absent (Set false, meaning unchanged), null (Set and Null, meaning
// cleared) or a value.
type Opt[T any] struct {
	Set, Null bool
	Value     T
}

// Val is a provided value.
func Val[T any](v T) Opt[T] { return Opt[T]{Set: true, Value: v} }

// Null is an explicit null.
func Null[T any]() Opt[T] { return Opt[T]{Set: true, Null: true} }

// PtrOpt is a value when p is non-nil and absent otherwise (create requests have no nulls).
func PtrOpt[T any](p *T) Opt[T] {
	if p == nil {
		return Opt[T]{}
	}
	return Val(*p)
}

// Input carries create or PATCH fields as the client sent them.
type Input struct {
	Title, FirstName, MiddleNames, LastName, PreferredName Opt[string]
	DateOfBirth                                            Opt[string] // YYYY-MM-DD
	Sex                                                    Opt[string]
	MobilePhone, HomePhone, Email                          Opt[string]
	AddressLine1, AddressLine2, Suburb, State, Postcode    Opt[string]
	HomeLocationID                                         Opt[uuid.UUID]
	// PatientNumberSent is true when the client sent a patient number, which is never accepted.
	PatientNumberSent bool
}

// Fields are a patient's editable values after trimming. Optional text is "" when not recorded
// (as stored), and HomeLocationID is uuid.Nil when there is none, so Fields compare with ==.
type Fields struct {
	Title, FirstName, MiddleNames, LastName, PreferredName string
	DateOfBirth                                            time.Time // midnight UTC; zero when missing
	Sex                                                    string
	MobilePhone, HomePhone, Email                          string
	AddressLine1, AddressLine2, Suburb, State, Postcode    string
	HomeLocationID                                         uuid.UUID
}

const (
	SexNotStated = "not_stated"
	dateLayout   = "2006-01-02"
	maxFieldLen  = 200
)

var (
	minDateOfBirth = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	validSex       = map[string]bool{"female": true, "male": true, "other": true, SexNotStated: true}
	validState     = map[string]bool{"NSW": true, "VIC": true, "QLD": true, "WA": true, "SA": true, "TAS": true, "ACT": true, "NT": true}
	phonePattern   = regexp.MustCompile(`^\+?[0-9 ()\-]+$`)
	postcodeRegexp = regexp.MustCompile(`^[0-9]{4}$`)
)

// NewFields are the starting values for a new patient.
func NewFields() Fields { return Fields{Sex: SexNotStated} }

func fieldsOf(p store.Patient) Fields {
	f := Fields{
		Title: p.Title, FirstName: p.FirstName, MiddleNames: p.MiddleNames, LastName: p.LastName,
		PreferredName: p.PreferredName, DateOfBirth: p.DateOfBirth.UTC(), Sex: p.Sex,
		MobilePhone: p.MobilePhone, HomePhone: p.HomePhone, Email: p.Email,
		AddressLine1: p.AddressLine1, AddressLine2: p.AddressLine2, Suburb: p.Suburb,
		State: p.State, Postcode: p.Postcode,
	}
	if p.HomeLocationID != nil {
		f.HomeLocationID = *p.HomeLocationID
	}
	return f
}

// Apply overlays in onto f and validates the result against today's date (midnight UTC of the
// practice's calendar day). Absent fields keep their value; null clears optional fields and is
// rejected for required ones. Every problem is reported together as one 422.
func (f Fields) Apply(in Input, today time.Time) (Fields, error) {
	var errs apperr.Fields

	text := func(dst *string, o Opt[string]) {
		switch {
		case !o.Set:
		case o.Null:
			*dst = ""
		default:
			*dst = strings.TrimSpace(o.Value)
		}
	}
	text(&f.Title, in.Title)
	text(&f.FirstName, in.FirstName)
	text(&f.MiddleNames, in.MiddleNames)
	text(&f.LastName, in.LastName)
	text(&f.PreferredName, in.PreferredName)
	text(&f.MobilePhone, in.MobilePhone)
	text(&f.HomePhone, in.HomePhone)
	text(&f.Email, in.Email)
	text(&f.AddressLine1, in.AddressLine1)
	text(&f.AddressLine2, in.AddressLine2)
	text(&f.Suburb, in.Suburb)
	text(&f.Postcode, in.Postcode)
	text(&f.State, in.State)
	f.State = strings.ToUpper(f.State)
	text(&f.Sex, in.Sex)
	if f.Sex == "" {
		f.Sex = SexNotStated // null or empty clears to "not stated"
	}
	if in.HomeLocationID.Set {
		f.HomeLocationID = uuid.Nil
		if !in.HomeLocationID.Null {
			f.HomeLocationID = in.HomeLocationID.Value
		}
	}

	dobInvalid := false
	if o := in.DateOfBirth; o.Set {
		f.DateOfBirth = time.Time{}
		if v := strings.TrimSpace(o.Value); !o.Null && v != "" {
			d, err := time.Parse(dateLayout, v)
			if err != nil {
				errs.Add("date_of_birth", "must be a date in YYYY-MM-DD form")
				dobInvalid = true
			} else {
				f.DateOfBirth = d
			}
		}
	}

	if in.PatientNumberSent {
		errs.Add("patient_number", "cannot be changed")
	}
	if f.LastName == "" {
		errs.Add("last_name", "is required")
	}
	switch {
	case dobInvalid:
	case f.DateOfBirth.IsZero():
		errs.Add("date_of_birth", "is required")
	case f.DateOfBirth.Before(minDateOfBirth):
		errs.Add("date_of_birth", "must be on or after 1900-01-01")
	case f.DateOfBirth.After(today):
		errs.Add("date_of_birth", "must not be in the future")
	}
	if !validSex[f.Sex] {
		errs.Add("sex", "must be one of female, male, other or not_stated")
	}
	for _, ph := range []struct{ name, v string }{{"mobile_phone", f.MobilePhone}, {"home_phone", f.HomePhone}} {
		if ph.v != "" && (!phonePattern.MatchString(ph.v) || !strings.ContainsAny(ph.v, "0123456789")) {
			errs.Add(ph.name, "may contain only digits, spaces, brackets, hyphens and a leading +")
		}
	}
	if f.Email != "" {
		if a, err := mail.ParseAddress(f.Email); err != nil || a.Address != f.Email {
			errs.Add("email", "is not a valid email address")
		}
	}
	if f.State != "" && !validState[f.State] {
		errs.Add("state", "must be one of NSW, VIC, QLD, WA, SA, TAS, ACT or NT")
	}
	if f.Postcode != "" && !postcodeRegexp.MatchString(f.Postcode) {
		errs.Add("postcode", "must be four digits")
	}
	for _, t := range []struct{ name, v string }{
		{"title", f.Title}, {"first_name", f.FirstName}, {"middle_names", f.MiddleNames},
		{"last_name", f.LastName}, {"preferred_name", f.PreferredName},
		{"mobile_phone", f.MobilePhone}, {"home_phone", f.HomePhone}, {"email", f.Email},
		{"address_line1", f.AddressLine1}, {"address_line2", f.AddressLine2}, {"suburb", f.Suburb},
	} {
		if len(t.v) > maxFieldLen {
			errs.Add(t.name, "must be at most 200 characters")
		}
	}
	return f, errs.Err()
}

// homeLocation is the pointer form stored in the database.
func (f Fields) homeLocation() *uuid.UUID {
	if f.HomeLocationID == uuid.Nil {
		return nil
	}
	id := f.HomeLocationID
	return &id
}

// auditValues lists every field as it appears in audit details, in a stable order.
func (f Fields) auditValues() []struct {
	name string
	v    any
} {
	var loc any
	if f.HomeLocationID != uuid.Nil {
		loc = f.HomeLocationID.String()
	}
	var dob any
	if !f.DateOfBirth.IsZero() {
		dob = f.DateOfBirth.Format(dateLayout)
	}
	return []struct {
		name string
		v    any
	}{
		{"title", f.Title}, {"first_name", f.FirstName}, {"middle_names", f.MiddleNames},
		{"last_name", f.LastName}, {"preferred_name", f.PreferredName}, {"date_of_birth", dob},
		{"sex", f.Sex}, {"mobile_phone", f.MobilePhone}, {"home_phone", f.HomePhone},
		{"email", f.Email}, {"address_line1", f.AddressLine1}, {"address_line2", f.AddressLine2},
		{"suburb", f.Suburb}, {"state", f.State}, {"postcode", f.Postcode},
		{"home_location_id", loc},
	}
}
