package update

import (
	"crypto/ed25519"
	"testing"
)

func TestReleaseKeyIsSet(t *testing.T) {
	if len(ReleaseKey) != ed25519.PublicKeySize {
		t.Fatalf("ReleaseKey has %d bytes, want %d", len(ReleaseKey), ed25519.PublicKeySize)
	}
	for _, b := range ReleaseKey {
		if b != 0 {
			return
		}
	}
	t.Fatal("ReleaseKey is all zeros; paste the key printed by `go run ./tools/release-sign keygen`")
}
