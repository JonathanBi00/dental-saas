import { queryOptions } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type Patient = Schemas["Patient"];
export type PatientMatch = Schemas["PatientMatch"];

// Every patient read writes an audit row, so patient queries never refetch on focus and stay
// fresh for 30 seconds (design P10), whatever the app-wide defaults become.
const auditedReads = { refetchOnWindowFocus: false, staleTime: 30_000 } as const;

export const PAGE_SIZE = 50;

export const patientQuery = (patientId: string) =>
  queryOptions({
    ...auditedReads,
    queryKey: ["patients", "detail", patientId],
    queryFn: () => unwrap(api.GET("/patients/{patientId}", { params: { path: { patientId } } })),
  });

export const patientsListKey = (q: string, includeArchived: boolean) => ["patients", "list", { q, includeArchived }] as const;

export const listPatientsPage = (q: string, includeArchived: boolean, cursor?: string) =>
  unwrap(
    api.GET("/patients", {
      params: {
        query: { q: q || undefined, include_archived: includeArchived, limit: PAGE_SIZE, cursor },
      },
    }),
  );

export const patientQueryDefaults = auditedReads;

/** "Nguyen, Linh" or just "Madonna" for a single name. */
export function patientName(p: Pick<Patient, "first_name" | "last_name">) {
  return p.first_name ? `${p.last_name}, ${p.first_name}` : p.last_name;
}

/** "Linh (Lin) Nguyen" style full name for headings. */
export function patientFullName(p: Pick<Patient, "first_name" | "last_name" | "preferred_name">) {
  const preferred = p.preferred_name && p.preferred_name !== p.first_name ? ` (${p.preferred_name})` : "";
  return [p.first_name + preferred, p.last_name].filter(Boolean).join(" ").trim();
}

export const SEX_LABELS: Record<Patient["sex"], string> = {
  female: "Female",
  male: "Male",
  other: "Other",
  not_stated: "Not stated",
};
