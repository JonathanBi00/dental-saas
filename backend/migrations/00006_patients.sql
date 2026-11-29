-- +goose Up
-- Patients (add-patients, design P2). The service validates every field first;
-- the CHECK constraints here are a backstop.
CREATE TABLE patients (
  id               uuid PRIMARY KEY,
  org_id           uuid NOT NULL REFERENCES organisations (id),
  patient_number   int  NOT NULL,
  title            text NOT NULL DEFAULT '',
  first_name       text NOT NULL DEFAULT '',
  middle_names     text NOT NULL DEFAULT '',
  last_name        text NOT NULL CHECK (length(btrim(last_name)) > 0),
  preferred_name   text NOT NULL DEFAULT '',
  -- The "not in the future" rule lives in the service: a CHECK must not depend on today's date.
  date_of_birth    date NOT NULL CHECK (date_of_birth >= DATE '1900-01-01'),
  sex              text NOT NULL DEFAULT 'not_stated'
                   CHECK (sex IN ('female', 'male', 'other', 'not_stated')),
  mobile_phone     text NOT NULL DEFAULT '',
  home_phone       text NOT NULL DEFAULT '',
  email            text NOT NULL DEFAULT '',
  address_line1    text NOT NULL DEFAULT '',
  address_line2    text NOT NULL DEFAULT '',
  suburb           text NOT NULL DEFAULT '',
  state            text NOT NULL DEFAULT ''
                   CHECK (state IN ('', 'NSW', 'VIC', 'QLD', 'WA', 'SA', 'TAS', 'ACT', 'NT')),
  postcode         text NOT NULL DEFAULT '' CHECK (postcode = '' OR postcode ~ '^[0-9]{4}$'),
  home_location_id uuid REFERENCES locations (id),
  -- Phone digits for search (design P5), so search doesn't re-parse every row.
  mobile_digits    text GENERATED ALWAYS AS (regexp_replace(mobile_phone, '\D', '', 'g')) STORED,
  home_digits      text GENERATED ALWAYS AS (regexp_replace(home_phone, '\D', '', 'g')) STORED,
  archived_at      timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

-- Not partial: patient numbers are never reused, even after archiving.
CREATE UNIQUE INDEX patients_org_number ON patients (org_id, patient_number);
CREATE INDEX patients_org_name ON patients (org_id, last_name, first_name, id);
CREATE INDEX patients_org_updated ON patients (org_id, updated_at, id);
CREATE INDEX patients_org_last_name_prefix ON patients (org_id, lower(last_name) text_pattern_ops);
CREATE INDEX patients_org_first_name_prefix ON patients (org_id, lower(first_name) text_pattern_ops);
CREATE INDEX patients_org_preferred_name_prefix ON patients (org_id, lower(preferred_name) text_pattern_ops);
CREATE INDEX patients_org_dob ON patients (org_id, date_of_birth);
-- Duplicate check (design P4). Not unique: a confirmed duplicate is allowed.
CREATE INDEX patients_org_possible_duplicate
  ON patients (org_id, lower(btrim(first_name)), lower(btrim(last_name)), date_of_birth)
  WHERE archived_at IS NULL;

CREATE TRIGGER patients_updated_at BEFORE UPDATE ON patients
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE patients ENABLE ROW LEVEL SECURITY;
ALTER TABLE patients FORCE ROW LEVEL SECURITY;
CREATE POLICY patients_tenant ON patients
  USING (org_id = app_org_id()) WITH CHECK (org_id = app_org_id());

-- Patients are archived, never deleted.
REVOKE DELETE ON patients FROM dental_app;

-- One row per organisation; the row lock serialises patient number assignment (design P3).
CREATE TABLE patient_number_counters (
  org_id      uuid PRIMARY KEY REFERENCES organisations (id),
  last_number int  NOT NULL
);

ALTER TABLE patient_number_counters ENABLE ROW LEVEL SECURITY;
ALTER TABLE patient_number_counters FORCE ROW LEVEL SECURITY;
CREATE POLICY patient_number_counters_tenant ON patient_number_counters
  USING (org_id = app_org_id()) WITH CHECK (org_id = app_org_id());

-- +goose Down
DROP TABLE patient_number_counters;
DROP TABLE patients;
