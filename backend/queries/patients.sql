-- Patients (add-patients). Only internal/patients calls these, so every read is audited
-- (design P6). Row-level security limits every query to the active organisation.

-- name: NextPatientNumber :one
-- The counter row lock serialises concurrent creates within an organisation, and a rolled-back
-- create rolls the counter back too (design P3).
INSERT INTO patient_number_counters (org_id, last_number) VALUES ($1, 1001)
ON CONFLICT (org_id) DO UPDATE SET last_number = patient_number_counters.last_number + 1
RETURNING last_number;

-- name: FindPossibleDuplicates :many
-- Active patients with the same name and date of birth (design P4); uses the partial index.
SELECT id, patient_number, first_name, last_name, date_of_birth FROM patients
WHERE lower(btrim(first_name)) = lower(btrim(sqlc.arg(first_name)::text))
  AND lower(btrim(last_name)) = lower(btrim(sqlc.arg(last_name)::text))
  AND date_of_birth = sqlc.arg(date_of_birth)::date
  AND archived_at IS NULL
ORDER BY patient_number
LIMIT 10;

-- name: CreatePatient :one
INSERT INTO patients (
  id, org_id, patient_number, title, first_name, middle_names, last_name, preferred_name,
  date_of_birth, sex, mobile_phone, home_phone, email, address_line1, address_line2, suburb,
  state, postcode, home_location_id
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19
)
RETURNING *;

-- name: GetPatient :one
SELECT * FROM patients WHERE id = $1;

-- name: UpdatePatient :one
UPDATE patients SET
  title = $2, first_name = $3, middle_names = $4, last_name = $5, preferred_name = $6,
  date_of_birth = $7, sex = $8, mobile_phone = $9, home_phone = $10, email = $11,
  address_line1 = $12, address_line2 = $13, suburb = $14, state = $15, postcode = $16,
  home_location_id = $17
WHERE id = $1
RETURNING *;

-- name: ArchivePatient :one
UPDATE patients SET archived_at = now()
WHERE id = $1 AND archived_at IS NULL
RETURNING *;

-- name: RestorePatient :one
UPDATE patients SET archived_at = NULL
WHERE id = $1 AND archived_at IS NOT NULL
RETURNING *;

-- name: ListPatientsByName :many
-- Default listing and search, ordered by last name, first name and id (design P5). The search
-- arguments are alternatives: a row matches if any non-null one matches; all null = no search.
-- name_prefix must already be lower-cased with LIKE wildcards escaped.
SELECT * FROM patients
WHERE (sqlc.arg(include_archived)::bool OR archived_at IS NULL)
  AND (sqlc.narg(home_location_id)::uuid IS NULL OR home_location_id = sqlc.narg(home_location_id)::uuid)
  AND (
    (sqlc.narg(dob)::date IS NULL AND sqlc.narg(number)::int IS NULL
     AND sqlc.narg(phone_digits)::text IS NULL AND sqlc.narg(name_prefix)::text IS NULL)
    OR date_of_birth = sqlc.narg(dob)::date
    OR patient_number = sqlc.narg(number)::int
    OR strpos(mobile_digits, sqlc.narg(phone_digits)::text) > 0
    OR strpos(home_digits, sqlc.narg(phone_digits)::text) > 0
    OR lower(last_name) LIKE sqlc.narg(name_prefix)::text || '%'
    OR lower(first_name) LIKE sqlc.narg(name_prefix)::text || '%'
    OR lower(preferred_name) LIKE sqlc.narg(name_prefix)::text || '%'
  )
  AND (sqlc.narg(after_last)::text IS NULL
       OR (last_name, first_name, id)
          > (sqlc.narg(after_last)::text, sqlc.narg(after_first)::text, sqlc.narg(after_id)::uuid))
ORDER BY last_name, first_name, id
LIMIT sqlc.arg(row_limit);

-- name: ListPatientsUpdatedSince :many
-- Delta sync: everything changed (including archived) after a timestamp, in modification order.
SELECT * FROM patients
WHERE updated_at > sqlc.arg(updated_since)::timestamptz
  AND (sqlc.narg(home_location_id)::uuid IS NULL OR home_location_id = sqlc.narg(home_location_id)::uuid)
  AND (sqlc.narg(after_updated)::timestamptz IS NULL
       OR (updated_at, id) > (sqlc.narg(after_updated)::timestamptz, sqlc.narg(after_id)::uuid))
ORDER BY updated_at, id
LIMIT sqlc.arg(row_limit);

-- name: SeedPatient :execrows
-- Demo data only (internal/seed): inserts with a fixed id and number, skipping any conflict.
INSERT INTO patients (
  id, org_id, patient_number, title, first_name, last_name, preferred_name, date_of_birth, sex,
  mobile_phone, email, address_line1, suburb, state, postcode, home_location_id, archived_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
)
ON CONFLICT DO NOTHING;

-- name: RaisePatientNumberCounter :exec
-- Demo data only: makes sure the next assigned number comes after the seeded ones.
INSERT INTO patient_number_counters (org_id, last_number) VALUES ($1, $2)
ON CONFLICT (org_id) DO UPDATE
SET last_number = GREATEST(patient_number_counters.last_number, EXCLUDED.last_number);
