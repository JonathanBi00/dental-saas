package seed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"dentalsaas/internal/identity"
	"dentalsaas/internal/platform/db"
	"dentalsaas/internal/store"
)

// DemoTOTPSecret is the authenticator secret of every demo user (add-mfa design D6). It is
// public, which is safe only because it's tied to the fixed demo user IDs and the seed and
// `dentalctl mfa code` refuse to run unless APP_ORIGIN is a localhost origin.
const DemoTOTPSecret = "DEMOTOTPSECRETDEMOTOTPSECRET2345"

// ErrNotLocal is returned when APP_ORIGIN is not a localhost origin.
var ErrNotLocal = errors.New("refusing to run: APP_ORIGIN is not a localhost origin (demo data and demo MFA codes are for local development only)")

// CheckLocal returns ErrNotLocal unless appOrigin is http(s)://localhost, 127.0.0.1, [::1] or
// a *.localhost name.
func CheckLocal(appOrigin string) error {
	u, err := url.Parse(appOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ErrNotLocal
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return ErrNotLocal
}

// DemoCode returns the current authenticator code for a seeded demo user. It refuses any
// email that isn't one of the seed's demo users, so it can't produce codes for real accounts.
func DemoCode(appOrigin, email string, now time.Time) (string, error) {
	if err := CheckLocal(appOrigin); err != nil {
		return "", err
	}
	if demoUserID(email) == uuid.Nil {
		return "", fmt.Errorf("%s is not a seeded demo user; `mfa code` only works for: %s", email, demoEmails())
	}
	return identity.TOTPCode(DemoTOTPSecret, now)
}

func demoUserID(email string) uuid.UUID {
	email = strings.ToLower(strings.TrimSpace(email))
	for _, u := range users {
		if u.email == email {
			return u.id
		}
	}
	return uuid.Nil
}

func demoEmails() string {
	var out []string
	for _, u := range users {
		out = append(out, u.email)
	}
	return strings.Join(out, ", ")
}

// enrolMFA gives a demo user MFA with DemoTOTPSecret, unless they already have MFA set up
// (left unchanged, like everything else the seed finds). tx must already be set to the user.
func enrolMFA(ctx context.Context, tx *db.Tx, key []byte, u demoUser, out io.Writer) error {
	m, err := tx.GetUserMFA(ctx, u.id)
	if err == nil && m.EnabledAt != nil {
		return nil
	}
	if err != nil && !db.IsNoRows(err) {
		return err
	}
	sealed, err := identity.EncryptSecret(key, u.id, DemoTOTPSecret)
	if err != nil {
		return err
	}
	if err := tx.StartUserMFASetup(ctx, store.StartUserMFASetupParams{UserID: u.id, SecretCiphertext: sealed}); err != nil {
		return err
	}
	now := time.Now()
	if _, err := tx.EnableUserMFA(ctx, store.EnableUserMFAParams{UserID: u.id, EnabledAt: &now}); err != nil {
		return err
	}
	fmt.Fprintf(out, "enrolled MFA          %s\n", u.email)
	return nil
}
