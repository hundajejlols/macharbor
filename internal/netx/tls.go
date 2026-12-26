package netx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
)

const (
	// Apple accepts at most 825 days between NotBefore and NotAfter;
	// NotBefore is backdated by an hour, so stay a day under.
	certValidity = 824 * 24 * time.Hour
	maxValidity  = 825 * 24 * time.Hour
	renewBefore  = 30 * 24 * time.Hour
)

// CertIPs filters interface addresses down to those worth putting in the
// certificate: private IPv4 (10/8, 172.16/12, 192.168/16). Loopback is added
// by CertHosts; link-local, IPv6, VPN and public addresses are dropped so the
// certificate stays stable.
func CertIPs(addrs []netip.Addr) []netip.Addr {
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if a.Is4() && a.IsPrivate() {
			out = append(out, a)
		}
	}
	return out
}

// LocalHostName returns the Bonjour (mDNS) local host name as reported by
// `scutil --get LocalHostName`, without the ".local" suffix.
func LocalHostName(ctx context.Context, r execx.Runner) (string, error) {
	out, err := r.Run(ctx, "scutil", "--get", "LocalHostName")
	if err != nil {
		return "", fmt.Errorf("scutil --get LocalHostName: %w", err)
	}
	name := strings.TrimSpace(string(out))
	if name == "" {
		return "", errors.New("scutil --get LocalHostName: empty")
	}
	return name, nil
}

// MDNSName returns the name the Mac answers to over mDNS: the Bonjour
// LocalHostName (from lookup) plus ".local". When lookup fails or returns an
// empty name it falls back to the first label of hostname plus ".local", so a
// DHCP/reverse-DNS domain (e.g. "Mac.lan.example") never yields
// "Mac.lan.example.local". It returns "" when no name is known.
func MDNSName(hostname string, lookup func() (string, error)) string {
	if lookup != nil {
		if n, err := lookup(); err == nil {
			if n = strings.TrimSuffix(strings.TrimSpace(n), ".local"); n != "" {
				return n + ".local"
			}
		}
	}
	first := firstLabel(hostname)
	if first == "" {
		return ""
	}
	return first + ".local"
}

func firstLabel(hostname string) string {
	label, _, _ := strings.Cut(strings.TrimSpace(hostname), ".")
	return label
}

// CertHosts lists the names and IPs the server certificate should cover:
// localhost, the mDNS name (see MDNSName), the raw hostname and its first
// label, 127.0.0.1, ::1 and the filtered interface IPs (see CertIPs).
func CertHosts(mdnsName, hostname string, ifaceIPs []netip.Addr) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	add("localhost")
	add(mdnsName)
	add(hostname)
	add(firstLabel(hostname))
	add("127.0.0.1")
	add("::1")
	for _, ip := range CertIPs(ifaceIPs) {
		add(ip.String())
	}
	return out
}

// LoadOrCreateCert returns the TLS certificate stored in dir (cert.pem and
// key.pem), generating a self-signed ECDSA P-256 one when it is missing,
// unparsable, close to expiry or does not cover all hosts.
func LoadOrCreateCert(dir string, hosts []string) (tls.Certificate, error) {
	c, reason := loadValid(dir, hosts, time.Now())
	if reason == "" {
		return c, nil
	}
	if _, err := os.Stat(filepath.Join(dir, "cert.pem")); errors.Is(err, os.ErrNotExist) {
		slog.Info("Created a certificate for this Mac")
	} else {
		slog.Info("Created a new certificate; the browser will warn once more", "reason", reason)
	}
	return createCert(dir, hosts, time.Now())
}

// NewCert replaces the certificate stored in dir.
func NewCert(dir string, hosts []string) (tls.Certificate, error) {
	return createCert(dir, hosts, time.Now())
}

func loadValid(dir string, hosts []string, now time.Time) (tls.Certificate, string) {
	c, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil || len(c.Certificate) == 0 {
		return tls.Certificate{}, "invalid or missing certificate"
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return tls.Certificate{}, "cannot parse certificate"
	}
	if now.Add(renewBefore).After(x.NotAfter) || now.Before(x.NotBefore) {
		return tls.Certificate{}, "certificate expires soon or is not yet valid"
	}
	// Earlier builds issued 825 days plus the backdated hour, which Apple
	// devices reject.
	if x.NotAfter.Sub(x.NotBefore) > maxValidity {
		return tls.Certificate{}, "certificate validity exceeds 825 days"
	}
	// Only DNS names decide; IP drift (DHCP, VPN) must not force re-trusting.
	for _, h := range hosts {
		if net.ParseIP(h) != nil {
			continue
		}
		if x.VerifyHostname(h) != nil {
			return tls.Certificate{}, "certificate does not cover the name " + h
		}
	}
	return c, ""
}

func createCert(dir string, hosts []string, now time.Time) (tls.Certificate, error) {
	return createCertFor(dir, hosts, now, certValidity)
}

func createCertFor(dir string, hosts []string, now time.Time, validity time.Duration) (tls.Certificate, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "MacHarbor", Organization: []string{"MacHarbor"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writeAtomic(filepath.Join(dir, "key.pem"), keyPEM); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeAtomic(filepath.Join(dir, "cert.pem"), certPEM); err != nil {
		return tls.Certificate{}, err
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("netx: %w", err)
	}
	return c, nil
}

// writeAtomic writes data to path with mode 0600 via a temp file and rename.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
