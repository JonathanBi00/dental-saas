package config

import (
	"strings"
	"testing"
)

func TestParseMFAKey(t *testing.T) {
	valid := "VLty/IynN6Ir1N27sL4rO4Ag2aH2g3zYFYlsGW4ES9I=" // 32 bytes
	if key, err := ParseMFAKey(valid); err != nil || len(key) != 32 {
		t.Fatalf("valid key: len %d, err %v", len(key), err)
	}

	for _, tc := range []struct{ name, value, want string }{
		{"missing", "", "not set"},
		{"not base64", "not*base64!", "not valid base64"},
		{"16 bytes", "AAAAAAAAAAAAAAAAAAAAAA==", "got 16"},
		{"33 bytes", strings.Repeat("A", 44), "got 33"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseMFAKey(tc.value)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// A missing key must be an error, not a default, for the commands that use it (serve, seed,
// org create); commands that don't, such as migrate, still load the configuration.
func TestMissingMFAKey(t *testing.T) {
	t.Setenv("MFA_ENCRYPTION_KEY", "")
	t.Chdir(t.TempDir()) // no .env to fill it in
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err = %v, want nil without the MFA key", err)
	}
	if _, err := cfg.MFAKey(); err == nil || !strings.Contains(err.Error(), "MFA_ENCRYPTION_KEY") {
		t.Fatalf("MFAKey() err = %v, want an MFA_ENCRYPTION_KEY error", err)
	}
}
