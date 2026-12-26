package main

import (
	"bytes"
	"testing"
)

func TestServerLogLeavesOutHandshakes(t *testing.T) {
	var buf bytes.Buffer
	l := serverLog(&buf)
	l.Print("http: TLS handshake error from [::1]:49406: remote error: tls: unknown certificate")
	l.Print("http: Accept error: too many open files")
	if got := buf.String(); !bytes.Contains(buf.Bytes(), []byte("too many open files")) || bytes.Contains(buf.Bytes(), []byte("handshake")) {
		t.Fatal(got)
	}
}
