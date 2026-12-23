# audit-log Specification

## Purpose

Keeps a tamper-resistant record of who did what, when and where across the platform, to meet health-information obligations under the Australian Privacy Act and to support investigation of incidents.

## Requirements

### Requirement: Recorded events
The system SHALL write an audit entry for: sign-in success and failure, sign-out, password reset completion, lockouts, invitation create/accept/revoke, membership and role changes, active organisation switches, and every create, update, archive or delete of tenant data.

#### Scenario: Data change is audited
- **WHEN** an admin renames a location
- **THEN** an audit entry records the actor, organisation, action "location.updated", the location identifier, and the changed fields with old and new values

#### Scenario: Failed sign-in is audited
- **WHEN** a sign-in attempt fails
- **THEN** an audit entry records the attempted email, the client IP address, and the failure, with no password data

### Requirement: Audit entry contents
Each entry SHALL include a timestamp (UTC), organisation (when applicable), actor user (when known), action name, target record type and identifier, client IP address, user agent, and request ID. Entries MUST NOT contain passwords, tokens or session identifiers.

#### Scenario: Entry links to the request
- **WHEN** an audited action occurs during an API request
- **THEN** the entry's request ID matches the request ID returned in that response's headers

### Requirement: Audit entries are written atomically with changes
An audit entry for a data change SHALL be committed in the same transaction as the change: either both persist or neither does.

#### Scenario: Change fails
- **WHEN** an update to a location fails and is rolled back
- **THEN** no audit entry for that update exists

### Requirement: Audit log is append-only
Audit entries MUST NOT be modifiable or deletable through the application, including through its database role.

#### Scenario: Attempt to alter an entry
- **WHEN** the application's database role attempts to update or delete an audit entry
- **THEN** the database rejects the operation

### Requirement: Viewing the audit log
Members with the audit view permission SHALL be able to list their organisation's audit entries, newest first, filtered by date range, actor, action and target. They MUST NOT see entries from other organisations.

#### Scenario: Filter by actor
- **WHEN** an owner lists audit entries filtered to a specific user for the last 7 days
- **THEN** only that user's entries in that range for the owner's organisation are returned

### Requirement: Access to patient records is audited
Every request that returns patient records SHALL write an audit entry: viewing one patient records action "patient.viewed" with that patient as the target, and every list or search records action "patient.listed" with the search term, filters and number of patients returned. The entry MUST be committed with the read, so a read whose audit entry cannot be written fails.

#### Scenario: Viewing a patient is audited
- **WHEN** a practitioner opens a patient's record
- **THEN** an audit entry records the practitioner, the organisation, action "patient.viewed" and the patient's identifier

#### Scenario: Searching patients is audited
- **WHEN** a front desk member searches patients for "nguyen" and five patients are returned
- **THEN** an audit entry records the member, action "patient.listed", the search term "nguyen" and a result count of 5

#### Scenario: Audit write fails
- **WHEN** the audit entry for a patient view cannot be written
- **THEN** the request fails with a 500 error and no patient data is returned

### Requirement: Changes to patient records are audited
Creating, updating, archiving and restoring a patient SHALL each write an audit entry with actions "patient.created", "patient.updated", "patient.archived" and "patient.restored", including the changed fields with old and new values, in the same transaction as the change.

#### Scenario: Address change is audited
- **WHEN** a front desk member changes a patient's suburb from "Parramatta" to "Westmead"
- **THEN** an audit entry records action "patient.updated", the patient's identifier, and suburb with old value "Parramatta" and new value "Westmead"

#### Scenario: Restore is audited
- **WHEN** an admin restores an archived patient
- **THEN** an audit entry records action "patient.restored" and the patient's identifier

### Requirement: MFA events are audited
The system SHALL write an audit entry when a user completes MFA setup, completes sign in with a code, submits an incorrect code, has a pending session revoked for too many incorrect codes, signs in with a recovery code, generates new recovery codes, or has their MFA reset by an operator. Entries MUST NOT contain codes, recovery codes or secrets.

#### Scenario: Incorrect code is audited
- **WHEN** a user submits an incorrect authenticator code
- **THEN** an audit entry records the user, the client IP address and action "auth.mfa_failed", with no code value

#### Scenario: Recovery code use is audited
- **WHEN** a user completes sign in with a recovery code
- **THEN** an audit entry records action "auth.mfa_recovery_code_used" and how many unused recovery codes remain

#### Scenario: Operator reset is audited
- **WHEN** an operator resets a user's MFA from the command line
- **THEN** an audit entry records action "auth.mfa_reset" for that user, with no organisation and no acting user
