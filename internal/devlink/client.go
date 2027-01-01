package devlink

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Port is where the service on a device listens.
const Port = 8444

// ErrOtherDevice says that another device answers than the paired one.
var ErrOtherDevice = errors.New("this is not the paired device")

// ErrNoAnswer says that no service for MacHarbor answers at an address.
var ErrNoAnswer = errors.New("no answer from the device")

const (
	dialTimeout = 10 * time.Second
	pairTimeout = 20 * time.Second
)

// Address turns what the user typed, a name or an IP address with or without a
// port, into host:port.
func Address(text string) (string, error) {
	text = strings.TrimSpace(text)
	host, port := text, strconv.Itoa(Port)
	if ip, err := netip.ParseAddr(strings.Trim(text, "[]")); err == nil && ip.Zone() == "" {
		host = ip.String()
	} else if h, p, err := net.SplitHostPort(text); err == nil {
		host, port = h, p
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || !validHost(host) {
		return "", errors.New("not an address")
	}
	return net.JoinHostPort(host, port), nil
}

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" // a zone has no meaning outside this Mac
	}
	other := func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
	}
	return host != "" && len(host) <= 253 && !strings.ContainsFunc(host, other)
}

func client(panel tls.Certificate, check func(Print) error) *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{ // no proxy: the device is on this network
			DialContext:         (&net.Dialer{Timeout: dialTimeout, KeepAlive: 15 * time.Second}).DialContext,
			TLSHandshakeTimeout: dialTimeout,
			IdleConnTimeout:     90 * time.Second,
			TLSClientConfig: &tls.Config{
				MinVersion:   tls.VersionTLS13,
				Certificates: []tls.Certificate{panel},
				NextProtos:   []string{"http/1.1"},
				// No authority signs these certificates; check compares the
				// certificate itself.
				InsecureSkipVerify: true,
				VerifyConnection:   func(cs tls.ConnectionState) error { return check(peerOf(&cs)) },
			},
		},
	}
}

// Client talks to the device with exactly this certificate.
func Client(panel tls.Certificate, device Print) *http.Client {
	return client(panel, func(p Print) error {
		if p != device {
			return ErrOtherDevice
		}
		return nil
	})
}

// Pair makes the panel and the device at addr known to each other. It returns
// the certificate of the device, or ErrCode or ErrNoAnswer.
func Pair(ctx context.Context, addr string, panel tls.Certificate, code string) (Print, error) {
	secret, err := ParseCode(code)
	if err != nil {
		return Print{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, pairTimeout)
	defer cancel()

	// The proof needs the certificate of the device. Both requests must see the
	// same one, and the first is refused.
	own := PrintOf(panel.Certificate[0])
	device, err := look(ctx, addr, panel)
	if err != nil {
		return Print{}, err
	}
	body, err := json.Marshal(proofBody{Proof: Proof(secret, FromPanel, own, device)})
	if err != nil {
		return Print{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+addr+PairPath, bytes.NewReader(body))
	if err != nil {
		return Print{}, err
	}
	c := Client(panel, device)
	defer c.CloseIdleConnections()
	resp, err := c.Do(req)
	if err != nil {
		var op *net.OpError
		if ctx.Err() != nil || errors.As(err, &op) && op.Op == "dial" {
			return Print{}, fmt.Errorf("%w: %w", ErrNoAnswer, err)
		}
		return Print{}, fmt.Errorf("%w: %w", ErrCode, err) // the device ends the connection when no code is open
	}
	defer resp.Body.Close()
	var answer proofBody
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&answer) != nil ||
		!hmac.Equal(answer.Proof, Proof(secret, FromDevice, own, device)) {
		return Print{}, ErrCode
	}
	return device, nil
}

// look reads the certificate of the device at addr.
func look(ctx context.Context, addr string, panel tls.Certificate) (Print, error) {
	var seen Print
	conf := client(panel, func(p Print) error { seen = p; return nil }).Transport.(*http.Transport).TLSClientConfig
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: dialTimeout}, Config: conf}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return Print{}, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	conn.Close()
	return seen, nil
}
