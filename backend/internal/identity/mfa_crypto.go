package identity

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

// ------------------------------------------------------------ TOTP secret encryption

// secretBox encrypts TOTP secrets at rest with AES-256-GCM (add-mfa design D3).
// The user ID is the additional data, so a ciphertext copied onto another user's row
// fails to decrypt instead of giving that user someone else's secret.
type secretBox struct{ aead cipher.AEAD }

func newSecretBox(key []byte) (secretBox, error) {
	if len(key) != 32 {
		return secretBox{}, fmt.Errorf("MFA encryption key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return secretBox{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return secretBox{}, err
	}
	return secretBox{aead: aead}, nil
}

// seal returns nonce || ciphertext.
func (b secretBox) seal(userID uuid.UUID, secret []byte) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b.aead.Seal(nonce, nonce, secret, userID[:])
}

var errSecretUnreadable = errors.New("MFA secret can't be decrypted (wrong key or wrong user)")

func (b secretBox) open(userID uuid.UUID, sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errSecretUnreadable
	}
	secret, err := b.aead.Open(nil, sealed[:n], sealed[n:], userID[:])
	if err != nil {
		return nil, errSecretUnreadable
	}
	return secret, nil
}

// ------------------------------------------------------------------- recovery codes

const (
	recoveryCodeCount = 10
	// No 0/o, 1/l/i: easy to read back from paper. 31 symbols × 10 ≈ 49.5 bits per code.
	recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	recoveryCodeLen  = 10
)

// newRecoveryCodes returns recoveryCodeCount distinct codes formatted as "xxxxx-xxxxx".
func newRecoveryCodes() []string {
	seen := make(map[string]bool, recoveryCodeCount)
	codes := make([]string, 0, recoveryCodeCount)
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for len(codes) < recoveryCodeCount {
		var sb strings.Builder
		for i := range recoveryCodeLen {
			if i == recoveryCodeLen/2 {
				sb.WriteByte('-')
			}
			n, err := rand.Int(rand.Reader, max)
			if err != nil {
				panic(err)
			}
			sb.WriteByte(recoveryAlphabet[n.Int64()])
		}
		if c := sb.String(); !seen[c] {
			seen[c] = true
			codes = append(codes, c)
		}
	}
	return codes
}

// normaliseRecoveryCode lowercases and drops hyphens and spaces, so "ABCDE-FGHJK",
// "abcde fghjk" and "abcdefghjk" are the same code.
func normaliseRecoveryCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(code)))
}

// looksLikeRecoveryCode tells a recovery code from a 6-digit authenticator code.
func looksLikeRecoveryCode(code string) bool {
	return len(normaliseRecoveryCode(code)) == recoveryCodeLen
}

// hashRecoveryCode is SHA-256 of the normalised code. A fast hash is enough: the codes are
// random (~50 bits), unlike passwords (design D3).
func hashRecoveryCode(code string) []byte {
	h := sha256.Sum256([]byte(normaliseRecoveryCode(code)))
	return h[:]
}

// EncryptSecret seals a TOTP secret for userID with key, as stored in user_mfa. For the seed,
// which enrols demo users outside the API.
func EncryptSecret(key []byte, userID uuid.UUID, secret string) ([]byte, error) {
	b, err := newSecretBox(key)
	if err != nil {
		return nil, err
	}
	return b.seal(userID, []byte(secret)), nil
}
