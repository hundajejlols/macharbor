package main

import (
	"bytes"
	"io"
	"log"
)

// serverLog is the error log of the HTTP server. A browser that does not trust
// the certificate yet ends each handshake with an error, and in a terminal that
// looks as if MacHarbor were broken.
func serverLog(w io.Writer) *log.Logger { return log.New(noHandshakes{w}, "", log.LstdFlags) }

type noHandshakes struct{ w io.Writer }

func (n noHandshakes) Write(line []byte) (int, error) {
	if bytes.Contains(line, []byte("TLS handshake error")) {
		return len(line), nil
	}
	return n.w.Write(line)
}
