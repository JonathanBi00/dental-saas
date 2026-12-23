package identity

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"dentalsaas/internal/access"
	"dentalsaas/internal/platform/apperr"
	"dentalsaas/internal/platform/audit"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/ids"
	"dentalsaas/internal/store"
)

// TOTP parameters (add-mfa design D2): what every authenticator app supports.
const (
	TOTPIssuer = "Dental SaaS"
	totpPeriod = 30
	totpSkew   = 1 // accept the previous and next 30-second step for clock drift

	// MaxMFAFailures wrong codes on one pending session revoke it.
	MaxMFAFailures = 5
)

var totpOpts = totp.ValidateOpts{Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}

// totpStep is the 30-second time step t falls in.
func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// matchTOTP returns the time step code is valid for (within ±totpSkew of now), or false.
// Every candidate is compared in constant time.
func matchTOTP(secret, code string, now time.Time) (int64, bool) {
	// Apps often show the code as "123 456"; accept it typed or pasted that way.
	code = strings.Join(strings.Fields(code), "")
	if len(code) != 6 {
		return 0, false
	}
	cur := totpStep(now)
	var found int64
	ok := false
	for step := cur - totpSkew; step <= cur+totpSkew; step++ {
		want, err := totp.GenerateCodeCustom(secret, time.Unix(step*totpPeriod, 0), totpOpts)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			found, ok = step, true
		}
	}
	return found, ok
}

// TOTPCode returns the current code for a base32 secret. For the seed's helper command and tests.
func TOTPCode(secret string, now time.Time) (string, error) {
	return totp.GenerateCodeCustom(secret, now, totpOpts)
}

// TOTPURI is the otpauth:// URI an authenticator app scans for a base32 secret.
func TOTPURI(email, secret string) string {
	v := url.Values{}
	v.Set("secret", secret)
	v.Set("issuer", TOTPIssuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", "6")
	v.Set("period", "30")
	// %20, not +, for spaces: some authenticator apps show a + literally. (A + in the email is
	// already escaped as %2B by Encode.)
	query := strings.ReplaceAll(v.Encode(), "+", "%20")
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + TOTPIssuer + ":" + email, RawQuery: query}
	return u.String()
}

// ------------------------------------------------------------------------- errors

var (
	errMFAAlreadySetUp  = apperr.Conflict("mfa_already_set_up", "Multi-factor authentication is already set up.")
	errMFASetupNotBegun = apperr.Conflict("mfa_setup_not_started", "Start setting up your authenticator app first.")
	errMFANotSetUp      = apperr.Conflict("mfa_not_set_up", "Set up your authenticator app first.")
	errMFANotPending    = apperr.Conflict("mfa_already_verified", "This session is already signed in.")
	errSetupCode        = apperr.Validation(apperr.FieldError{Field: "code", Message: "is incorrect. Check your authenticator app and try again."})
)

// errInvalidCode is the 401 for a wrong code on verify, with how many tries are left.
func errInvalidCode(remaining int) *apperr.Error {
	msg := "That code isn't right. Try again."
	if remaining == 0 {
		msg = "Too many incorrect codes. Sign in again."
	}
	return apperr.New(apperr.KindUnauthorized, "mfa-invalid-code", msg).WithExtension("attempts_remaining", remaining)
}

// ClearsSession reports whether err means the session is gone and its cookie should be
// cleared: an expired or revoked session, or a pending session just revoked for too many codes.
func ClearsSession(err error) bool {
	if IsSessionInvalid(err) {
		return true
	}
	e, ok := apperr.As(err)
	return ok && e.Code == "mfa-invalid-code" && e.Extensions["attempts_remaining"] == 0
}

// --------------------------------------------------------------------------- setup

// MFASetup is a new, unconfirmed authenticator secret.
type MFASetup struct {
	Secret     string // base32, for manual entry
	OTPAuthURI string // for the QR code
}

// mfaTx runs fn for the caller's own MFA rows: as the caller's user (RLS limits user_mfa and
// mfa_recovery_codes to it) and, for audit entries, in the organisation the session has or
// will have once verified. The user always comes from the session, never from the request.
func (s *Service) mfaTx(ctx context.Context, p access.Principal, fn func(tx *db.Tx) error) error {
	org := p.OrgID
	if org == uuid.Nil {
		org = p.PendingOrgID
	}
	return s.DB.InTenantTx(ctx, db.Tenant{OrgID: org, UserID: p.UserID}, fn)
}

func auditOrg(p access.Principal) uuid.UUID {
	if p.OrgID != uuid.Nil {
		return p.OrgID
	}
	return p.PendingOrgID
}

// StartMFASetup returns the unconfirmed secret for a pending session that needs setup, creating
// it on the first call. It refuses once MFA is set up, so it can never replace a working secret.
func (s *Service) StartMFASetup(ctx context.Context) (MFASetup, error) {
	p, err := access.Authenticated(ctx)
	if err != nil {
		return MFASetup{}, err
	}
	if p.MFAPending != MFASetupRequired {
		return MFASetup{}, errMFAAlreadySetUp
	}
	var secret string
	err = s.mfaTx(ctx, p, func(tx *db.Tx) error {
		m, err := tx.GetUserMFA(ctx, p.UserID)
		switch {
		case err == nil && m.EnabledAt != nil:
			return errMFAAlreadySetUp
		case err == nil:
			// An unconfirmed setup already exists (a reload, another tab or device): show the same
			// secret again, or the app the user already scanned would stop matching.
			b, err := s.box.open(p.UserID, m.SecretCiphertext)
			secret = string(b)
			return err
		case !db.IsNoRows(err):
			return err
		}
		key, err := totp.Generate(totp.GenerateOpts{
			Issuer: TOTPIssuer, AccountName: p.Email, Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
		})
		if err != nil {
			return err
		}
		secret = key.Secret()
		return tx.StartUserMFASetup(ctx, store.StartUserMFASetupParams{
			UserID: p.UserID, SecretCiphertext: s.box.seal(p.UserID, []byte(secret)),
		})
	})
	if err != nil {
		return MFASetup{}, err
	}
	return MFASetup{Secret: secret, OTPAuthURI: TOTPURI(p.Email, secret)}, nil
}

// ConfirmMFASetup checks a code against the unconfirmed secret. On success it enables MFA,
// upgrades the session (with a new token) and returns that token and 10 recovery codes.
// A wrong code is a 422 and changes nothing, so the user can try again.
func (s *Service) ConfirmMFASetup(ctx context.Context, code string) (string, []string, error) {
	p, err := access.Authenticated(ctx)
	if err != nil {
		return "", nil, err
	}
	if p.MFAPending != MFASetupRequired {
		return "", nil, errMFAAlreadySetUp
	}
	var token string
	var codes []string
	err = s.mfaTx(ctx, p, func(tx *db.Tx) error {
		m, err := tx.GetUserMFA(ctx, p.UserID)
		if db.IsNoRows(err) {
			return errMFASetupNotBegun
		} else if err != nil {
			return err
		}
		if m.EnabledAt != nil {
			return errMFAAlreadySetUp
		}
		secret, err := s.box.open(p.UserID, m.SecretCiphertext)
		if err != nil {
			return err
		}
		now := s.Now()
		step, ok := matchTOTP(string(secret), code, now)
		if !ok {
			return errSetupCode
		}
		if n, err := tx.EnableUserMFA(ctx, store.EnableUserMFAParams{UserID: p.UserID, EnabledAt: &now, LastUsedStep: step}); err != nil {
			return err
		} else if n == 0 {
			return errMFAAlreadySetUp // a concurrent confirm won
		}
		if codes, err = replaceRecoveryCodes(ctx, tx, p.UserID); err != nil {
			return err
		}
		// Sign in is complete, so clear the failure count Login left in place.
		if err := tx.DeleteLoginAttempt(ctx, normaliseEmail(p.Email)); err != nil {
			return err
		}
		if token, err = s.upgradeSession(ctx, tx, p.SessionID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{
			OrgID: auditOrg(p), ActorID: p.UserID, Action: "auth.mfa_enabled", TargetType: "user", TargetID: p.UserID,
		})
	})
	if err != nil {
		return "", nil, err
	}
	return token, codes, nil
}

// replaceRecoveryCodes deletes every recovery code of userID and stores 10 new ones (hashed),
// returning them in plain text for the one time they're shown.
func replaceRecoveryCodes(ctx context.Context, tx *db.Tx, userID uuid.UUID) ([]string, error) {
	if err := tx.DeleteRecoveryCodes(ctx, userID); err != nil {
		return nil, err
	}
	codes := newRecoveryCodes()
	for _, c := range codes {
		if err := tx.CreateRecoveryCode(ctx, store.CreateRecoveryCodeParams{
			ID: ids.New(), UserID: userID, CodeHash: hashRecoveryCode(c),
		}); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

// upgradeSession turns a pending session into a full one with a new token, so a pending
// token seen in transit can't become a full session (design D1). Full-session lifetime
// starts now.
func (s *Service) upgradeSession(ctx context.Context, tx *db.Tx, sessionID uuid.UUID) (string, error) {
	token, hash := ids.NewToken()
	now := s.Now()
	n, err := tx.VerifySession(ctx, store.VerifySessionParams{
		ID: sessionID, TokenHash: hash, ExpiresAt: now.Add(AbsoluteTimeout), LastSeenAt: now,
	})
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", errSessionInvalid
	}
	return token, nil
}

// -------------------------------------------------------------------------- verify

// VerifyMFA completes sign in with an authenticator code or a recovery code (told apart by
// their format) and returns the new session token. Each wrong code counts against the session;
// the MaxMFAFailures-th revokes it.
func (s *Service) VerifyMFA(ctx context.Context, code string) (string, error) {
	p, err := access.Authenticated(ctx)
	if err != nil {
		return "", err
	}
	switch p.MFAPending {
	case MFAVerificationRequired:
	case MFASetupRequired:
		return "", errMFANotSetUp
	default:
		return "", errMFANotPending
	}

	var token string
	var outcome error // a wrong code: returned after the failure count commits
	err = s.mfaTx(ctx, p, func(tx *db.Tx) error {
		m, err := tx.GetUserMFA(ctx, p.UserID)
		if db.IsNoRows(err) || (err == nil && m.EnabledAt == nil) {
			return errMFANotSetUp
		} else if err != nil {
			return err
		}
		now := s.Now()
		recovery := looksLikeRecoveryCode(code)
		ev := audit.Event{OrgID: auditOrg(p), ActorID: p.UserID, TargetType: "user", TargetID: p.UserID}

		// Wrong codes also count against the per-email sign-in limit, across every pending
		// session, so signing in again doesn't buy more guesses. Once locked, no code is checked.
		email := normaliseEmail(p.Email)
		attempt, err := tx.GetLoginAttempt(ctx, email)
		hasAttempt := err == nil
		if err != nil && !db.IsNoRows(err) {
			return err
		}
		if signInLocked(attempt, hasAttempt, now) {
			outcome = errInvalidCode(0)
			if err := tx.RevokeSession(ctx, store.RevokeSessionParams{ID: p.SessionID, RevokedAt: &now}); err != nil {
				return err
			}
			ev.Action, ev.Details = "auth.mfa_session_revoked", map[string]any{"reason": "locked_out"}
			return audit.Record(ctx, tx, ev)
		}

		var ok bool
		if recovery {
			n, err := tx.UseRecoveryCode(ctx, store.UseRecoveryCodeParams{UserID: p.UserID, CodeHash: hashRecoveryCode(code), UsedAt: &now})
			if err != nil {
				return err
			}
			ok = n == 1
		} else {
			secret, err := s.box.open(p.UserID, m.SecretCiphertext)
			if err != nil {
				return err
			}
			if step, match := matchTOTP(string(secret), code, now); match {
				// Replay check: the step must be later than any already accepted for this user.
				n, err := tx.UseMFAStep(ctx, store.UseMFAStepParams{UserID: p.UserID, LastUsedStep: step})
				if err != nil {
					return err
				}
				ok = n == 1
			}
		}

		if !ok {
			failures, err := tx.RecordSessionMFAFailure(ctx, p.SessionID)
			if err != nil {
				return err
			}
			emailFailures, lockedUntil, err := countSignInFailure(ctx, tx, email, attempt, hasAttempt, now)
			if err != nil {
				return err
			}
			remaining := max(min(MaxMFAFailures-int(failures), maxFailedLogins-int(emailFailures)), 0)
			ev.Action = "auth.mfa_failed"
			ev.Details = map[string]any{"method": method(recovery), "attempts_remaining": remaining}
			if err := audit.Record(ctx, tx, ev); err != nil {
				return err
			}
			outcome = errInvalidCode(remaining)
			if remaining > 0 {
				return nil
			}
			if err := tx.RevokeSession(ctx, store.RevokeSessionParams{ID: p.SessionID, RevokedAt: &now}); err != nil {
				return err
			}
			ev.Action, ev.Details = "auth.mfa_session_revoked", map[string]any{"failures": failures}
			if err := audit.Record(ctx, tx, ev); err != nil {
				return err
			}
			if lockedUntil == nil {
				return nil
			}
			ev.Action, ev.Details = "auth.locked_out", map[string]any{"email": email, "locked_until": lockedUntil.UTC()}
			return audit.Record(ctx, tx, ev)
		}

		// Sign in is complete: only now is the failure count cleared.
		if hasAttempt {
			if err := tx.DeleteLoginAttempt(ctx, email); err != nil {
				return err
			}
		}
		if token, err = s.upgradeSession(ctx, tx, p.SessionID); err != nil {
			return err
		}
		ev.Action, ev.Details = "auth.mfa_verified", map[string]any{"method": method(recovery)}
		if err := audit.Record(ctx, tx, ev); err != nil {
			return err
		}
		if !recovery {
			return nil
		}
		left, err := tx.CountUnusedRecoveryCodes(ctx, p.UserID)
		if err != nil {
			return err
		}
		ev.Action, ev.Details = "auth.mfa_recovery_code_used", map[string]any{"recovery_codes_remaining": left}
		return audit.Record(ctx, tx, ev)
	})
	if err != nil {
		return "", err
	}
	return token, outcome
}

func method(recovery bool) string {
	if recovery {
		return "recovery_code"
	}
	return "totp"
}

// --------------------------------------------------------------- recovery codes

// RegenerateRecoveryCodes replaces the signed-in user's recovery codes. Full sessions only:
// the router refuses pending sessions before this is reached.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context) ([]string, error) {
	p, err := access.Authenticated(ctx)
	if err != nil {
		return nil, err
	}
	if p.MFAPending != "" {
		return nil, errMFARequired(p.MFAPending)
	}
	var codes []string
	err = s.mfaTx(ctx, p, func(tx *db.Tx) error {
		m, err := tx.GetUserMFA(ctx, p.UserID)
		if db.IsNoRows(err) || (err == nil && m.EnabledAt == nil) {
			return errMFANotSetUp
		} else if err != nil {
			return err
		}
		if codes, err = replaceRecoveryCodes(ctx, tx, p.UserID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{
			OrgID: auditOrg(p), ActorID: p.UserID, Action: "auth.mfa_recovery_codes_regenerated",
			TargetType: "user", TargetID: p.UserID,
		})
	})
	return codes, err
}

// ----------------------------------------------------------------- operator tasks

// ErrNoSuchUser is returned by operator commands for an unknown email.
var ErrNoSuchUser = errors.New("no user with that email")

// ResetMFA removes a user's MFA secret and recovery codes and revokes all their sessions, so
// they set MFA up again at next sign in (design D6). Operator only: not exposed over HTTP.
// Run it on the owner (migration) connection; RLS still applies, so it sets the user.
func ResetMFA(ctx context.Context, pool *db.Pool, email string, now time.Time) (uuid.UUID, error) {
	var userID uuid.UUID
	err := pool.InAuthTx(ctx, func(tx *db.Tx) error {
		u, err := findUserByEmail(ctx, tx, normaliseEmail(email))
		if err != nil {
			return err
		}
		if u == nil {
			return ErrNoSuchUser
		}
		userID = u.ID
		if err := tx.SetUser(ctx, u.ID); err != nil {
			return err
		}
		if err := tx.DeleteRecoveryCodes(ctx, u.ID); err != nil {
			return err
		}
		if err := tx.DeleteUserMFA(ctx, u.ID); err != nil {
			return err
		}
		if err := tx.RevokeUserSessions(ctx, store.RevokeUserSessionsParams{UserID: u.ID, RevokedAt: &now}); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{
			Action: "auth.mfa_reset", TargetType: "user", TargetID: u.ID, Details: map[string]any{"by": "operator"},
		})
	})
	return userID, err
}
