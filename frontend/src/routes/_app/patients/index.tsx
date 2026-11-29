import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Plus, Search } from "lucide-react";
import { useEffect, useState } from "react";

import { CreatePatientDialog } from "@/components/patients/create-patient-dialog";
import { RequirePermission } from "@/components/shell/require-permission";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ageFromDateOfBirth, formatDate } from "@/lib/age";
import { locationsQuery } from "@/lib/locations";
import { listPatientsPage, patientName, patientQueryDefaults, patientsListKey } from "@/lib/patients";
import { hasPermission, useSession } from "@/lib/session";

export const Route = createFileRoute("/_app/patients/")({
  component: () => (
    <RequirePermission permission="patients:read">
      <PatientsPage />
    </RequirePermission>
  ),
});

/** Each settled search writes an audit row, so wait for typing to pause (design P10). */
const SEARCH_DEBOUNCE_MS = 300;

function useDebounced<T>(value: T, ms: number) {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return settled;
}

function PatientsPage() {
  const session = useSession();
  const canManage = hasPermission(session, "patients:manage");
  const [search, setSearch] = useState("");
  const [showArchived, setShowArchived] = useState(false);
  const [creating, setCreating] = useState(false);
  const q = useDebounced(search.trim(), SEARCH_DEBOUNCE_MS);

  const patients = useInfiniteQuery({
    ...patientQueryDefaults,
    queryKey: patientsListKey(q, showArchived),
    queryFn: ({ pageParam }) => listPatientsPage(q, showArchived, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });
  const locations = useQuery(locationsQuery());
  const locationName = (id: string | null) =>
    id ? (locations.data?.find((l) => l.id === id)?.name ?? "Another location") : "—";
  const rows = patients.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <div className="grid max-w-6xl gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold tracking-tight">Patients</h1>
        {canManage && (
          <Button onClick={() => setCreating(true)}>
            <Plus aria-hidden />
            New patient
          </Button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-4">
        <div className="relative w-full max-w-md">
          <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted-foreground" aria-hidden />
          <Input
            type="search"
            aria-label="Search patients"
            placeholder="Name, patient number, phone or date of birth (YYYY-MM-DD)"
            className="pl-8"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <div className="flex items-center gap-2">
          <Checkbox id="show-archived" checked={showArchived} onCheckedChange={(v) => setShowArchived(v === true)} />
          <Label htmlFor="show-archived">Show archived</Label>
        </div>
      </div>

      {patients.isPending ? (
        <p className="text-muted-foreground">Loading…</p>
      ) : patients.isError ? (
        <Alert variant="destructive">
          <AlertDescription>Couldn't load patients: {patients.error.message}</AlertDescription>
        </Alert>
      ) : rows.length === 0 ? (
        <p className="text-muted-foreground">{q ? `No patients match "${q}".` : "No patients yet."}</p>
      ) : (
        <>
          <div className="overflow-x-auto rounded-md border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-0">No.</TableHead>
                  <TableHead>Name</TableHead>
                  <TableHead>Date of birth</TableHead>
                  <TableHead>Mobile</TableHead>
                  <TableHead>Home location</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((p) => (
                  <TableRow key={p.id}>
                    <TableCell className="tabular-nums text-muted-foreground">{p.patient_number}</TableCell>
                    <TableCell className="font-medium">
                      <Link to="/patients/$patientId" params={{ patientId: p.id }} className="hover:underline">
                        {patientName(p)}
                      </Link>
                      {p.preferred_name && <span className="text-muted-foreground"> ({p.preferred_name})</span>}{" "}
                      {p.archived_at && <Badge variant="secondary">Archived</Badge>}
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      {formatDate(p.date_of_birth)}{" "}
                      <span className="text-muted-foreground">({ageFromDateOfBirth(p.date_of_birth)})</span>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">{p.mobile_phone || "—"}</TableCell>
                    <TableCell className="text-muted-foreground">{locationName(p.home_location_id)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {patients.hasNextPage && (
            <div>
              <Button variant="outline" onClick={() => patients.fetchNextPage()} disabled={patients.isFetchingNextPage}>
                {patients.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </>
      )}

      {canManage && <CreatePatientDialog open={creating} onOpenChange={setCreating} />}
    </div>
  );
}
