package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func notTerminal(io.Writer) bool { return false }

func noEnv(string) string { return "" }

type result struct {
	code           int
	stdout, stderr string
}

func call(args []string, getenv func(string) string, isTerm func(io.Writer) bool, pub ed25519.PublicKey) result {
	var out, errw bytes.Buffer
	code := run(args, getenv, &out, &errw, isTerm, pub)
	return result{code, out.String(), errw.String()}
}

// newSecret runs the keygen command and returns the secret (base64 seed) and
// the matching public key.
func newSecret(t *testing.T) (string, ed25519.PublicKey) {
	t.Helper()
	r := call([]string{"keygen"}, noEnv, notTerminal, nil)
	if r.code != 0 {
		t.Fatalf("keygen exit %d: %s", r.code, r.stderr)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.stdout))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("keygen stdout is not a base64 seed: %q", r.stdout)
	}
	return r.stdout, ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
}

func writeSums(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(p, []byte("abc123  macharbor-darwin-arm64\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func envWith(secret string) func(string) string {
	return func(k string) string {
		if k == "MACHARBOR_SIGNING_KEY" {
			return secret
		}
		return ""
	}
}

func TestKeygenWritesSeedToStdoutOnly(t *testing.T) {
	r := call([]string{"keygen"}, noEnv, notTerminal, nil)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.stdout))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("stdout = %q, want a base64 32-byte seed", r.stdout)
	}
	if !strings.Contains(r.stderr, "ed25519.PublicKey{") {
		t.Errorf("stderr lacks the public key literal: %q", r.stderr)
	}
	if strings.Contains(r.stderr, strings.TrimSpace(r.stdout)) {
		t.Error("stderr contains the private key")
	}
}

func TestKeygenRefusesTerminal(t *testing.T) {
	r := call([]string{"keygen"}, noEnv, func(io.Writer) bool { return true }, nil)
	if r.code != 2 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q; want 2 and nothing", r.code, r.stdout)
	}
}

func TestSignAndVerifyRoundTrip(t *testing.T) {
	secret, pub := newSecret(t)
	sums := writeSums(t)
	s := call([]string{"sign", sums}, envWith(secret), notTerminal, nil)
	if s.code != 0 {
		t.Fatalf("sign exit %d: %s", s.code, s.stderr)
	}
	if !strings.HasSuffix(s.stdout, "\n") || strings.Count(s.stdout, "\n") != 1 {
		t.Errorf("signature output = %q, want one line", s.stdout)
	}
	sig := filepath.Join(filepath.Dir(sums), "SHA256SUMS.sig")
	if err := os.WriteFile(sig, []byte(s.stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	v := call([]string{"verify", sums, sig}, noEnv, notTerminal, pub)
	if v.code != 0 || v.stdout != "OK\n" {
		t.Fatalf("verify exit %d, stdout %q, stderr %q", v.code, v.stdout, v.stderr)
	}
}

func TestSignWithoutKeyFails(t *testing.T) {
	sums := writeSums(t)
	for _, secret := range []string{"", "bad", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		r := call([]string{"sign", sums}, envWith(secret), notTerminal, nil)
		if r.code != 1 || r.stdout != "" {
			t.Errorf("secret %q: exit %d, stdout %q; want 1 and nothing", secret, r.code, r.stdout)
		}
		if secret != "" && strings.Contains(r.stderr, secret) {
			t.Errorf("stderr echoes the secret: %q", r.stderr)
		}
	}
}

func TestVerifyCommandRejectsOtherKey(t *testing.T) {
	secret, _ := newSecret(t)
	_, other := newSecret(t)
	sums := writeSums(t)
	s := call([]string{"sign", sums}, envWith(secret), notTerminal, nil)
	sig := sums + ".sig"
	if err := os.WriteFile(sig, []byte(s.stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := call([]string{"verify", sums, sig}, noEnv, notTerminal, other); r.code != 1 {
		t.Fatalf("verify with another key: exit %d, want 1", r.code)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"sign"}, {"verify", "a"}, {"keygen", "x"}} {
		if r := call(args, noEnv, notTerminal, nil); r.code != 2 {
			t.Errorf("%q: exit %d, want 2", args, r.code)
		}
	}
}
