# Spec Delta

## ADDED Requirements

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
