package identity

import (
	"bytes"
	"regexp"
	"testing"

	"github.com/google/uuid"
)

var testKey = []byte("test-mfa-key-0123456789abcdefghi")

func TestSecretBoxRoundTrip(t *testing.T) {
	box, err := newSecretBox(testKey)
	if err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	secret := []byte("JBSWY3DPEHPK3PXP")

	sealed := box.seal(user, secret)
	if bytes.Contains(sealed, secret) {
		t.Fatal("sealed value contains the plain secret")
	}
	if again := box.seal(user, secret); bytes.Equal(again, sealed) {
		t.Error("sealing twice gave the same bytes: the nonce isn't random")
	}

	got, err := box.open(user, sealed)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("open = %q, %v; want %q", got, err, secret)
	}
}

func TestSecretBoxRejectsAnotherUserOrKey(t *testing.T) {
	box, _ := newSecretBox(testKey)
	sealed := box.seal(uuid.New(), []byte("JBSWY3DPEHPK3PXP"))

	if _, err := box.open(uuid.New(), sealed); err == nil {
		t.Error("ciphertext opened for a different user ID")
	}

	other, _ := newSecretBox([]byte("another-key-0123456789abcdefghij"))
	if _, err := other.open(uuid.New(), sealed); err == nil {
		t.Error("ciphertext opened with a different key")
	}
	if _, err := box.open(uuid.New(), []byte("short")); err == nil {
		t.Error("truncated ciphertext opened")
	}
}

func TestNewSecretBoxNeeds32ByteKey(t *testing.T) {
	if _, err := newSecretBox([]byte("too short")); err == nil {
		t.Error("accepted a 9-byte key")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := newRecoveryCodes()
	if len(codes) != 10 {
		t.Fatalf("got %d codes, want 10", len(codes))
	}
	format := regexp.MustCompile(`^[a-hj-km-np-z2-9]{5}-[a-hj-km-np-z2-9]{5}$`)
	seen := map[string]bool{}
	for _, c := range codes {
		if !format.MatchString(c) {
			t.Errorf("code %q isn't xxxxx-xxxxx from the unambiguous alphabet", c)
		}
		if seen[c] {
			t.Errorf("duplicate code %q", c)
		}
		seen[c] = true
		if !looksLikeRecoveryCode(c) {
			t.Errorf("%q not recognised as a recovery code", c)
		}
	}
	if looksLikeRecoveryCode("123456") {
		t.Error("a 6-digit authenticator code was taken for a recovery code")
	}
}

func TestRecoveryCodeHashIgnoresCaseHyphensAndSpaces(t *testing.T) {
	want := hashRecoveryCode("abcde-fghjk")
	for _, variant := range []string{"ABCDE-FGHJK", "abcdefghjk", " abcde fghjk ", "AbCdE-fGhJk"} {
		if !bytes.Equal(hashRecoveryCode(variant), want) {
			t.Errorf("hash(%q) differs from hash(%q)", variant, "abcde-fghjk")
		}
	}
	if bytes.Equal(hashRecoveryCode("abcde-fghjm"), want) {
		t.Error("different codes hashed the same")
	}
}
