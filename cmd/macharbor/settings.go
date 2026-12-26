package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
)

// readAgent and removeAgent are replaced in tests, which must not touch launchd.
var (
	readAgent = func(args []string) (autostart.State, error) {
		a, err := launchAgent(args)
		if err != nil {
			return autostart.Off, err
		}
		return a.State()
	}
	removeAgent = func(args []string) error {
		a, err := launchAgent(args)
		if err != nil {
			return err
		}
		return a.Remove()
	}
)

// loginStart is the start of this copy of MacHarbor at login, with the flags
// that it has now.
type loginStart struct{ args []string }

func (l loginStart) State() (autostart.State, error) { return readAgent(l.args) }
func (l loginStart) Off() error                      { return removeAgent(l.args) }

func (l loginStart) On() error {
	switch st, err := readAgent(l.args); {
	case err != nil:
		return err
	case st == autostart.OtherCopy:
		return autostart.ErrOtherCopy
	case st == autostart.On:
		return nil
	}
	return writeAgent(l.args)
}

func newPanelSettings(path string, args []string, managed, consoleIdleFlag bool) *api.PanelSettings {
	p := &api.PanelSettings{
		Load:            func() (config.Settings, error) { return config.LoadSettings(path) },
		Update:          func(change func(*config.Settings)) error { return config.UpdateSettings(path, change) },
		ConsoleIdleFlag: consoleIdleFlag,
		Autostart:       loginStart{args},
	}
	if managed {
		if a, err := launchAgent(args); err == nil {
			p.LogPath = a.LogPath()
		}
	}
	return p
}

// panelHost is "" for all addresses of this Mac; tests stay on 127.0.0.1.
var panelHost = ""

func portAddr(port int) string { return net.JoinHostPort(panelHost, strconv.Itoa(port)) }

// listen opens addr. When it cannot be used, it opens fallback, if there is
// one: without the panel nobody could choose another port.
func listen(addr, fallback string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil || fallback == "" || fallback == addr {
		return ln, err
	}
	slog.Warn("the port from the settings cannot be used", "err", err, "instead", fallback)
	return net.Listen("tcp", fallback)
}

// checkPort says why the panel cannot move to port.
func checkPort(port int) error {
	used := fmt.Errorf("Port %d is used by another program on this Mac. Pick another number.", port)
	// A program that listens on one address only does not stop net.Listen.
	if answers(strconv.Itoa(port)) {
		return used
	}
	ln, err := net.Listen("tcp", portAddr(port))
	if errors.Is(err, syscall.EADDRINUSE) {
		return used
	}
	if err != nil {
		return fmt.Errorf("Port %d cannot be used: %w", port, err)
	}
	return ln.Close()
}
