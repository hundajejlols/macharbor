package orbstack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

// Machines lists and controls OrbStack Linux machines via the orb CLI.
type Machines struct {
	R   execx.Runner
	Bin string // orb binary, default "orb"
}

type orbMachine struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Image struct {
		Distro  string `json:"distro"`
		Version string `json:"version"`
	} `json:"image"`
}

func (m *Machines) bin() string {
	if m.Bin == "" {
		return "orb"
	}
	return m.Bin
}

func (m *Machines) run(ctx context.Context, args ...string) ([]byte, error) {
	out, err := m.R.Run(ctx, m.bin(), args...)
	if err != nil {
		return out, fmt.Errorf("orb %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// List returns all Linux machines.
func (m *Machines) List(ctx context.Context) ([]engine.Workload, error) {
	out, err := m.run(ctx, "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var rows []orbMachine
	if len(strings.TrimSpace(string(out))) > 0 {
		if err := json.Unmarshal(out, &rows); err != nil {
			return nil, fmt.Errorf("parse orb list: %w", err)
		}
	}
	ws := make([]engine.Workload, 0, len(rows))
	for _, r := range rows {
		img := r.Image.Distro
		if img != "" && r.Image.Version != "" {
			img += ":" + r.Image.Version
		}
		st := engine.StateUnknown
		switch r.State {
		case "running":
			st = engine.StateRunning
		case "stopped":
			st = engine.StateStopped
		}
		ws = append(ws, engine.Workload{
			ID:     EngineName + "/" + string(engine.KindMachine) + "/" + r.Name,
			Name:   r.Name,
			Kind:   engine.KindMachine,
			Engine: EngineName,
			State:  st,
			Image:  img,
		})
	}
	return ws, nil
}

func (m *Machines) Start(ctx context.Context, name string) error {
	_, err := m.run(ctx, "start", name)
	return err
}

func (m *Machines) Stop(ctx context.Context, name string) error {
	_, err := m.run(ctx, "stop", name)
	return err
}

func (m *Machines) Restart(ctx context.Context, name string) error {
	if err := m.Stop(ctx, name); err != nil {
		return err
	}
	return m.Start(ctx, name)
}

func (m *Machines) Remove(ctx context.Context, name string) error {
	_, err := m.run(ctx, "delete", "-f", name)
	return err
}

// Export writes a machine to file; OrbStack pauses it meanwhile.
func (m *Machines) Export(ctx context.Context, name, file string) error {
	_, err := m.run(ctx, "export", name, file)
	return err
}

// Import creates a stopped machine from an exported file.
func (m *Machines) Import(ctx context.Context, file, name string) error {
	_, err := m.run(ctx, "import", "-n", name, file)
	return err
}

func (m *Machines) Rename(ctx context.Context, from, to string) error {
	_, err := m.run(ctx, "rename", from, to)
	return err
}

// Size returns the disk space a machine uses, or 0 when it is not known.
func (m *Machines) Size(ctx context.Context, name string) int64 {
	out, err := m.run(ctx, "info", name, "--format", "json")
	if err != nil {
		return 0
	}
	var info struct {
		DiskSize int64 `json:"disk_size"`
	}
	if json.Unmarshal(out, &info) != nil {
		return 0
	}
	return info.DiskSize
}

// Create makes a machine whose default user is user.
func (m *Machines) Create(ctx context.Context, distro, name, user string) error {
	_, err := m.run(ctx, "create", "-u", user, distro, name)
	return err
}

// emptyPwCheck exits non-zero, printing the account names, if any /etc/shadow
// entry has an empty password field.
const emptyPwCheck = `awk -F: '$2==""{print $1; bad=1} END{exit bad}' /etc/shadow`

// SetPassword sets the Linux password of user inside the machine. The secret
// travels on stdin only and never appears in an error.
func (m *Machines) SetPassword(ctx context.Context, name, user, password string) error {
	_, err := m.R.RunInput(ctx, []byte(user+":"+password+"\n"), m.bin(), "run", "-m", name, "-u", "root", "chpasswd")
	if err != nil {
		return fmt.Errorf("set console password in machine %s failed", name)
	}
	return nil
}

// CheckNoEmptyPasswords fails when any account in the machine has an empty
// password, which would let `login` in without one.
func (m *Machines) CheckNoEmptyPasswords(ctx context.Context, name string) error {
	out, err := m.R.Run(ctx, m.bin(), "run", "-m", name, "-u", "root", "sh", "-c", emptyPwCheck)
	if err == nil {
		return nil
	}
	var ee *execx.ExitError
	if names := strings.Fields(string(out)); errors.As(err, &ee) && len(names) > 0 {
		return engine.Conflict("machine has accounts with an empty password: " + strings.Join(names, ", "))
	}
	return fmt.Errorf("could not verify machine accounts of %s", name)
}

// HasUser reports whether the Linux user exists inside the machine.
func (m *Machines) HasUser(ctx context.Context, name, user string) (bool, error) {
	_, err := m.R.Run(ctx, m.bin(), "run", "-m", name, "-u", "root", "id", "-u", user)
	if err == nil {
		return true, nil
	}
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		return false, nil
	}
	return false, err
}
