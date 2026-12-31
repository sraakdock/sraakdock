package secure

import (
	"testing"
	"time"
)

func TestOTP(t *testing.T) {
	// RFC 6238 test secret "12345678901234567890" at T=59.
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	step, ok := VerifyOTP(secret, "287082", 0, time.Unix(59, 0))
	if !ok || step != 1 {
		t.Fatal("valid code refused")
	}
	if _, ok := VerifyOTP(secret, "287082", step, time.Unix(59, 0)); ok {
		t.Fatal("code accepted twice")
	}
}

func TestBox(t *testing.T) {
	a, _ := NewBox([]byte("one"))
	b, _ := NewBox([]byte("two"))
	sealed := a.Seal("hunter2")
	if got, err := a.Open(sealed); err != nil || got != "hunter2" {
		t.Fatal(got, err)
	}
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
}
