// Package update checks for, verifies and installs new MacHarbor releases.
package update

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrBadSignature means a release's SHA256SUMS is not signed by the release key.
var ErrBadSignature = errors.New("update: release signature does not match")

// Verify checks that sig (the contents of SHA256SUMS.sig: a base64 Ed25519
// signature, surrounding whitespace allowed) signs exactly the bytes of sums
// with pub.
func Verify(sums, sig []byte, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("update: release key has %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	raw, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(sig)))
	if err != nil {
		return fmt.Errorf("%w: signature is not base64", ErrBadSignature)
	}
	if len(raw) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature has %d bytes, want %d", ErrBadSignature, len(raw), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, sums, raw) {
		return ErrBadSignature
	}
	return nil
}
