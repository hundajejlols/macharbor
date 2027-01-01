// Package devlink connects a panel with the service on a Linux device. Each
// side has a certificate of its own and remembers exactly the one of the other;
// a short-lived code makes them known to each other.
package devlink

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Print is the fingerprint of a certificate.
type Print [sha256.Size]byte

// PrintOf is the fingerprint of a certificate in DER form.
func PrintOf(der []byte) Print { return sha256.Sum256(der) }

func (p Print) String() string { return hex.EncodeToString(p[:]) }

// MarshalText and UnmarshalText keep a fingerprint as hex digits.
func (p Print) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

func (p *Print) UnmarshalText(b []byte) (err error) {
	*p, err = parsePrint(string(b))
	return err
}

func parsePrint(s string) (p Print, err error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(p) {
		return p, errors.New("not a fingerprint")
	}
	copy(p[:], b)
	return p, nil
}

const identityFile = "identity.pem"

// Identity returns the certificate in dir, and makes one on the first call. A
// damaged file is an error: a new identity would silently end the pairing.
func Identity(dir string) (tls.Certificate, error) {
	path := filepath.Join(dir, identityFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if data, err = newIdentity(); err == nil {
			if err = os.MkdirAll(dir, 0o700); err == nil {
				err = write(path, data)
			}
		}
	}
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("identity: %w", err)
	}
	c, err := tls.X509KeyPair(data, data)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("the file %s is damaged: %w", path, err)
	}
	return c, nil
}

func newIdentity() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	// The other side compares the whole certificate, so dates add nothing. They
	// would only break a device whose clock is wrong.
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "MacHarbor"},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&out, &pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return out.Bytes(), nil
}

// write replaces a file so that a power cut leaves the old or the new one. Root
// gives it to the owner of the folder, which is the account of the service.
func write(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = giveToOwner(f, dir)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func giveToOwner(f *os.File, dir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return f.Chown(int(st.Uid), int(st.Gid))
	}
	return nil
}
