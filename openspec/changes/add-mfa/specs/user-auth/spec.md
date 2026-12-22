# Spec Delta

## MODIFIED Requirements

### Requirement: Sign in
The system SHALL let a user sign in with email and password, followed by a second factor. A correct email and password SHALL create a server-side session in a pending state and return it as an HttpOnly, SameSite cookie. The session SHALL give access to organisation data only after the second factor is verified. Failure responses MUST NOT reveal whether the email exists.

#### Scenario: Successful sign in
- **WHEN** a user with MFA set up submits a correct email and password
- **THEN** the system sets a session cookie, returns the user's profile with an MFA status of "verification required", and grants no organisation data until a valid code is submitted

#### Scenario: Second factor completes sign in
- **GIVEN** a pending session for a user with MFA set up
- **WHEN** the user submits a valid authenticator code
- **THEN** the session becomes a full session and the system returns the user's profile, memberships, and active organisation

#### Scenario: User without MFA signs in
- **WHEN** a user who has not set up MFA submits a correct email and password
- **THEN** the system sets a pending session cookie and returns an MFA status of "setup required"

#### Scenario: Wrong password or unknown email
- **WHEN** a user submits an incorrect password, or an email with no account
- **THEN** the system responds with the same 401 error and message in both cases

#### Scenario: User with a single organisation
- **WHEN** a user with exactly one active membership completes sign in
- **THEN** that organisation becomes the session's active organisation

### Requirement: Invitations
Owners and admins SHALL be able to invite a person by email to their organisation with a role. The invitation link MUST be single-use and expire after 7 days. Accepting it creates the account (if needed) and the membership, and starts a pending session that requires MFA before organisation data can be reached.

#### Scenario: Invite a new person
- **WHEN** an admin invites "new@clinic.com.au" with the front desk role
- **THEN** the system emails a single-use link, and the pending invitation appears in the organisation's user list

#### Scenario: Accept an invitation as a new user
- **WHEN** the invitee opens a valid link and sets a name and a valid password
- **THEN** the system creates the account, adds an active membership with the invited role, and starts a pending session with an MFA status of "setup required"

#### Scenario: Accept an invitation as an existing user with MFA
- **WHEN** an existing user who has MFA set up accepts a valid invitation
- **THEN** the system adds the membership and starts a pending session with an MFA status of "verification required"

#### Scenario: Expired or reused invitation
- **WHEN** someone opens an invitation link that has expired, been revoked, or already been used
- **THEN** the system shows that the invitation is no longer valid and creates nothing

### Requirement: Brute-force protection
The system SHALL temporarily block sign-in for an email address after 5 consecutive failed attempts within 15 minutes, for 15 minutes. Incorrect passwords and incorrect authenticator or recovery codes count together as failed attempts. A correct password MUST NOT reset the count: only completing sign in, including MFA, does.

#### Scenario: Lockout after repeated failures
- **GIVEN** 5 failed sign-in attempts for an email within 15 minutes
- **WHEN** a sixth attempt is made, even with the correct password
- **THEN** the system responds with 429 and does not create a session

#### Scenario: Wrong codes count towards the lockout
- **GIVEN** 4 failed attempts for an email within 15 minutes, made up of wrong passwords and wrong codes in any mix
- **WHEN** a fifth wrong code is submitted, even in a new pending session
- **THEN** the email is locked for 15 minutes, the pending session is revoked, and no code is checked until the lock ends

#### Scenario: A correct password does not reset the count
- **GIVEN** 3 wrong codes for an email within 15 minutes
- **WHEN** the user signs in again with the correct password
- **THEN** the count stays at 3, and it is cleared only when a correct code completes sign in

## ADDED Requirements

### Requirement: MFA is required for every user
The system SHALL require every user to use an authenticator app (time-based one-time codes) as a second factor. There SHALL be no way for a user or an organisation to turn MFA off.

#### Scenario: Pending session cannot reach organisation data
- **GIVEN** a pending session
- **WHEN** the client requests any organisation data, such as the patient list
- **THEN** the system responds with 401 and an MFA status telling the client which step is needed

#### Scenario: Pending session can still sign out
- **GIVEN** a pending session
- **WHEN** the client signs out
- **THEN** the session is revoked and the cookie is cleared

### Requirement: Pending session lifetime
A pending session SHALL expire 10 minutes after it was created, whatever its activity. Once its second factor is verified, the normal session lifetime rules apply from that point.

#### Scenario: Pending session expires
- **GIVEN** a pending session created 11 minutes ago
- **WHEN** the client submits a valid code
- **THEN** the system responds with 401 and the user must sign in again

### Requirement: MFA setup
A pending session for a user without MFA SHALL be able to start setup, which returns a new secret as a QR code and as text. Setup SHALL complete only when the user submits a valid code for that secret. Completing setup SHALL upgrade the session to a full session and return 10 recovery codes, which are shown only once.

#### Scenario: Complete setup
- **GIVEN** a pending session with an MFA status of "setup required"
- **WHEN** the user starts setup, adds the secret to an authenticator app, and submits a valid code
- **THEN** MFA is set up for the user, the session becomes a full session, and the response contains 10 recovery codes

#### Scenario: Wrong code during setup
- **WHEN** the user submits an incorrect code while confirming setup
- **THEN** the system responds with 422, MFA is not set up, and the user can try again

#### Scenario: Setup is not available once MFA is set up
- **GIVEN** a user who already has MFA set up
- **WHEN** a client tries to start setup
- **THEN** the system responds with 409 and the existing MFA is unchanged

### Requirement: Code verification limits
The system SHALL revoke a pending session after 5 incorrect codes on it. An authenticator code that has already been accepted for a user MUST NOT be accepted again for that user.

#### Scenario: Too many wrong codes
- **GIVEN** a pending session with 4 incorrect codes
- **WHEN** a fifth incorrect code is submitted
- **THEN** the session is revoked, the system responds with 401, and the user must sign in again with their password

#### Scenario: Replayed code
- **GIVEN** a code that was just used to complete sign in
- **WHEN** the same code is submitted again in another pending session for the same user
- **THEN** the system rejects it as incorrect

### Requirement: Recovery codes
A user SHALL be able to complete sign in with one of their recovery codes in place of an authenticator code. Each recovery code MUST work only once and MUST be stored only as a hash. A signed-in user SHALL be able to generate a new set of 10 codes, which replaces every earlier code.

#### Scenario: Sign in with a recovery code
- **GIVEN** a pending session for a user with unused recovery codes
- **WHEN** the user submits one of their recovery codes
- **THEN** the session becomes a full session and that recovery code can't be used again

#### Scenario: Generate new recovery codes
- **WHEN** a signed-in user generates new recovery codes
- **THEN** the response contains 10 new codes and none of the earlier codes are accepted any more

### Requirement: Operator MFA reset
A server operator SHALL be able to reset a user's MFA from the command line. A reset MUST remove the user's MFA secret and recovery codes and revoke all of the user's sessions. Organisation members, including owners and admins, MUST NOT be able to reset another user's MFA through the application.

#### Scenario: Reset after a lost device
- **GIVEN** a user who has lost their authenticator and their recovery codes
- **WHEN** an operator resets that user's MFA
- **THEN** all the user's sessions are revoked, and at their next sign in their MFA status is "setup required"

### Requirement: Password reset does not bypass MFA
Completing a password reset MUST NOT change the user's MFA or sign them in. The user SHALL still need their second factor at their next sign in.

#### Scenario: Sign in after a password reset
- **GIVEN** a user with MFA set up who has just reset their password
- **WHEN** they sign in with the new password
- **THEN** the system starts a pending session with an MFA status of "verification required"
