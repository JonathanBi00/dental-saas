package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"dentalsaas/internal/access"
	"dentalsaas/internal/api/gen"
	"dentalsaas/internal/identity"
	"dentalsaas/internal/platform/testdb"
)

// user-auth spec "Successful sign in": a user with MFA set up gets a pending session that
// asks for a code and reveals nothing about their organisations.
func TestLoginAsksForCodeWhenMFAIsSetUp(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "MFA Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)
	h.enableMFA(t, owner.UserID)

	c := h.client()
	s := c.loginPassword(t, owner.Email, testdb.Password)
	if s.MfaStatus != gen.VerificationRequired {
		t.Errorf("mfa_status = %q, want verification_required", s.MfaStatus)
	}
	if s.User.Id != owner.UserID {
		t.Errorf("user = %+v", s.User)
	}
	if len(s.Memberships) != 0 || s.ActiveOrganisationId != nil || len(s.Permissions) != 0 {
		t.Errorf("pending session reveals organisation data: %+v", s)
	}
	// GET /auth/session works for a pending session and says the same.
	if again := c.session(t); again.MfaStatus != gen.VerificationRequired || len(again.Memberships) != 0 {
		t.Errorf("GET /auth/session = %+v", again)
	}
}

// user-auth spec "Pending session cannot reach organisation data".
func TestPendingSessionCannotReachOrganisationData(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Pending Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)

	for _, path := range []string{"/api/v1/patients", "/api/v1/locations", "/api/v1/members", "/api/v1/audit-events"} {
		r := c.get(path)
		p := expectProblem(t, r, http.StatusUnauthorized, "mfa-required")
		if !strings.Contains(string(r.Body), `"mfa_status":"setup_required"`) {
			t.Errorf("%s: problem %s lacks mfa_status", path, r.Body)
		}
		if p.Detail == "" {
			t.Errorf("%s: problem has no detail", path)
		}
		// The cookie is kept, so the client can carry on with the MFA step.
		if strings.Contains(r.Header.Get("Set-Cookie"), "Max-Age=0") {
			t.Errorf("%s: cleared the pending session's cookie", path)
		}
	}
	// Switching organisation is also refused.
	expectProblem(t, c.post("/api/v1/auth/session/organisation", map[string]any{"organisation_id": org}),
		http.StatusUnauthorized, "mfa-required")
}

// user-auth spec "Pending session can still sign out".
func TestPendingSessionCanSignOut(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Signout Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)
	token := c.sessionCookie()

	r := c.post("/api/v1/auth/logout", nil)
	if r.Status != http.StatusNoContent {
		t.Fatalf("logout status %d: %s", r.Status, r.Body)
	}
	// The old token is revoked, so it can't be completed with MFA later either.
	expectProblem(t, h.withSessionCookie(token).get("/api/v1/auth/session"), http.StatusUnauthorized, "unauthorized")
}

// user-auth spec "Pending session expires": 10 minutes from creation, whatever the activity.
func TestPendingSessionExpires(t *testing.T) {
	h := newHarness(t)
	org := testdb.CreateOrg(t, h.env.Pool, "Expiry Org")
	owner := testdb.CreateMember(t, h.env.Pool, org, access.RoleOwner)

	c := h.client()
	c.loginPassword(t, owner.Email, testdb.Password)

	// Activity doesn't extend it.
	h.clock.Advance(5 * time.Minute)
	c.session(t)
	h.clock.Advance(identity.PendingTimeout - 5*time.Minute + time.Minute) // 11 minutes in
	expectProblem(t, c.get("/api/v1/auth/session"), http.StatusUnauthorized, "unauthorized")
}
