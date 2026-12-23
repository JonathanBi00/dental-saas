package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"dentalsaas/internal/access"
	"dentalsaas/internal/api"
	"dentalsaas/internal/api/gen"
	"dentalsaas/internal/auditlog"
	"dentalsaas/internal/identity"
	"dentalsaas/internal/patients"
	"dentalsaas/internal/platform/httpx"
	"dentalsaas/internal/platform/mail"
	"dentalsaas/internal/platform/testdb"
	"dentalsaas/internal/tenancy"
)

func TestMain(m *testing.M) { testdb.Main(m) }

const appOrigin = "http://app.test"

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type harness struct {
	t     *testing.T
	env   *testdb.Env
	srv   *httptest.Server
	mail  *mail.Recorder
	clock *clock

	mfaMu sync.Mutex
	mfa   map[uuid.UUID]*authenticator
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	env := testdb.Start(t)
	h := &harness{t: t, env: env, mail: &mail.Recorder{}, clock: &clock{now: time.Now()}, mfa: map[uuid.UUID]*authenticator{}}

	ident, err := identity.New(env.Pool, h.mail, appOrigin, testdb.MFAKey)
	if err != nil {
		t.Fatal(err)
	}
	ident.Now = h.clock.Now
	ten := tenancy.New(env.Pool)
	ten.Now = h.clock.Now
	pat := patients.New(env.Pool)
	pat.Now = h.clock.Now

	h.srv = httptest.NewServer(api.NewHandler(api.Deps{
		DB: env.Pool, Identity: ident, Tenancy: ten,
		Members: &access.MemberService{DB: env.Pool}, Audit: &auditlog.Service{DB: env.Pool},
		Patients:       pat,
		AllowedOrigins: []string{appOrigin},
	}))
	t.Cleanup(h.srv.Close)
	return h
}

type client struct {
	h  *harness
	hc *http.Client
}

func (h *harness) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{h: h, hc: &http.Client{Jar: jar}}
}

type resp struct {
	Status int
	Body   []byte
	Header http.Header
}

// do sends a request as the web app would (same-origin Origin header, JSON body).
func (c *client) do(method, path string, body any) resp {
	c.h.t.Helper()
	hdr := map[string]string{}
	if method != http.MethodGet {
		hdr["Origin"] = appOrigin
	}
	return c.doWith(hdr, method, path, body)
}

// doWith sends a request with exactly the given extra headers (no Origin unless supplied).
func (c *client) doWith(hdr map[string]string, method, path string, body any) resp {
	c.h.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.h.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.h.srv.URL+path, r)
	if err != nil {
		c.h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		c.h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Body: b, Header: res.Header}
}

func (c *client) get(path string) resp             { return c.do(http.MethodGet, path, nil) }
func (c *client) post(path string, body any) resp  { return c.do(http.MethodPost, path, body) }
func (c *client) patch(path string, body any) resp { return c.do(http.MethodPatch, path, body) }
func (c *client) sessionCookie() string {
	u, _ := url.Parse(c.h.srv.URL)
	for _, ck := range c.hc.Jar.Cookies(u) {
		if ck.Name == identity.CookieName {
			return ck.Value
		}
	}
	return ""
}

// withSessionCookie returns a new client that presents the given session cookie value.
func (h *harness) withSessionCookie(value string) *client {
	c := h.client()
	u, _ := url.Parse(h.srv.URL)
	c.hc.Jar.SetCookies(u, []*http.Cookie{{Name: identity.CookieName, Value: value, Path: "/"}})
	return c
}

// session fetches the caller's current session info.
func (c *client) session(t *testing.T) gen.SessionInfo {
	t.Helper()
	var s gen.SessionInfo
	expect(t, c.get("/api/v1/auth/session"), http.StatusOK, &s)
	return s
}

// expect fails the test unless the response has the given status, and decodes the body into v.
func expect(t *testing.T, r resp, status int, v any) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status %d, want %d; body: %s", r.Status, status, r.Body)
	}
	if v != nil {
		if err := json.Unmarshal(r.Body, v); err != nil {
			t.Fatalf("decode %s: %v", r.Body, err)
		}
	}
}

// expectProblem asserts an error status and problem type code, returning the problem.
func expectProblem(t *testing.T, r resp, status int, code string) httpx.Problem {
	t.Helper()
	var p httpx.Problem
	expect(t, r, status, &p)
	if r.Header.Get("Content-Type") != "application/problem+json" {
		t.Fatalf("content-type %q, want application/problem+json", r.Header.Get("Content-Type"))
	}
	if code != "" && p.Type != "/problems/"+code {
		t.Fatalf("problem type %q, want /problems/%s; detail: %s", p.Type, code, p.Detail)
	}
	return p
}

// loginPassword does only the password step, leaving c with a pending session.
func (c *client) loginPassword(t *testing.T, email, password string) gen.SessionInfo {
	t.Helper()
	var s gen.SessionInfo
	expect(t, c.post("/api/v1/auth/login", map[string]string{"email": email, "password": password}), 200, &s)
	return s
}

// login signs in fully: the password step, then the second factor.
func (c *client) login(t *testing.T, email, password string) gen.SessionInfo {
	t.Helper()
	c.loginPassword(t, email, password)
	c.completeMFA(t)
	return c.session(t)
}

// newTOTPSecret returns a random base32 secret (20 bytes), as an authenticator app would get.
func newTOTPSecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

// authenticator stands in for a user's phone: their secret and the last time step the harness
// used, so it never submits a code the server would reject as a replay.
type authenticator struct {
	secret   string
	lastStep int64
	recovery []string // from setup, if the harness did it
}

// enableMFA sets userID up with MFA (a random secret of their own), so their sign-ins ask for
// a code.
func (h *harness) enableMFA(t *testing.T, userID uuid.UUID) {
	t.Helper()
	secret := newTOTPSecret(t)
	sealed, err := identity.EncryptSecret(testdb.MFAKey, userID, secret)
	if err != nil {
		t.Fatal(err)
	}
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `INSERT INTO user_mfa (user_id, secret_ciphertext, enabled_at) VALUES ($1, $2, now())`, userID, sealed)
		return err
	})
	h.setAuthenticator(userID, secret)
}

func (h *harness) setAuthenticator(userID uuid.UUID, secret string) *authenticator {
	h.mfaMu.Lock()
	defer h.mfaMu.Unlock()
	a := &authenticator{secret: secret}
	h.mfa[userID] = a
	return a
}

func (h *harness) authenticatorFor(t *testing.T, userID uuid.UUID) *authenticator {
	t.Helper()
	h.mfaMu.Lock()
	defer h.mfaMu.Unlock()
	a, ok := h.mfa[userID]
	if !ok {
		t.Fatalf("no authenticator for user %s: set MFA up through the harness first", userID)
	}
	return a
}

// code returns a valid, unused code for userID at the harness clock. If every step the server
// would accept now is used up, it moves the clock on 30 seconds.
func (h *harness) code(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	a := h.authenticatorFor(t, userID)
	cur := h.clock.Now().Unix() / 30
	step := max(cur-1, a.lastStep+1)
	if step > cur+1 {
		h.clock.Advance(30 * time.Second)
		step = a.lastStep + 1
	}
	a.lastStep = step
	c, err := identity.TOTPCode(a.secret, time.Unix(step*30, 0))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// setupMFA sets up MFA from c's pending setup_required session and returns the confirm response.
func (c *client) setupMFA(t *testing.T) gen.MfaSetupComplete {
	t.Helper()
	var setup gen.MfaSetup
	expect(t, c.post("/api/v1/auth/mfa/setup", nil), http.StatusOK, &setup)
	userID := c.session(t).User.Id
	a := c.h.setAuthenticator(userID, setup.Secret)
	var done gen.MfaSetupComplete
	expect(t, c.post("/api/v1/auth/mfa/setup/confirm", map[string]string{"code": c.h.code(t, userID)}), http.StatusOK, &done)
	a.recovery = done.RecoveryCodes
	return done
}

// completeMFA turns c's pending session into a full one through the real endpoints: setup
// (as a new user's phone would) or a code from the user's authenticator.
func (c *client) completeMFA(t *testing.T) {
	t.Helper()
	s := c.session(t)
	switch s.MfaStatus {
	case gen.SetupRequired:
		c.setupMFA(t)
	case gen.VerificationRequired:
		expect(t, c.post("/api/v1/auth/mfa/verify", map[string]string{"code": c.h.code(t, s.User.Id)}), http.StatusOK, nil)
	}
}

// signedIn returns a client signed in as email (password testdb.Password).
func (h *harness) signedIn(t *testing.T, email string) *client {
	t.Helper()
	c := h.client()
	c.login(t, email, testdb.Password)
	return c
}

var linkToken = regexp.MustCompile(`/(?:invite|reset-password)/([A-Za-z0-9_-]+)`)

// tokenFromMail returns the token in the most recent email to addr.
func (h *harness) tokenFromMail(t *testing.T, addr string) string {
	t.Helper()
	m, ok := h.mail.Last(addr)
	if !ok {
		t.Fatalf("no email sent to %s", addr)
	}
	match := linkToken.FindStringSubmatch(m.Text)
	if match == nil {
		t.Fatalf("no link in email: %s", m.Text)
	}
	if !strings.HasPrefix(m.Text, "") || !strings.Contains(m.Text, appOrigin) {
		t.Fatalf("email link should use the app origin: %s", m.Text)
	}
	return match[1]
}

// superuser runs fn on a connection that bypasses RLS. Only for assertions on rows no tenant
// can read, such as pre-tenant audit events.
func (h *harness) superuser(t *testing.T, fn func(ctx context.Context, conn *pgx.Conn) error) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, h.env.SuperuserURL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if err := fn(ctx, conn); err != nil {
		t.Fatal(err)
	}
}

// countGlobalAudit counts audit events (including pre-tenant ones no tenant can read)
// whose details.email matches.
func (h *harness) countGlobalAudit(t *testing.T, action, email string) int {
	t.Helper()
	var n int
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		return conn.QueryRow(ctx,
			"SELECT count(*) FROM audit_events WHERE action = $1 AND details->>'email' = $2", action, email,
		).Scan(&n)
	})
	return n
}

// countTargetAudit counts audit events for an action and target in any (or no) organisation.
func (h *harness) countTargetAudit(t *testing.T, action string, target uuid.UUID) int {
	t.Helper()
	var n int
	h.superuser(t, func(ctx context.Context, conn *pgx.Conn) error {
		return conn.QueryRow(ctx,
			"SELECT count(*) FROM audit_events WHERE action = $1 AND target_id = $2", action, target,
		).Scan(&n)
	})
	return n
}
