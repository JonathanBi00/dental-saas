import { z } from "zod";

import type { Patient } from "@/lib/patients";

export const STATES = ["NSW", "VIC", "QLD", "SA", "WA", "TAS", "NT", "ACT"] as const;
export const SEXES = ["not_stated", "female", "male", "other"] as const;

/** Today's date as YYYY-MM-DD in the browser's calendar. */
function todayISO() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

const optionalText = z.string().trim().max(200, "Use at most 200 characters");
const phone = optionalText.refine(
  (v) => v === "" || (/^\+?[0-9 ()-]+$/.test(v) && /\d/.test(v)),
  "Use only digits, spaces, brackets, hyphens and a leading +",
);

// Mirrors the API's rules (internal/patients/fields.go) so most mistakes show before submitting.
export const patientSchema = z.object({
  title: optionalText,
  first_name: optionalText,
  middle_names: optionalText,
  last_name: z.string().trim().min(1, "Enter a last name").max(200, "Use at most 200 characters"),
  preferred_name: optionalText,
  date_of_birth: z
    .string()
    .min(1, "Enter a date of birth")
    .regex(/^\d{4}-\d{2}-\d{2}$/, "Enter a date of birth")
    .refine((v) => v >= "1900-01-01", "Use a date on or after 1 Jan 1900")
    .refine((v) => v <= todayISO(), "Date of birth can't be in the future"),
  sex: z.enum(SEXES),
  mobile_phone: phone,
  home_phone: phone,
  email: optionalText.refine((v) => v === "" || z.email().safeParse(v).success, "Enter a valid email address"),
  address_line1: optionalText,
  address_line2: optionalText,
  suburb: optionalText,
  state: z.enum(["", ...STATES]),
  postcode: z
    .string()
    .trim()
    .refine((v) => v === "" || /^\d{4}$/.test(v), "Use a 4-digit postcode"),
  home_location_id: z.string(),
});
export type PatientValues = z.infer<typeof patientSchema>;

export const PATIENT_FIELDS = Object.keys(patientSchema.shape) as (keyof PatientValues)[];

export const blankPatient: PatientValues = {
  title: "",
  first_name: "",
  middle_names: "",
  last_name: "",
  preferred_name: "",
  date_of_birth: "",
  sex: "not_stated",
  mobile_phone: "",
  home_phone: "",
  email: "",
  address_line1: "",
  address_line2: "",
  suburb: "",
  state: "",
  postcode: "",
  home_location_id: "",
};

export function patientValues(p: Patient): PatientValues {
  return {
    title: p.title,
    first_name: p.first_name,
    middle_names: p.middle_names,
    last_name: p.last_name,
    preferred_name: p.preferred_name,
    date_of_birth: p.date_of_birth,
    sex: p.sex,
    mobile_phone: p.mobile_phone,
    home_phone: p.home_phone,
    email: p.email,
    address_line1: p.address_line1,
    address_line2: p.address_line2,
    suburb: p.suburb,
    state: p.state,
    postcode: p.postcode,
    home_location_id: p.home_location_id ?? "",
  };
}
