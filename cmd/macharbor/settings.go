package main

import (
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
