package netx

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
)

var testHosts = []string{"localhost", "mac.local", "127.0.0.1", "::1", "192.168.1.20"}

func leaf(t *testing.T, c tls.Certificate) *x509.Certificate {
	t.Helper()
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestCertReusedOnSecondCall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	a, err := LoadOrCreateCert(dir, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateCert(dir, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Certificate[0]) != string(b.Certificate[0]) {
		t.Fatal("certificate regenerated")
	}
}

func TestCertHasLocalSANs(t *testing.T) {
	c, err := LoadOrCreateCert(t.TempDir(), testHosts)
	if err != nil {
		t.Fatal(err)
	}
	x := leaf(t, c)
	if !contains(x.DNSNames, "localhost") || !contains(x.DNSNames, "mac.local") {
		t.Fatal(x.DNSNames)
	}
	var has4, has6, hasLAN bool
	for _, ip := range x.IPAddresses {
		has4 = has4 || ip.Equal(net.ParseIP("127.0.0.1"))
		has6 = has6 || ip.Equal(net.ParseIP("::1"))
		hasLAN = hasLAN || ip.Equal(net.ParseIP("192.168.1.20"))
	}
	if !has4 || !has6 || !hasLAN {
		t.Fatal(x.IPAddresses)
	}
}

func TestCertProperties(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadOrCreateCert(dir, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	x := leaf(t, c)
	if pk, ok := x.PublicKey.(*ecdsa.PublicKey); !ok || pk.Curve != elliptic.P256() {
		t.Fatal("not ECDSA P-256")
	}
	if x.IsCA || !x.BasicConstraintsValid {
		t.Fatal("CA flag")
	}
	if x.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Fatal(x.KeyUsage)
	}
	if len(x.ExtKeyUsage) != 1 || x.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Fatal(x.ExtKeyUsage)
	}
	if x.SerialNumber.BitLen() < 100 {
		t.Fatal("serial too small", x.SerialNumber)
	}
	if d := time.Until(x.NotAfter); d < 820*24*time.Hour || d > 826*24*time.Hour {
		t.Fatal(d)
	}
	if span := x.NotAfter.Sub(x.NotBefore); span > maxValidity {
		t.Fatalf("validity %v exceeds Apple's 825-day limit", span)
	}
	if time.Now().Before(x.NotBefore) {
		t.Fatal("NotBefore in future")
	}
	for _, f := range []string{"cert.pem", "key.pem"} {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatal(f, err, fi)
		}
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatal(fi.Mode())
	}
}

func TestCertRegeneratedWhenHostsNotCovered(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreateCert(dir, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateCert(dir, []string{"localhost", "new.local", "10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Certificate[0]) == string(b.Certificate[0]) {
		t.Fatal("not regenerated")
	}
	x := leaf(t, b)
	if !contains(x.DNSNames, "new.local") {
		t.Fatal(x.DNSNames)
	}
}

func TestCertRegeneratedWhenExpiringOrCorrupt(t *testing.T) {
	dir := t.TempDir()
	a, _ := LoadOrCreateCert(dir, testHosts)
	// corrupt cert
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateCert(dir, testHosts)
	if err != nil || string(a.Certificate[0]) == string(b.Certificate[0]) {
		t.Fatal("corrupt cert not regenerated", err)
	}
	// near-expiry cert
	c, err := createCert(dir, testHosts, time.Now().Add(-800*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	d, err := LoadOrCreateCert(dir, testHosts)
	if err != nil || string(c.Certificate[0]) == string(d.Certificate[0]) {
		t.Fatal("expiring cert not regenerated", err)
	}
}

func TestCertRegeneratedWhenValidityTooLong(t *testing.T) {
	dir := t.TempDir()
	old, err := createCertFor(dir, testHosts, time.Now(), 825*24*time.Hour) // + backdated hour
	if err != nil {
		t.Fatal(err)
	}
	c, err := LoadOrCreateCert(dir, testHosts)
	if err != nil || string(old.Certificate[0]) == string(c.Certificate[0]) {
		t.Fatal("over-long certificate not regenerated", err)
	}
	again, _ := LoadOrCreateCert(dir, testHosts)
	if string(again.Certificate[0]) != string(c.Certificate[0]) {
		t.Fatal("new certificate not reused")
	}
}

func TestCertUsableForTLS(t *testing.T) {
	c, err := LoadOrCreateCert(t.TempDir(), testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if c.PrivateKey == nil {
		t.Fatal("no key")
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf(t, c))
	if _, err := leaf(t, c).Verify(x509.VerifyOptions{Roots: pool, DNSName: "localhost"}); err != nil {
		t.Fatal(err)
	}
}

func TestCertHostsDedupAndLocalSuffix(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("fe80::1")}
	got := CertHosts("mac.local", "mac", ips)
	for _, w := range []string{"localhost", "mac", "mac.local", "127.0.0.1", "::1", "192.168.1.20"} {
		if !contains(got, w) {
			t.Errorf("missing %q in %v", w, got)
		}
	}
	got = CertHosts("mac.local", "mac.local", nil)
	if contains(got, "mac.local.local") || !contains(got, "mac.local") {
		t.Fatal(got)
	}
}

func TestMDNSNameFromLocalHostName(t *testing.T) {
	lookup := func() (string, error) { return "Mac", nil }
	name := MDNSName("Mac.lan.example", lookup)
	if name != "Mac.local" {
		t.Fatalf("MDNSName = %q", name)
	}
	got := CertHosts(name, "Mac.lan.example", nil)
	for _, w := range []string{"localhost", "Mac.local", "Mac.lan.example", "Mac"} {
		if !contains(got, w) {
			t.Errorf("missing %q in %v", w, got)
		}
	}
	if contains(got, "Mac.lan.example.local") {
		t.Errorf("unexpected Mac.lan.example.local in %v", got)
	}
}

func TestMDNSNameFallsBackToFirstLabel(t *testing.T) {
	fail := func() (string, error) { return "", errors.New("scutil: not found") }
	if got := MDNSName("Mac.lan.example", fail); got != "Mac.local" {
		t.Errorf("fallback = %q", got)
	}
	if got := MDNSName("mac.local", fail); got != "mac.local" {
		t.Errorf("fallback .local = %q", got)
	}
	empty := func() (string, error) { return "  \n", nil }
	if got := MDNSName("box.lan", empty); got != "box.local" {
		t.Errorf("empty LocalHostName = %q", got)
	}
	if got := MDNSName("", fail); got != "" {
		t.Errorf("no names = %q", got)
	}
}

func TestLocalHostNameRunsScutil(t *testing.T) {
	f := execx.NewFake()
	f.Set("scutil --get LocalHostName", []byte("Mac\n"), nil)
	got, err := LocalHostName(context.Background(), f)
	if err != nil || got != "Mac" {
		t.Fatalf("%q %v", got, err)
	}
	f.Set("scutil --get LocalHostName", nil, &execx.ExitError{Code: 1, Stderr: "LocalHostName: not set"})
	if _, err := LocalHostName(context.Background(), f); err == nil {
		t.Fatal("expected error")
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestCertIPsFilter(t *testing.T) {
	var in []netip.Addr
	for _, s := range []string{"fe80::1", "fd7a:115c:a1e0::1", "100.64.0.1", "8.8.8.8", "2001:4860::1", "192.168.1.5", "10.0.0.2", "172.20.1.1", "172.32.0.1", "169.254.1.1", "127.0.0.1"} {
		in = append(in, netip.MustParseAddr(s))
	}
	got := CertIPs(in)
	want := []string{"192.168.1.5", "10.0.0.2", "172.20.1.1"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, w := range want {
		if got[i].String() != w {
			t.Fatal(got)
		}
	}
}

func TestCertNotRegeneratedOnIPDrift(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreateCert(dir, []string{"localhost", "mac.local", "127.0.0.1", "192.168.1.20"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateCert(dir, []string{"localhost", "mac.local", "127.0.0.1", "10.9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Certificate[0]) != string(b.Certificate[0]) {
		t.Fatal("regenerated on IP drift")
	}
}

// The first start is not a problem, so its message must not sound like one.
func TestFirstCertificateIsNoError(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	dir := filepath.Join(t.TempDir(), "tls")
	if _, err := LoadOrCreateCert(dir, testHosts); err != nil {
		t.Fatal(err)
	}
	if s := buf.String(); !strings.Contains(s, "Created a certificate for this Mac") || strings.Contains(s, "missing") || strings.Contains(s, "invalid") {
		t.Fatal(s)
	}
	buf.Reset()
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateCert(dir, testHosts); err != nil {
		t.Fatal(err)
	}
	if s := buf.String(); !strings.Contains(s, "warn once more") || !strings.Contains(s, "reason=") {
		t.Fatal(s)
	}
}
