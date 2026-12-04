package auth

import "testing"

func TestDecryptPythonFernetToken(t *testing.T) {
	const key = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
	const token = "gAAAAABrEnwT0WCzZ5DhYcuXenUnMfel4F3BWjRNns6LCdGgkTvbc-6oGndRJfJOSCG2wsqHadPTBHq_21V3DH6iciRevSqtfw=="
	value, err := FernetDecrypt(key, token)
	if err != nil {
		t.Fatal(err)
	}
	if value != "secret-seed" {
		t.Fatalf("got %q, want secret-seed", value)
	}
}

func TestFernetRoundTrip(t *testing.T) {
	const key = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
	sealed, err := FernetEncrypt(key, "a TOTP seed")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := FernetDecrypt(key, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if opened != "a TOTP seed" {
		t.Fatalf("got %q", opened)
	}
}
