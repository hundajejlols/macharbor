package update

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"os"
	"strings"
	"testing"
)

// The installer for Linux checks releases on its own, before MacHarbor's own
// check exists on the device. Both must trust the same key.
func TestLinuxInstallerHasTheReleaseKey(t *testing.T) {
	script, err := os.ReadFile("../../deploy/linux/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(script), "-----BEGIN PUBLIC KEY-----")
	if start < 0 {
		t.Fatal("no public key in install.sh")
	}
	block, _ := pem.Decode(script[start:])
	if block == nil {
		t.Fatal("the key in install.sh cannot be read")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !ReleaseKey.Equal(key.(ed25519.PublicKey)) {
		t.Error("install.sh trusts another key than MacHarbor")
	}
}
