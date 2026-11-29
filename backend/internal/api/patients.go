package api

import (
	"context"

	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"dentalsaas/internal/api/gen"
	"dentalsaas/internal/patients"
	"dentalsaas/internal/store"
)

// Patient handlers only translate types: permission checks, validation and the audit entry for
// every read live in internal/patients.

func (s *Server) ListPatients(ctx context.Context, req gen.ListPatientsRequestObject) (gen.ListPatientsResponseObject, error) {
	p := req.Params
	res, err := s.d.Patients.List(ctx, patients.ListParams{
		Limit: p.Limit, Cursor: p.Cursor, UpdatedSince: p.UpdatedSince, Q: p.Q,
		HomeLocationID: p.HomeLocationId, IncludeArchived: p.IncludeArchived != nil && *p.IncludeArchived,
	})
	if err != nil {
		return nil, err
	}
	out := gen.ListPatients200JSONResponse{Items: make([]gen.Patient, len(res.Items)), NextCursor: res.NextCursor, SyncUntil: res.SyncUntil}
	for i, pat := range res.Items {
		out.Items[i] = toPatient(pat)
	}
	return out, nil
}

func (s *Server) CreatePatient(ctx context.Context, req gen.CreatePatientRequestObject) (gen.CreatePatientResponseObject, error) {
	b := req.Body
	in := patients.Input{
		Title: patients.PtrOpt(b.Title), FirstName: patients.PtrOpt(b.FirstName),
		MiddleNames: patients.PtrOpt(b.MiddleNames), LastName: patients.Val(b.LastName),
		PreferredName: patients.PtrOpt(b.PreferredName), DateOfBirth: patients.Val(b.DateOfBirth),
		MobilePhone: patients.PtrOpt(b.MobilePhone), HomePhone: patients.PtrOpt(b.HomePhone),
		Email: patients.PtrOpt(b.Email), AddressLine1: patients.PtrOpt(b.AddressLine1),
		AddressLine2: patients.PtrOpt(b.AddressLine2), Suburb: patients.PtrOpt(b.Suburb),
		Postcode: patients.PtrOpt(b.Postcode), HomeLocationID: patients.PtrOpt(b.HomeLocationId),
	}
	if b.Sex != nil {
		in.Sex = patients.Val(string(*b.Sex))
	}
	if b.State != nil {
		in.State = patients.Val(string(*b.State))
	}
	pat, err := s.d.Patients.Create(ctx, in, b.ConfirmNotDuplicate != nil && *b.ConfirmNotDuplicate)
	if err != nil {
		return nil, err
	}
	return gen.CreatePatient201JSONResponse(toPatient(pat)), nil
}

func (s *Server) GetPatient(ctx context.Context, req gen.GetPatientRequestObject) (gen.GetPatientResponseObject, error) {
	pat, err := s.d.Patients.Get(ctx, req.PatientId)
	if err != nil {
		return nil, err
	}
	return gen.GetPatient200JSONResponse(toPatient(pat)), nil
}

func (s *Server) UpdatePatient(ctx context.Context, req gen.UpdatePatientRequestObject) (gen.UpdatePatientResponseObject, error) {
	b := req.Body
	pat, err := s.d.Patients.Update(ctx, req.PatientId, patients.Input{
		Title: opt(b.Title), FirstName: opt(b.FirstName), MiddleNames: opt(b.MiddleNames),
		LastName: opt(b.LastName), PreferredName: opt(b.PreferredName), DateOfBirth: opt(b.DateOfBirth),
		Sex: opt(b.Sex), MobilePhone: opt(b.MobilePhone), HomePhone: opt(b.HomePhone), Email: opt(b.Email),
		AddressLine1: opt(b.AddressLine1), AddressLine2: opt(b.AddressLine2), Suburb: opt(b.Suburb),
		State: opt(b.State), Postcode: opt(b.Postcode), HomeLocationID: opt(b.HomeLocationId),
		PatientNumberSent: b.PatientNumber.IsSpecified(),
	})
	if err != nil {
		return nil, err
	}
	return gen.UpdatePatient200JSONResponse(toPatient(pat)), nil
}

func (s *Server) ArchivePatient(ctx context.Context, req gen.ArchivePatientRequestObject) (gen.ArchivePatientResponseObject, error) {
	pat, err := s.d.Patients.Archive(ctx, req.PatientId)
	if err != nil {
		return nil, err
	}
	return gen.ArchivePatient200JSONResponse(toPatient(pat)), nil
}

func (s *Server) RestorePatient(ctx context.Context, req gen.RestorePatientRequestObject) (gen.RestorePatientResponseObject, error) {
	pat, err := s.d.Patients.Restore(ctx, req.PatientId)
	if err != nil {
		return nil, err
	}
	return gen.RestorePatient200JSONResponse(toPatient(pat)), nil
}

// opt converts a PATCH field: absent, null or a value.
func opt[T any](n nullable.Nullable[T]) patients.Opt[T] {
	switch {
	case !n.IsSpecified():
		return patients.Opt[T]{}
	case n.IsNull():
		return patients.Null[T]()
	default:
		return patients.Val(n.MustGet())
	}
}

func toPatient(p store.Patient) gen.Patient {
	return gen.Patient{
		Id: p.ID, PatientNumber: int(p.PatientNumber), Title: p.Title, FirstName: p.FirstName,
		MiddleNames: p.MiddleNames, LastName: p.LastName, PreferredName: p.PreferredName,
		DateOfBirth: openapi_types.Date{Time: p.DateOfBirth}, Sex: gen.PatientSex(p.Sex),
		MobilePhone: p.MobilePhone, HomePhone: p.HomePhone, Email: p.Email,
		AddressLine1: p.AddressLine1, AddressLine2: p.AddressLine2, Suburb: p.Suburb,
		State: gen.AustralianState(p.State), Postcode: p.Postcode, HomeLocationId: p.HomeLocationID,
		ArchivedAt: utcPtr(p.ArchivedAt), CreatedAt: p.CreatedAt.UTC(), UpdatedAt: p.UpdatedAt.UTC(),
	}
}
