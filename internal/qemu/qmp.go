package qemu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// QMPClient controls one running VM over its QMP socket. A command that ends
// with an I/O error or a cancelled context leaves the connection unusable.
type QMPClient struct {
	mu   sync.Mutex
	conn net.Conn
	dec  *json.Decoder
}

type qmpRequest struct {
	Execute   string         `json:"execute"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

type qmpMessage struct {
	Greeting json.RawMessage `json:"QMP"`
	Return   json.RawMessage `json:"return"`
	Error    *struct {
		Desc string `json:"desc"`
	} `json:"error"`
}

// DialQMP connects to a QMP socket and leaves its negotiation mode.
func DialQMP(ctx context.Context, sockPath string) (*QMPClient, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("connect to QEMU: %w", err)
	}
	c := &QMPClient{conn: conn, dec: json.NewDecoder(conn)}
	err = c.withContext(ctx, func() error {
		var m qmpMessage
		if err := c.dec.Decode(&m); err != nil {
			return fmt.Errorf("read QEMU greeting: %w", err)
		}
		if m.Greeting == nil {
			return errors.New("unexpected QEMU greeting")
		}
		return nil
	})
	if err == nil {
		err = c.run(ctx, "qmp_capabilities", nil, nil)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// withContext runs fn, which uses the connection, and interrupts it when ctx
// ends.
func (c *QMPClient) withContext(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if err := fn(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}

// run sends one command and waits for its reply, skipping events. Errors name
// the command but never its arguments, which may hold a password.
func (c *QMPClient) run(ctx context.Context, cmd string, args map[string]any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.withContext(ctx, func() error {
		if err := json.NewEncoder(c.conn).Encode(qmpRequest{Execute: cmd, Arguments: args}); err != nil {
			return fmt.Errorf("QEMU %s: %w", cmd, err)
		}
		for {
			var m qmpMessage
			if err := c.dec.Decode(&m); err != nil {
				return fmt.Errorf("QEMU %s: %w", cmd, err)
			}
			switch {
			case m.Error != nil:
				return fmt.Errorf("QEMU %s: %s", cmd, m.Error.Desc)
			case m.Return != nil:
				if out == nil {
					return nil
				}
				return json.Unmarshal(m.Return, out)
			}
		}
	})
}

// QueryStatus returns the state of the VM.
func (c *QMPClient) QueryStatus(ctx context.Context) (engine.State, error) {
	var r struct {
		Status string `json:"status"`
	}
	if err := c.run(ctx, "query-status", nil, &r); err != nil {
		return engine.StateUnknown, err
	}
	switch r.Status {
	case "running":
		return engine.StateRunning, nil
	case "paused", "suspended":
		return engine.StatePaused, nil
	case "prelaunch", "inmigrate":
		return engine.StateStarting, nil
	case "shutdown":
		return engine.StateStopped, nil
	}
	return engine.StateUnknown, nil
}

// SetVNCPassword sets the password of the VNC display.
func (c *QMPClient) SetVNCPassword(ctx context.Context, password string) error {
	return c.run(ctx, "set_password", map[string]any{"protocol": "vnc", "password": password}, nil)
}

// VNCAddr returns the loopback address of the VNC display.
func (c *QMPClient) VNCAddr(ctx context.Context) (string, error) {
	var r struct {
		Host    string `json:"host"`
		Service string `json:"service"`
	}
	if err := c.run(ctx, "query-vnc", nil, &r); err != nil {
		return "", err
	}
	if r.Host != "127.0.0.1" || r.Service == "" {
		return "", errors.New("QEMU has no local VNC display")
	}
	return net.JoinHostPort(r.Host, r.Service), nil
}

// SystemPowerdown presses the power button: the guest shuts down by itself.
func (c *QMPClient) SystemPowerdown(ctx context.Context) error {
	return c.run(ctx, "system_powerdown", nil, nil)
}

// SystemReset resets the VM at once.
func (c *QMPClient) SystemReset(ctx context.Context) error {
	return c.run(ctx, "system_reset", nil, nil)
}

// Quit ends the QEMU process at once.
func (c *QMPClient) Quit(ctx context.Context) error { return c.run(ctx, "quit", nil, nil) }

// EjectCDROM removes the disc from a drive, even when the guest locked it.
func (c *QMPClient) EjectCDROM(ctx context.Context, deviceID string) error {
	return c.run(ctx, "eject", map[string]any{"id": deviceID, "force": true}, nil)
}

// Close closes the connection; the VM keeps running.
func (c *QMPClient) Close() error { return c.conn.Close() }
