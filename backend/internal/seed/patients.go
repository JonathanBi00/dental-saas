package seed

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/store"
)

// Mobile numbers ACMA reserves for fiction ("Phone numbers for use in TV shows, films and
// creative works"). Never use made-up 04xx numbers: they may belong to a real person. Only the
// numbers confirmed on ACMA's page are listed; patients share them like family members would.
var fictionMobiles = []string{
	"0491 570 006", "0491 570 110", "0491 570 156", "0491 570 157",
	"0491 570 158", "0491 570 159", "0491 570 313",
}

type demoPatient struct {
	title, first, last, preferred, dob, sex string
	mobile                                  int // index into fictionMobiles, -1 for none
	street, suburb, postcode                string
	home                                    uuid.UUID
	archived                                bool
}

// demoPatients get numbers 1001.. in order and ids ...0401, ...0402 and so on (design P11).
// 1011 and 1012 share a name and date of birth: the duplicate warning can be demonstrated, and
// the second was created with confirmation. 1020 is archived.
var demoPatients = []demoPatient{
	{"Ms", "Ada", "Sampleton", "", "1985-04-12", "female", 0, "12 Example St", "Parramatta", "2150", ParramattaID, false},
	{"Mr", "Barnaby", "Testwood", "Barney", "1942-11-03", "male", 1, "3 Fictional Ave", "Westmead", "2145", ParramattaID, false},
	{"", "Clementine", "Demoford", "Clem", "2015-07-21", "female", 2, "45 Placeholder Rd", "Harris Park", "2150", ParramattaID, false},
	{"Dr", "Desmond", "Mockridge", "", "1968-02-29", "male", 3, "8 Imaginary Ln", "North Parramatta", "2151", ParramattaID, false},
	{"Mrs", "Evelyn", "Fakenham", "Evie", "1951-09-30", "female", -1, "", "Rydalmere", "2116", ParramattaID, false},
	{"", "Felix", "Notreal", "", "2020-01-15", "male", 4, "27 Storybook Cres", "Westmead", "2145", ParramattaID, false},
	{"Mx", "Gale", "Inventa", "", "1993-06-08", "other", 5, "6 Pretend Pl", "Parramatta", "2150", ParramattaID, false},
	{"Mr", "Hamish", "Sampleton", "", "1983-12-01", "male", 0, "12 Example St", "Parramatta", "2150", ParramattaID, false},
	{"Ms", "Iris", "Byline", "", "1977-03-19", "female", 6, "90 Draft St", "Sydney", "2000", SydneyID, false},
	{"Mr", "Jasper", "Quill", "Jas", "1999-10-10", "male", 1, "14 Manuscript Way", "Surry Hills", "2010", SydneyID, false},
	{"Ms", "Kiri", "Lorem", "", "1990-05-05", "female", 2, "2 Ipsum Rd", "Pyrmont", "2009", SydneyID, false},
	{"Ms", "Kiri", "Lorem", "", "1990-05-05", "female", -1, "77 Dolor St", "Ultimo", "2007", SydneyID, false},
	{"", "Leo", "Paperback", "", "2008-08-18", "male", 3, "5 Chapter Ln", "Glebe", "2037", SydneyID, false},
	{"Mrs", "Mabel", "Storyteller", "", "1940-12-25", "female", -1, "31 Fable Ct", "Darlinghurst", "2010", SydneyID, false},
	{"Mr", "Nico", "Pseudonym", "", "1972-04-04", "male", 4, "9 Alias Ave", "Redfern", "2016", SydneyID, false},
	{"Ms", "Opal", "Hypothetic", "", "2003-11-11", "female", 5, "18 Whatif St", "Newtown", "2042", SydneyID, false},
	{"", "Pip", "Characterson", "", "2012-02-02", "not_stated", 6, "60 Plot Rd", "Sydney", "2000", SydneyID, false},
	{"Mr", "Quentin", "Narrator", "Q", "1959-07-07", "male", -1, "4 Prologue Pl", "Haymarket", "2000", SydneyID, false},
	{"Ms", "Rosa", "Anecdote", "", "1988-09-09", "female", 0, "22 Epilogue St", "Parramatta", "2150", uuid.Nil, false},
	{"Mr", "Silas", "Bygone", "", "1946-01-31", "male", -1, "1 Yesteryear Rd", "Westmead", "2145", ParramattaID, true},
}

const firstPatientNumber = 1001

func patientID(i int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("01930000-0000-7000-8000-%012d", 401+i))
}

func seedPatients(ctx context.Context, tx *db.Tx, out io.Writer) error {
	created := 0
	archivedAt := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	for i, p := range demoPatients {
		dob, err := time.Parse("2006-01-02", p.dob)
		if err != nil {
			return err
		}
		arg := store.SeedPatientParams{
			ID: patientID(i), OrgID: OrgID, PatientNumber: int32(firstPatientNumber + i),
			Title: p.title, FirstName: p.first, LastName: p.last, PreferredName: p.preferred,
			DateOfBirth: dob, Sex: p.sex, AddressLine1: p.street, Suburb: p.suburb,
			State: "NSW", Postcode: p.postcode,
			Email: strings.ToLower(p.first+"."+p.last) + "@example.com",
		}
		if p.mobile >= 0 {
			arg.MobilePhone = fictionMobiles[p.mobile]
		}
		if p.home != uuid.Nil {
			home := p.home
			arg.HomeLocationID = &home
		}
		if p.archived {
			arg.ArchivedAt = &archivedAt
		}
		n, err := tx.SeedPatient(ctx, arg)
		if err != nil {
			return err
		}
		created += int(n)
	}
	last := int32(firstPatientNumber + len(demoPatients) - 1)
	if err := tx.RaisePatientNumberCounter(ctx, store.RaisePatientNumberCounterParams{OrgID: OrgID, LastNumber: last}); err != nil {
		return err
	}
	if created > 0 {
		fmt.Fprintf(out, "created patients      %d (numbers %d-%d)\n", created, firstPatientNumber, last)
	}
	return nil
}
