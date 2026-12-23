package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"dentalsaas/internal/access"
	"dentalsaas/internal/api/gen"
	"dentalsaas/internal/identity"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/platform/testdb"
)

// wrongCode returns a 6-digit code that differs from code.
func wrongCode(code string) string {
	b := []byte(code)
	b[0] = '0' + (b[0]-'0'+1)%10
	return string(b)
}

// attemptsRemaining decodes attempts_remaining from an mfa-invalid-code problem.
func attemptsRemaining(t *testing.T, r resp) int {
	t.Helper()
	expectProblem(t, r, http.StatusUnauthorized, "mfa-invalid-code")
	var body struct {
		AttemptsRemaining *int `json:"attempts_remaining"`
	}
	if err := json.Unmarshal(r.Body, &body); err != nil || body.AttemptsRemaining == nil {
		t.Fatalf("no attempts_remaining in %s", r.Body)
	}
	return *body.AttemptsRemaining
}

func (c *client) verify(code string) resp {
	return c.post("/api/v1/auth/mfa/verify", map[string]string{"code": code})
}

// auditDetails returns the details of every audit entry about userID, as JSON text.
func (h *harness) auditDetails(t *testing.T, userID uuid.UUID) []string {
	t.Helper()
	var out []string
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, "SELECT action || ' ' || details::text FROM audit_events WHERE target_id = $1 OR actor_user_id = $1", userID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out
}

var recoveryCodeFormat = regexp.MustCompile(`^[a-z2-9]{5}-[a-z2-9]{5}$`)

// ------------------------------------------------------------------- 3.2 setup

// user-auth spec "Complete setup".
func TestCompleteMFASetup(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Setup Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	if s := c.loginPassword(t, owner.Email, testdb.Password); s.MfaStatus != gen.SetupRequired {
		t.Fatalf("mfa_status = %q, want setup_required", s.MfaStatus)
	}
	pending := c.sessionCookie()

	var setup gen.MfaSetup
	expect(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusOK, &setup)
	if !strings.HasPrefix(setup.OtpauthUri, "otpauth://totp/") || !strings.Contains(setup.OtpauthUri, "secret="+setup.Secret) ||
		!strings.Contains(setup.OtpauthUri, "issuer=Dental%20SaaS") {
		t.Errorf("otpauth_uri = %q", setup.OtpauthUri)
	}
	h.setAuthenticator(owner.UserID, setup.Secret)

	// Starting again (a reload, or another tab) shows the same secret, so the scanned app still works.
	var again gen.MfaSetup
	expect(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusOK, &again)
	if again.Secret != setup.Secret {
		t.Error("a second setup call replaced the unconfirmed secret")
	}

	var done gen.MfaSetupComplete
	r := c.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": h.code(t, owner.UserID)})
	expect(t, r, http.StatusOK, &done)
	if done.MfaStatus != gen.Verified || done.ActiveOrganisationId == nil || *done.ActiveOrganisationId != org || len(done.Memberships) != 1 {
		t.Errorf("session after setup = %+v", done)
	}
	if len(done.RecoveryCodes) != 10 {
		t.Fatalf("got %d recovery codes, want 10", len(done.RecoveryCodes))
	}
	for _, code := range done.RecoveryCodes {
		if !recoveryCodeFormat.MatchString(code) {
			t.Errorf("recovery code %q is not xxxxx-xxxxx", code)
		}
	}

	// The token was rotated: the pending one is dead, the new one reaches organisation data.
	if c.sessionCookie() == pending {
		t.Error("session token was not rotated")
	}
	expectProblem(t, h.withSessionCookie(pending).get("/api/v1/auth/session"), http.StatusUnauthorized, "unauthorized")
	expect(t, c.get("/api/v1/patients"), http.StatusOK, nil)

	if n := h.countTargetAudit(t, "auth.mfa_enabled", owner.UserID); n != 1 {
		t.Errorf("auth.mfa_enabled entries = %d, want 1", n)
	}
	testdb.AssertAudited(t, h.env.Pool, org, "auth.mfa_enabled", &owner.UserID)
}

// A second pending session started before setup was finished elsewhere asks for a code
// instead of a setup it can no longer do.
func TestSetupFinishedInAnotherSession(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Two Devices Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	laptop, phone := h.client(), h.client()
	laptop.loginPassword(t, owner.Email, testdb.Password)
	phone.loginPassword(t, owner.Email, testdb.Password)

	var setup gen.MfaSetup
	expect(t, phone.post("/api/v1/auth/mfa/setup", nil), http.StatusOK, &setup)
	h.setAuthenticator(owner.UserID, setup.Secret)
	expect(t, phone.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": h.code(t, owner.UserID)}), http.StatusOK, nil)

	var s gen.SessionInfo
	expect(t, laptop.get("/api/v1/auth/session"), http.StatusOK, &s)
	if s.MfaStatus != gen.VerificationRequired {
		t.Fatalf("laptop mfa_status = %q, want verification_required", s.MfaStatus)
	}
	expect(t, laptop.verify(h.code(t, owner.UserID)), http.StatusOK, nil)
	expect(t, laptop.get("/api/v1/patients"), http.StatusOK, nil)
}

// user-auth spec "Wrong code during setup".
func TestWrongCodeDuringSetup(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Setup Wrong Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	var setup gen.MfaSetup
	expect(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusOK, &setup)
	h.setAuthenticator(owner.UserID, setup.Secret)

	good := h.code(t, owner.UserID)
	for range 6 { // setup has no attempt limit; the 10-minute expiry bounds it
		expectProblem(t, c.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": wrongCode(good)}),
			http.StatusUnprocessableEntity, "validation_failed")
	}
	if s := c.session(t); s.MfaStatus != gen.SetupRequired {
		t.Errorf("mfa_status after a wrong code = %q, want setup_required", s.MfaStatus)
	}
	if n := h.countTargetAudit(t, "auth.mfa_enabled", owner.UserID); n != 0 {
		t.Errorf("MFA enabled after a wrong code")
	}
	// The user can try again.
	expect(t, c.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": good}), http.StatusOK, nil)
}

// user-auth spec "Setup is not available once MFA is set up".
func TestSetupNotAvailableOnceSetUp(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Setup Twice Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)

	// From a pending session...
	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	expectProblem(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusConflict, "mfa_already_set_up")
	expectProblem(t, c.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": "123456"}), http.StatusConflict, "mfa_already_set_up")

	// ...and from a full one.
	expect(t, c.verify(h.code(t, owner.UserID)), http.StatusOK, nil)
	expectProblem(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusConflict, "mfa_already_set_up")

	// The existing secret still works.
	c2 := h.client()
	c2.loginPassword(t, owner.Email, testdb.Password)
	expect(t, c2.verify(h.code(t, owner.UserID)), http.StatusOK, nil)
}

// ------------------------------------------------------------------ 3.3 verify

// user-auth spec "Second factor completes sign in" and "User with a single organisation".
func TestSecondFactorCompletesSignIn(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Verify Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	pending := c.sessionCookie()

	var s gen.SessionInfo
	expect(t, c.verify(h.code(t, owner.UserID)), http.StatusOK, &s)
	if s.MfaStatus != gen.Verified || s.ActiveOrganisationId == nil || *s.ActiveOrganisationId != org ||
		len(s.Memberships) != 1 || len(s.Permissions) == 0 {
		t.Errorf("session after verify = %+v", s)
	}
	if c.sessionCookie() == pending {
		t.Error("session token was not rotated")
	}
	expectProblem(t, h.withSessionCookie(pending).get("/api/v1/patients"), http.StatusUnauthorized, "unauthorized")
	expect(t, c.get("/api/v1/patients"), http.StatusOK, nil)
	testdb.AssertAudited(t, h.env.Pool, org, "auth.mfa_verified", &owner.UserID)
}

// user-auth spec "Too many wrong codes" and audit-log spec "Incorrect code is audited".
func TestTooManyWrongCodes(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Wrong Codes Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	token := c.sessionCookie()
	good := h.code(t, owner.UserID)

	for want := 4; want >= 1; want-- {
		r := c.verify(wrongCode(good))
		if got := attemptsRemaining(t, r); got != want {
			t.Fatalf("attempts_remaining = %d, want %d", got, want)
		}
		if strings.Contains(r.Header.Get("Set-Cookie"), "Max-Age=0") {
			t.Fatal("cookie cleared before the 5th wrong code")
		}
	}
	r := c.verify(wrongCode(good))
	if got := attemptsRemaining(t, r); got != 0 {
		t.Fatalf("attempts_remaining on the 5th = %d, want 0", got)
	}
	if !strings.Contains(r.Header.Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("5th wrong code didn't clear the cookie: %q", r.Header.Get("Set-Cookie"))
	}

	// The session is revoked: even the right code can't finish it.
	expectProblem(t, h.withSessionCookie(token).verify(good), http.StatusUnauthorized, "unauthorized")
	// The wrong codes count against the email's sign-in limit too, so signing in again (which
	// would otherwise buy 5 more guesses) is locked out like 5 wrong passwords.
	r = h.client().post("/api/v1/auth/login", map[string]string{"email": owner.Email, "password": testdb.Password})
	expect(t, r, http.StatusTooManyRequests, nil)

	if n := h.countTargetAudit(t, "auth.mfa_failed", owner.UserID); n != 5 {
		t.Errorf("auth.mfa_failed entries = %d, want 5", n)
	}
	if n := h.countTargetAudit(t, "auth.mfa_session_revoked", owner.UserID); n != 1 {
		t.Errorf("auth.mfa_session_revoked entries = %d, want 1", n)
	}
	e := testdb.AssertAudited(t, h.env.Pool, org, "auth.mfa_failed", &owner.UserID)
	if e.Ip == "" || e.ActorUserID == nil || *e.ActorUserID != owner.UserID {
		t.Errorf("auth.mfa_failed entry lacks the user or IP: %+v", e)
	}
	// No entry contains a code.
	for _, d := range h.auditDetails(t, owner.UserID) {
		if strings.Contains(d, good) || strings.Contains(d, wrongCode(good)) {
			t.Errorf("audit entry contains a code: %s", d)
		}
	}
}

// Signing in again with the password doesn't reset the code limit: guesses spread over several
// pending sessions still lock the email after 5. A correct code clears the count.
func TestWrongCodesCountAcrossSessions(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Spread Codes Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)
	good := h.code(t, owner.UserID)

	// 3 wrong codes, then the right one: sign in completes and the count is cleared.
	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	for range 3 {
		c.verify(wrongCode(good))
	}
	expect(t, c.verify(good), http.StatusOK, nil)

	// 2 + 2 wrong codes over two fresh sign-ins: the 4th overall leaves 1 attempt.
	for want := range []int{0, 1} {
		c := h.client()
		c.loginPassword(t, owner.Email, testdb.Password)
		c.verify(wrongCode(good))
		r := c.verify(wrongCode(good))
		if got, w := attemptsRemaining(t, r), 3-2*want; got != w {
			t.Fatalf("round %d: attempts_remaining = %d, want %d", want, got, w)
		}
	}
	// A third sign-in still works (4 failures), but its first wrong code is the 5th: revoked.
	c = h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	if got := attemptsRemaining(t, c.verify(wrongCode(good))); got != 0 {
		t.Fatalf("5th wrong code overall: attempts_remaining = %d, want 0", got)
	}
	r := h.client().post("/api/v1/auth/login", map[string]string{"email": owner.Email, "password": testdb.Password})
	expect(t, r, http.StatusTooManyRequests, nil)
	if n := h.countTargetAudit(t, "auth.locked_out", owner.UserID); n != 1 {
		t.Errorf("auth.locked_out entries = %d, want 1", n)
	}
}

// user-auth spec "Replayed code".
func TestReplayedCodeIsRejected(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Replay Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)
	code := h.code(t, owner.UserID)

	c1 := h.client()
	c1.loginPassword(t, owner.Email, testdb.Password)
	expect(t, c1.verify(code), http.StatusOK, nil)

	c2 := h.client()
	c2.loginPassword(t, owner.Email, testdb.Password)
	if got := attemptsRemaining(t, c2.verify(code)); got != 4 {
		t.Errorf("attempts_remaining = %d, want 4", got)
	}
}

// design D3: which user's MFA is checked comes from the session, so another user's valid code
// is just a wrong code.
func TestAnotherUsersCodeIsRejected(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Two Users Org")
	a := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	b := testdb.CreateMember(t, h.env.Pool, org, access.RoleAdmin)
	h.enableMFA(t, a.UserID)
	h.enableMFA(t, b.UserID)

	c := h.client()
	c.loginPassword(t, b.Email, testdb.Password)
	attemptsRemaining(t, c.verify(h.code(t, a.UserID)))
}

// user-auth spec "Sign in with a recovery code" and audit-log spec "Recovery code use is audited".
func TestSignInWithRecoveryCode(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Recovery Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	codes := c.setupMFA(t).RecoveryCodes
	expect(t, c.post("/api/v1/auth/logout", nil), http.StatusNoContent, nil)

	// Case and the hyphen don't matter.
	typed := strings.ToUpper(strings.ReplaceAll(codes[3], "-", ""))
	c.loginPassword(t, owner.Email, testdb.Password)
	var s gen.SessionInfo
	expect(t, c.verify(typed), http.StatusOK, &s)
	if s.MfaStatus != gen.Verified {
		t.Errorf("mfa_status = %q", s.MfaStatus)
	}
	e := testdb.AssertAudited(t, h.env.Pool, org, "auth.mfa_recovery_code_used", &owner.UserID)
	var details map[string]any
	_ = json.Unmarshal(e.Details, &details)
	if details["recovery_codes_remaining"] != float64(9) {
		t.Errorf("recovery_codes_remaining = %v, want 9", details["recovery_codes_remaining"])
	}

	// The same code doesn't work twice.
	expect(t, c.post("/api/v1/auth/logout", nil), http.StatusNoContent, nil)
	c.loginPassword(t, owner.Email, testdb.Password)
	attemptsRemaining(t, c.verify(codes[3]))

	for _, d := range h.auditDetails(t, owner.UserID) {
		for _, code := range codes {
			if strings.Contains(d, code) || strings.Contains(strings.ToLower(d), strings.ReplaceAll(code, "-", "")) {
				t.Errorf("audit entry contains a recovery code: %s", d)
			}
		}
	}
}

// --------------------------------------------------------- 3.4 recovery codes

// user-auth spec "Generate new recovery codes".
func TestGenerateNewRecoveryCodes(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Regenerate Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	old := c.setupMFA(t).RecoveryCodes

	var fresh gen.RecoveryCodes
	expect(t, c.post("/api/v1/auth/mfa/recovery-codes", nil), http.StatusOK, &fresh)
	if len(fresh.RecoveryCodes) != 10 {
		t.Fatalf("got %d codes, want 10", len(fresh.RecoveryCodes))
	}
	for _, n := range fresh.RecoveryCodes {
		for _, o := range old {
			if n == o {
				t.Errorf("new code %s repeats an old one", n)
			}
		}
	}
	testdb.AssertAudited(t, h.env.Pool, org, "auth.mfa_recovery_codes_regenerated", &owner.UserID)

	// No old code works any more; a new one does.
	for _, code := range old[:2] {
		p := h.client()
		p.loginPassword(t, owner.Email, testdb.Password)
		attemptsRemaining(t, p.verify(code))
	}
	p := h.client()
	p.loginPassword(t, owner.Email, testdb.Password)
	expect(t, p.verify(fresh.RecoveryCodes[0]), http.StatusOK, nil)

	// A pending session can't generate codes.
	pending := h.client()
	pending.loginPassword(t, owner.Email, testdb.Password)
	expectProblem(t, pending.post("/api/v1/auth/mfa/recovery-codes", nil), http.StatusUnauthorized, "mfa-required")
}

// ---------------------------------------------------------- 3.5 password reset

// user-auth spec "Sign in after a password reset".
func TestPasswordResetDoesNotBypassMFA(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Reset MFA Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)

	c := h.client()
	expect(t, c.post("/api/v1/auth/password-reset/request", map[string]string{"email": owner.Email}), http.StatusAccepted, nil)
	token := h.tokenFromMail(t, owner.Email)
	const newPassword = "a-brand-new-password-42"
	expect(t, c.post("/api/v1/auth/password-reset/complete", map[string]string{"token": token, "password": newPassword}), http.StatusNoContent, nil)

	if c.sessionCookie() != "" {
		t.Error("password reset signed the user in")
	}
	if s := c.loginPassword(t, owner.Email, newPassword); s.MfaStatus != gen.VerificationRequired {
		t.Errorf("mfa_status after reset = %q, want verification_required", s.MfaStatus)
	}
	expectProblem(t, c.get("/api/v1/patients"), http.StatusUnauthorized, "mfa-required")
}

// ------------------------------------------------------- 4.1 operator reset

// user-auth spec "Reset after a lost device" and audit-log spec "Operator reset is audited".
func TestOperatorMFAReset(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Operator Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	c := h.signedIn(t, owner.Email) // sets MFA up

	ctx := context.Background()
	ownerPool, err := db.Open(ctx, h.env.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer ownerPool.Close()

	if _, err := identity.ResetMFA(ctx, ownerPool, strings.ToUpper(owner.Email), h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	expectProblem(t, c.get("/api/v1/auth/session"), http.StatusUnauthorized, "unauthorized")
	if s := h.client().loginPassword(t, owner.Email, testdb.Password); s.MfaStatus != gen.SetupRequired {
		t.Errorf("mfa_status after reset = %q, want setup_required", s.MfaStatus)
	}
	var rows int
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		return conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_mfa WHERE user_id = $1)
			+ (SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1)`, owner.UserID).Scan(&rows)
	})
	if rows != 0 {
		t.Errorf("%d MFA rows left after reset", rows)
	}

	var orgID, actor *uuid.UUID
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		return conn.QueryRow(ctx, "SELECT org_id, actor_user_id FROM audit_events WHERE action = 'auth.mfa_reset' AND target_id = $1",
			owner.UserID).Scan(&orgID, &actor)
	})
	if orgID != nil || actor != nil {
		t.Errorf("auth.mfa_reset org=%v actor=%v, want both null", orgID, actor)
	}

	if _, err := identity.ResetMFA(ctx, ownerPool, "nobody@example.com", h.clock.Now()); err != identity.ErrNoSuchUser {
		t.Errorf("reset of an unknown email = %v, want ErrNoSuchUser", err)
	}
}
