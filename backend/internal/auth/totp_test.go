package auth

import (
	"testing"
	"time"
)

func TestTOTPMatchesAndRejectsReplay(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	step := now.Unix() / totpPeriod
	code := GenerateTOTP(secret, step)
	matched, ok := TOTPMatch(secret, code, now, step-1)
	if !ok || matched != step {
		t.Fatalf("expected step %d to match, got %d/%v", step, matched, ok)
	}
	if _, ok := TOTPMatch(secret, code, now, step); ok {
		t.Fatal("accepted a previously used TOTP step")
	}
}
