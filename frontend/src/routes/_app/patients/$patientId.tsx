import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowLeft } from "lucide-react";
import { useState, type ReactNode } from "react";

import { api, isApiError, unwrap } from "@/api/client";
import { PatientForm } from "@/components/patients/patient-form";
import { patientValues, type PatientValues } from "@/lib/patient-values";
import { RequirePermission } from "@/components/shell/require-permission";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ageFromDateOfBirth, formatDate } from "@/lib/age";
import { locationsQuery } from "@/lib/locations";
import { patientFullName, patientQuery, SEX_LABELS, type Patient } from "@/lib/patients";
import { hasPermission, useSession } from "@/lib/session";

export const Route = createFileRoute("/_app/patients/$patientId")({
  component: () => (
    <RequirePermission permission="patients:read">
      <PatientPage />
    </RequirePermission>
  ),
});

/** PATCH body: every field, with "" home location sent as null to clear it. */
function updateBody(v: PatientValues) {
  return { ...v, home_location_id: v.home_location_id || null };
}

function PatientPage() {
  const { patientId } = Route.useParams();
  const session = useSession();
  const canManage = hasPermission(session, "patients:manage");
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const patient = useQuery(patientQuery(patientId));

  const saved = async (p: Patient) => {
    queryClient.setQueryData(patientQuery(patientId).queryKey, p);
    await queryClient.invalidateQueries({ queryKey: ["patients", "list"] });
  };

  const update = useMutation({
    mutationFn: (values: PatientValues) =>
      unwrap(api.PATCH("/patients/{patientId}", { params: { path: { patientId } }, body: updateBody(values) })),
    onSuccess: async (p) => {
      await saved(p);
      setEditing(false);
    },
  });
  const archive = useMutation({
    mutationFn: (action: "archive" | "restore") =>
      action === "archive"
        ? unwrap(api.POST("/patients/{patientId}/archive", { params: { path: { patientId } } }))
        : unwrap(api.POST("/patients/{patientId}/restore", { params: { path: { patientId } } })),
    onSuccess: saved,
  });

  if (patient.isPending) return <p className="text-muted-foreground">Loading…</p>;
  if (patient.isError) {
    return (
      <Alert variant="destructive" className="max-w-xl">
        <AlertDescription>
          {isApiError(patient.error, 404) ? "Patient not found." : `Couldn't load the patient: ${patient.error.message}`}
        </AlertDescription>
      </Alert>
    );
  }
  const p = patient.data;

  return (
    <div className="grid max-w-4xl gap-4">
      <Link to="/patients" className="flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
        <ArrowLeft className="size-4" aria-hidden />
        Patients
      </Link>

      <header className="sticky top-0 z-10 -mx-1 flex flex-wrap items-center gap-x-3 gap-y-2 border-b bg-background px-1 py-2">
        <span className="rounded bg-muted px-2 py-0.5 text-sm tabular-nums text-muted-foreground">#{p.patient_number}</span>
        <h1 className="text-2xl font-semibold tracking-tight">{patientFullName(p)}</h1>
        <span className="text-muted-foreground">{ageFromDateOfBirth(p.date_of_birth)} years</span>
        {p.archived_at && <Badge variant="secondary">Archived</Badge>}
        {canManage && !editing && (
          <div className="ml-auto flex gap-2">
            {!p.archived_at && (
              <Button variant="outline" onClick={() => setEditing(true)}>
                Edit
              </Button>
            )}
            <Button
              variant="outline"
              disabled={archive.isPending}
              onClick={() => {
                if (p.archived_at) archive.mutate("restore");
                else if (window.confirm(`Archive ${patientFullName(p)}? They'll be hidden from patient lists.`)) archive.mutate("archive");
              }}
            >
              {p.archived_at ? "Restore" : "Archive"}
            </Button>
          </div>
        )}
      </header>

      {archive.isError && (
        <Alert variant="destructive">
          <AlertDescription>{archive.error.message}</AlertDescription>
        </Alert>
      )}

      {editing ? (
        <PatientForm
          defaultValues={patientValues(p)}
          submitLabel="Save changes"
          onSubmit={update.mutateAsync}
          onCancel={() => setEditing(false)}
        />
      ) : (
        <PatientDetails patient={p} />
      )}
    </div>
  );
}

function PatientDetails({ patient: p }: { patient: Patient }) {
  const locations = useQuery(locationsQuery());
  const home = p.home_location_id
    ? (locations.data?.find((l) => l.id === p.home_location_id)?.name ?? "Another location")
    : "";
  const address = [p.address_line1, p.address_line2, [p.suburb, p.state, p.postcode].filter(Boolean).join(" ")]
    .filter(Boolean)
    .join(", ");

  return (
    <dl className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
      <Detail label="Title">{p.title}</Detail>
      <Detail label="Middle names">{p.middle_names}</Detail>
      <Detail label="Preferred name">{p.preferred_name}</Detail>
      <Detail label="Date of birth">{formatDate(p.date_of_birth)}</Detail>
      <Detail label="Sex">{SEX_LABELS[p.sex]}</Detail>
      <Detail label="Mobile phone">{p.mobile_phone}</Detail>
      <Detail label="Home phone">{p.home_phone}</Detail>
      <Detail label="Email">{p.email}</Detail>
      <Detail label="Address">{address}</Detail>
      <Detail label="Home location">{home}</Detail>
    </dl>
  );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid gap-0.5">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd>{children || <span className="text-muted-foreground">—</span>}</dd>
    </div>
  );
}
