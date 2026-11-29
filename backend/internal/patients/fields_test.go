package patients

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/platform/apperr"
)

var testToday = time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)

func day(s string) time.Time {
	d, err := time.Parse(dateLayout, s)
	if err != nil {
		panic(err)
	}
	return d
}

// validInput is a create request that passes every rule.
func validInput() Input {
	return Input{LastName: Val("Nguyen"), FirstName: Val("Linh"), DateOfBirth: Val("1988-03-14")}
}

// fieldErrors returns the invalid field names and their messages.
func fieldErrors(t *testing.T, err error) map[string]string {
	t.Helper()
	if err == nil {
		return nil
	}
	e, ok := apperr.As(err)
	if !ok || e.Kind != apperr.KindValidation {
		t.Fatalf("error %v is not a validation error", err)
	}
	out := map[string]string{}
	for _, f := range e.Fields {
		out[f.Field] = f.Message
	}
	return out
}

// Spec "Patient records" and "Patient field validation".
func TestApplyCreateRules(t *testing.T) {
	long := strings.Repeat("x", 201)
	cases := []struct {
		name    string
		edit    func(*Input)
		bad     []string // invalid fields expected; nil = valid
		want    func(Fields) bool
		comment string
	}{
		{name: "valid", edit: func(*Input) {}},
		{name: "single name", edit: func(in *Input) { in.FirstName = Opt[string]{}; in.LastName = Val("Madonna") },
			want: func(f Fields) bool { return f.FirstName == "" && f.LastName == "Madonna" }},
		{name: "missing last name and dob", edit: func(in *Input) { in.LastName = Opt[string]{}; in.DateOfBirth = Opt[string]{} },
			bad: []string{"last_name", "date_of_birth"}},
		{name: "blank last name", edit: func(in *Input) { in.LastName = Val("   ") }, bad: []string{"last_name"}},
		{name: "empty dob", edit: func(in *Input) { in.DateOfBirth = Val("") }, bad: []string{"date_of_birth"}},
		{name: "malformed dob", edit: func(in *Input) { in.DateOfBirth = Val("14/03/1988") }, bad: []string{"date_of_birth"}},
		{name: "impossible dob", edit: func(in *Input) { in.DateOfBirth = Val("2001-02-29") }, bad: []string{"date_of_birth"}},
		{name: "dob tomorrow", edit: func(in *Input) { in.DateOfBirth = Val("2026-11-27") }, bad: []string{"date_of_birth"}},
		{name: "dob today", edit: func(in *Input) { in.DateOfBirth = Val("2026-11-26") }},
		{name: "dob 1900-01-01", edit: func(in *Input) { in.DateOfBirth = Val("1900-01-01") }},
		{name: "dob 1899-12-31", edit: func(in *Input) { in.DateOfBirth = Val("1899-12-31") }, bad: []string{"date_of_birth"}},
		{name: "sex defaults", edit: func(*Input) {}, want: func(f Fields) bool { return f.Sex == SexNotStated }},
		{name: "sex female", edit: func(in *Input) { in.Sex = Val("female") }, want: func(f Fields) bool { return f.Sex == "female" }},
		{name: "sex unknown", edit: func(in *Input) { in.Sex = Val("unknown") }, bad: []string{"sex"}},
		{name: "email ok", edit: func(in *Input) { in.Email = Val("linh@example.com") }},
		{name: "email bad", edit: func(in *Input) { in.Email = Val("linh@") }, bad: []string{"email"}},
		{name: "email with name", edit: func(in *Input) { in.Email = Val("Linh <linh@example.com>") }, bad: []string{"email"}},
		{name: "phones ok", edit: func(in *Input) { in.MobilePhone = Val("0412 345 678"); in.HomePhone = Val("+61 (2) 9876-5432") }},
		{name: "phone letters", edit: func(in *Input) { in.MobilePhone = Val("0412 ABC") }, bad: []string{"mobile_phone"}},
		{name: "phone inner plus", edit: func(in *Input) { in.HomePhone = Val("02+9876") }, bad: []string{"home_phone"}},
		{name: "phone no digits", edit: func(in *Input) { in.HomePhone = Val("()") }, bad: []string{"home_phone"}},
		{name: "state ok, lower-case accepted", edit: func(in *Input) { in.State = Val("nsw") }, want: func(f Fields) bool { return f.State == "NSW" }},
		{name: "state bad", edit: func(in *Input) { in.State = Val("NZ") }, bad: []string{"state"}},
		{name: "postcode ok", edit: func(in *Input) { in.Postcode = Val("2150") }},
		{name: "postcode five digits", edit: func(in *Input) { in.Postcode = Val("20000") }, bad: []string{"postcode"}},
		{name: "postcode letters", edit: func(in *Input) { in.Postcode = Val("2l50") }, bad: []string{"postcode"}},
		{name: "too long", edit: func(in *Input) { in.Suburb = Val(long) }, bad: []string{"suburb"}},
		{name: "trims", edit: func(in *Input) {
			in.FirstName = Val("  linh ")
			in.LastName = Val(" nguyen  ")
			in.DateOfBirth = Val(" 1988-03-14 ")
		},
			want: func(f Fields) bool {
				return f.FirstName == "linh" && f.LastName == "nguyen" && f.DateOfBirth.Equal(day("1988-03-14"))
			}},
		{name: "home location", edit: func(in *Input) { in.HomeLocationID = Val(uuid.MustParse("00000000-0000-0000-0000-0000000000aa")) },
			want: func(f Fields) bool { return f.homeLocation() != nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.edit(&in)
			f, err := NewFields().Apply(in, testToday)
			got := fieldErrors(t, err)
			if len(got) != len(tc.bad) {
				t.Fatalf("invalid fields = %v, want %v", got, tc.bad)
			}
			for _, name := range tc.bad {
				if _, ok := got[name]; !ok {
					t.Fatalf("invalid fields = %v, want %v", got, tc.bad)
				}
			}
			if tc.want != nil && !tc.want(f) {
				t.Fatalf("fields = %+v", f)
			}
		})
	}
}

// Spec "Updating patients" and "Number cannot be changed".
func TestApplyPatchRules(t *testing.T) {
	cur, err := NewFields().Apply(Input{
		LastName: Val("Nguyen"), FirstName: Val("Linh"), DateOfBirth: Val("1988-03-14"),
		MobilePhone: Val("0412 345 678"), Suburb: Val("Parramatta"), Sex: Val("female"),
		HomeLocationID: Val(uuid.MustParse("00000000-0000-0000-0000-0000000000aa")),
	}, testToday)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		in   Input
		bad  string
		want func(Fields) bool
	}{
		{name: "absent keeps everything", in: Input{}, want: func(f Fields) bool { return f == cur }},
		{name: "change mobile only", in: Input{MobilePhone: Val("0412 000 111")},
			want: func(f Fields) bool { c := cur; c.MobilePhone = "0412 000 111"; return f == c }},
		{name: "null clears optional", in: Input{Suburb: Null[string](), HomeLocationID: Null[uuid.UUID]()},
			want: func(f Fields) bool { return f.Suburb == "" && f.homeLocation() == nil && f.LastName == "Nguyen" }},
		{name: "null sex is not stated", in: Input{Sex: Null[string]()}, want: func(f Fields) bool { return f.Sex == SexNotStated }},
		{name: "null last name", in: Input{LastName: Null[string]()}, bad: "last_name"},
		{name: "empty last name", in: Input{LastName: Val("")}, bad: "last_name"},
		{name: "null dob", in: Input{DateOfBirth: Null[string]()}, bad: "date_of_birth"},
		{name: "future dob", in: Input{DateOfBirth: Val("2030-01-01")}, bad: "date_of_birth"},
		{name: "patient number", in: Input{PatientNumberSent: true}, bad: "patient_number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := cur.Apply(tc.in, testToday)
			got := fieldErrors(t, err)
			if tc.bad != "" {
				if _, ok := got[tc.bad]; !ok || len(got) != 1 {
					t.Fatalf("invalid fields = %v, want only %s", got, tc.bad)
				}
				return
			}
			if len(got) != 0 {
				t.Fatalf("unexpected errors %v", got)
			}
			if !tc.want(f) {
				t.Fatalf("fields = %+v", f)
			}
		})
	}
}
