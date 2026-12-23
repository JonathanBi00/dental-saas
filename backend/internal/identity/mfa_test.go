package identity

import (
	"testing"
	"time"
)

// design D2: a code is accepted for the current 30-second step and one either side, and the
// matched step is reported for the replay check.
func TestMatchTOTPSkew(t *testing.T) {
	const secret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	now := time.Unix(1_800_000_015, 0)
	cur := totpStep(now)
	for offset := int64(-2); offset <= 2; offset++ {
		code, err := TOTPCode(secret, time.Unix((cur+offset)*totpPeriod, 0))
		if err != nil {
			t.Fatal(err)
		}
		step, ok := matchTOTP(secret, code, now)
		if want := offset >= -1 && offset <= 1; ok != want {
			t.Errorf("offset %d: accepted = %v, want %v", offset, ok, want)
		}
		if ok && step != cur+offset {
			t.Errorf("offset %d: step = %d, want %d", offset, step, cur+offset)
		}
	}
	if _, ok := matchTOTP(secret, "12345", now); ok {
		t.Error("accepted a 5-digit code")
	}
	code, _ := TOTPCode(secret, now)
	if _, ok := matchTOTP(secret, " "+code[:3]+" "+code[3:]+" ", now); !ok {
		t.Error("rejected a correct code typed with spaces")
	}
}
