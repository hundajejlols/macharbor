package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"
)

var testSums = []byte("abc123  macharbor-darwin-arm64\n")

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func sign(priv ed25519.PrivateKey, sums []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums))
}

func TestVerifyAcceptsValidSignature(t *testing.T) {
	pub, priv := newKey(t)
	if err := Verify(testSums, []byte(sign(priv, testSums)+"\n"), pub); err != nil {
		t.Fatalf("Verify = %v, want nil", err)
	}
}

func TestVerifyToleratesWhitespace(t *testing.T) {
	pub, priv := newKey(t)
	s := sign(priv, testSums)
	for _, sig := range []string{s + "\r\n", "  " + s + "  ", s, "\t" + s + "\n\n"} {
		if err := Verify(testSums, []byte(sig), pub); err != nil {
			t.Errorf("Verify(%q) = %v, want nil", sig, err)
		}
	}
}

func TestVerifyRejectsChangedSums(t *testing.T) {
	pub, priv := newKey(t)
	sig := []byte(sign(priv, testSums))
	changed := append([]byte(nil), testSums...)
	changed[0] = 'x'
	if err := Verify(changed, sig, pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("Verify = %v, want ErrBadSignature", err)
	}
}

func TestVerifyRejectsOtherKey(t *testing.T) {
	_, priv := newKey(t)
	other, _ := newKey(t)
	if err := Verify(testSums, []byte(sign(priv, testSums)), other); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("Verify = %v, want ErrBadSignature", err)
	}
}

func TestVerifyRejectsMalformedSignature(t *testing.T) {
	pub, _ := newKey(t)
	short := base64.StdEncoding.EncodeToString(make([]byte, 63))
	for _, sig := range []string{"not base64!", "", short} {
		if err := Verify(testSums, []byte(sig), pub); !errors.Is(err, ErrBadSignature) {
			t.Errorf("Verify(%q) = %v, want ErrBadSignature", sig, err)
		}
	}
}

func TestVerifyRejectsBadKeyLength(t *testing.T) {
	pub, priv := newKey(t)
	if err := Verify(testSums, []byte(sign(priv, testSums)), pub[:31]); err == nil {
		t.Fatal("Verify with a 31-byte key = nil, want an error")
	}
}

func TestVerifyRejectsZeroKey(t *testing.T) {
	_, priv := newKey(t)
	zero := make(ed25519.PublicKey, ed25519.PublicKeySize)
	if err := Verify(testSums, []byte(sign(priv, testSums)), zero); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("Verify = %v, want ErrBadSignature", err)
	}
}
