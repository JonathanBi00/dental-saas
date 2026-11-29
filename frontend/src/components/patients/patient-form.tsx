import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { useForm } from "react-hook-form";

import { FormField } from "@/components/form-field";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/native-select";
import { setServerErrors } from "@/lib/forms";
import { locationsQuery } from "@/lib/locations";
import { PATIENT_FIELDS, patientSchema, SEXES, STATES, type PatientValues } from "@/lib/patient-values";
import { SEX_LABELS } from "@/lib/patients";

export function PatientForm({
  defaultValues,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  defaultValues: PatientValues;
  submitLabel: string;
  /** Throw to show the error on the form; 422 field errors go under their fields. */
  onSubmit: (values: PatientValues) => Promise<unknown>;
  onCancel: () => void;
}) {
  const form = useForm<PatientValues>({ resolver: zodResolver(patientSchema), defaultValues });
  const { errors, isSubmitting } = form.formState;
  const locations = useQuery(locationsQuery());

  // Members restricted to some clinics can't list the others; keep the current value selectable.
  const options = locations.data?.map((l) => ({ id: l.id, name: l.name })) ?? [];
  if (defaultValues.home_location_id && !options.some((o) => o.id === defaultValues.home_location_id)) {
    options.push({ id: defaultValues.home_location_id, name: "Another location" });
  }

  const submit = form.handleSubmit(async (values) => {
    try {
      await onSubmit(values);
    } catch (err) {
      setServerErrors(err, form.setError, PATIENT_FIELDS);
    }
  });

  return (
    <form className="grid gap-4" noValidate onSubmit={submit}>
      {errors.root?.server && (
        <Alert variant="destructive">
          <AlertDescription>{errors.root.server.message}</AlertDescription>
        </Alert>
      )}
      <div className="grid gap-4 sm:grid-cols-[6rem_1fr_1fr]">
        <FormField label="Title" error={errors.title?.message} {...form.register("title")} />
        <FormField label="First name" autoFocus error={errors.first_name?.message} {...form.register("first_name")} />
        <FormField label="Last name" error={errors.last_name?.message} {...form.register("last_name")} />
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField label="Middle names" error={errors.middle_names?.message} {...form.register("middle_names")} />
        <FormField label="Preferred name" error={errors.preferred_name?.message} {...form.register("preferred_name")} />
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField label="Date of birth" type="date" error={errors.date_of_birth?.message} {...form.register("date_of_birth")} />
        <div className="grid gap-1.5">
          <Label htmlFor="patient-sex">Sex</Label>
          <NativeSelect id="patient-sex" {...form.register("sex")}>
            {SEXES.map((s) => (
              <option key={s} value={s}>
                {SEX_LABELS[s]}
              </option>
            ))}
          </NativeSelect>
        </div>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField label="Mobile phone" type="tel" error={errors.mobile_phone?.message} {...form.register("mobile_phone")} />
        <FormField label="Home phone" type="tel" error={errors.home_phone?.message} {...form.register("home_phone")} />
      </div>
      <FormField label="Email" type="email" error={errors.email?.message} {...form.register("email")} />
      <FormField label="Address" error={errors.address_line1?.message} {...form.register("address_line1")} />
      <FormField label="Address line 2" error={errors.address_line2?.message} {...form.register("address_line2")} />
      <div className="grid gap-4 sm:grid-cols-[1fr_6rem_6rem]">
        <FormField label="Suburb" error={errors.suburb?.message} {...form.register("suburb")} />
        <div className="grid gap-1.5">
          <Label htmlFor="patient-state">State</Label>
          <NativeSelect id="patient-state" {...form.register("state")}>
            <option value="">—</option>
            {STATES.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </NativeSelect>
        </div>
        <FormField label="Postcode" inputMode="numeric" error={errors.postcode?.message} {...form.register("postcode")} />
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor="patient-home-location">Home location</Label>
        <NativeSelect id="patient-home-location" {...form.register("home_location_id")}>
          <option value="">None</option>
          {options.map((o) => (
            <option key={o.id} value={o.id}>
              {o.name}
            </option>
          ))}
        </NativeSelect>
        {errors.home_location_id && <p className="text-sm text-destructive">{errors.home_location_id.message}</p>}
      </div>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" disabled={isSubmitting}>
          {isSubmitting ? "Saving…" : submitLabel}
        </Button>
      </div>
    </form>
  );
}
