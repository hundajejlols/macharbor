// Command release-sign creates the release signing key, signs a release's
// SHA256SUMS and checks the signature against the key built into MacHarbor.
//
//	release-sign keygen | gh secret set MACHARBOR_SIGNING_KEY -R <repo>
//	MACHARBOR_SIGNING_KEY=... release-sign sign SHA256SUMS > SHA256SUMS.sig
//	release-sign verify SHA256SUMS SHA256SUMS.sig
//
// keygen writes the private key (base64 of the 32-byte Ed25519 seed) only to
// standard output, and refuses when that is a terminal, so the key goes
// straight into a pipe and never appears on screen. The public key goes to
// standard error as Go source for internal/update/releasekey.go.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/hundajejlols/macharbor/internal/update"
)

const keyEnv = "MACHARBOR_SIGNING_KEY"

func main() {
	isTerminal := func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(int(f.Fd()))
	}
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, isTerminal, update.ReleaseKey))
}

func usage(w io.Writer) int {
	fmt.Fprintln(w, "usage: release-sign keygen | sign <SHA256SUMS> | verify <SHA256SUMS> <SHA256SUMS.sig>")
	return 2
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer, isTerminal func(io.Writer) bool, pub ed25519.PublicKey) int {
	if len(args) == 0 {
		return usage(stderr)
	}
	switch {
	case args[0] == "keygen" && len(args) == 1:
		return keygen(stdout, stderr, isTerminal)
	case args[0] == "sign" && len(args) == 2:
		return sign(args[1], getenv, stdout, stderr)
	case args[0] == "verify" && len(args) == 3:
		return verify(args[1], args[2], stdout, stderr, pub)
	default:
		return usage(stderr)
	}
}

func keygen(stdout, stderr io.Writer, isTerminal func(io.Writer) bool) int {
	if isTerminal(stdout) {
		fmt.Fprintln(stderr, "error: refusing to print the private key to a terminal; pipe it into `gh secret set "+keyEnv+"`")
		return 2
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if _, err := fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintln(stderr, "Public key for internal/update/releasekey.go:")
	fmt.Fprintln(stderr)
	fmt.Fprint(stderr, goLiteral(pub))
	return 0
}

// goLiteral formats pub as the ReleaseKey declaration, eight bytes a line.
func goLiteral(pub ed25519.PublicKey) string {
	var b strings.Builder
	b.WriteString("var ReleaseKey = ed25519.PublicKey{\n")
	for i := 0; i < len(pub); i += 8 {
		b.WriteString("\t")
		for j, c := range pub[i:min(i+8, len(pub))] {
			if j > 0 {
				b.WriteString(" ")
			}
			fmt.Fprintf(&b, "0x%02x,", c)
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func sign(path string, getenv func(string) string, stdout, stderr io.Writer) int {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(getenv(keyEnv)))
	if err != nil || len(seed) != ed25519.SeedSize {
		fmt.Fprintln(stderr, "error: "+keyEnv+" is empty or not a valid key")
		return 1
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), data)
	if _, err := fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(sig)); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func verify(sumsPath, sigPath string, stdout, stderr io.Writer, pub ed25519.PublicKey) int {
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err := update.Verify(sums, sig, pub); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintln(stdout, "OK")
	return 0
}
