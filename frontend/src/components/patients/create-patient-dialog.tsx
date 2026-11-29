import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { api, isApiError, unwrap } from "@/api/client";
import { PatientForm } from "@/components/patients/patient-form";
import { blankPatient, type PatientValues } from "@/lib/patient-values";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { formatDate } from "@/lib/age";
import { patientName, type PatientMatch } from "@/lib/patients";

function createBody(v: PatientValues, confirmNotDuplicate: boolean) {
  const { home_location_id, ...rest } = v;
  return { ...rest, home_location_id: home_location_id || undefined, confirm_not_duplicate: confirmNotDuplicate };
}

/** The matches from a 409 possible-duplicate problem, or undefined for any other error. */
function duplicateMatches(err: unknown): PatientMatch[] | undefined {
  if (!isApiError(err, 409) || err.problem?.type !== "/problems/possible-duplicate") return undefined;
  return (err.problem as { matches?: PatientMatch[] }).matches ?? [];
}

export function CreatePatientDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [pending, setPending] = useState<{ values: PatientValues; matches: PatientMatch[] } | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [confirmError, setConfirmError] = useState<string | null>(null);
  // What was typed, so going back from the duplicate warning keeps it.
  const [draft, setDraft] = useState<PatientValues>(blankPatient);

  const close = (next: boolean) => {
    if (!next) {
      setPending(null);
      setConfirmError(null);
      setDraft(blankPatient);
    }
    onOpenChange(next);
  };

  const create = async (values: PatientValues, confirm: boolean) => {
    const patient = await unwrap(api.POST("/patients", { body: createBody(values, confirm) }));
    await queryClient.invalidateQueries({ queryKey: ["patients", "list"] });
    close(false);
    await navigate({ to: "/patients/$patientId", params: { patientId: patient.id } });
  };

  const submit = async (values: PatientValues) => {
    setDraft(values);
    try {
      await create(values, false);
    } catch (err) {
      const matches = duplicateMatches(err);
      if (!matches) throw err;
      setPending({ values, matches });
    }
  };

  const confirmDifferent = async () => {
    if (!pending) return;
    setConfirming(true);
    setConfirmError(null);
    try {
      await create(pending.values, true);
    } catch (err) {
      setConfirmError(err instanceof Error ? err.message : "Couldn't create the patient.");
    } finally {
      setConfirming(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>New patient</DialogTitle>
          <DialogDescription>Last name and date of birth are required.</DialogDescription>
        </DialogHeader>
        {pending ? (
          <div className="grid gap-4">
            <Alert>
              <AlertTitle>This patient may already exist</AlertTitle>
              <AlertDescription>
                <p>An active patient has the same name and date of birth. Open them instead if it's the same person:</p>
                <ul className="mt-2 grid gap-1">
                  {pending.matches.map((m) => (
                    <li key={m.id}>
                      <Link
                        to="/patients/$patientId"
                        params={{ patientId: m.id }}
                        className="font-medium underline underline-offset-4"
                        onClick={() => close(false)}
                      >
                        #{m.patient_number} {patientName(m)}
                      </Link>{" "}
                      <span className="text-muted-foreground">born {formatDate(m.date_of_birth)}</span>
                    </li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
            {confirmError && (
              <Alert variant="destructive">
                <AlertDescription>{confirmError}</AlertDescription>
              </Alert>
            )}
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" onClick={() => setPending(null)}>
                Back to the form
              </Button>
              <Button onClick={confirmDifferent} disabled={confirming}>
                {confirming ? "Creating…" : "This is a different person"}
              </Button>
            </div>
          </div>
        ) : (
          <PatientForm
            defaultValues={draft}
            submitLabel="Create patient"
            onSubmit={submit}
            onCancel={() => close(false)}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
