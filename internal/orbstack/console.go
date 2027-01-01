package orbstack

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// enterContainerShell starts bash if available or falls back to sh.
const enterContainerShell = `command -v bash >/dev/null 2>&1 && exec bash || exec sh`

// containerShell prints the guest PID marker, then starts bash or sh.
const containerShell = `printf '\033]7777;%s\007' $$; ` + enterContainerShell

// machineShell starts the default user's login shell in the Linux home dir.
// `orb run` without a command would start in the translated Mac cwd.
const machineShell = `cd && exec "${SHELL:-/bin/sh}" -l`

// guestKiller ends every process whose session ID equals the given PID (the
// console shell), HUP first and KILL a second later. It takes the PID as $1.
const guestKiller = `S=$1; for sig in HUP KILL; do for p in /proc/[0-9]*; do read -r l < "$p/stat" 2>/dev/null || continue; set -- ${l##*) }; [ "$4" = "$S" ] && kill -$sig "${p#/proc/}" 2>/dev/null; done; [ $sig = HUP ] && sleep 1; done; true`

// Console implements engine.Consoler.
func (p *Provider) Console(id string) (engine.ConsoleSpec, error) {
	k, native, err := p.route(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	switch k {
	case engine.KindMachine:
		return engine.ConsoleSpec{Argv: []string{p.m.bin(), "run", "-m", native, "sh", "-c", machineShell}}, nil
	case engine.KindContainer:
		return engine.ConsoleSpec{
			Argv:      append([]string{p.c.bin()}, p.c.dockerArgs("exec", "-it", "-e", "TERM=xterm-256color", native, "sh", "-c", containerShell)...),
			PIDMarker: true,
			Env:       []string{"DOCKER_CLI_HINTS=false"},
			Cleanup: func(ctx context.Context, pid string) error {
				return p.cleanupContainer(ctx, native, pid)
			},
		}, nil
	}
	return engine.ConsoleSpec{}, engine.ErrUnsupported
}

// EnterSpec returns an interactive console spec for direct terminal entry,
// omitting the web console's OSC PID marker and guest process cleanup.
func (p *Provider) EnterSpec(id string) (engine.ConsoleSpec, error) {
	k, native, err := p.route(id)
	if err != nil {
		if parts := strings.SplitN(id, "/", 3); len(parts) == 3 && parts[0] == p.Name() && engine.Kind(parts[1]) == engine.KindVM && parts[2] != "" {
			return engine.ConsoleSpec{}, engine.ErrUnsupported
		}
		return engine.ConsoleSpec{}, err
	}
	switch k {
	case engine.KindContainer:
		return engine.ConsoleSpec{
			Argv: append([]string{p.c.bin()}, p.c.dockerArgs("exec", "-it", native, "sh", "-c", enterContainerShell)...),
			Env:  []string{"DOCKER_CLI_HINTS=false"},
		}, nil
	case engine.KindMachine:
		return engine.ConsoleSpec{
			Argv: []string{p.m.bin(), "run", "-m", native, "sh", "-c", machineShell},
		}, nil
	}
	return engine.ConsoleSpec{}, engine.ErrUnsupported
}

// LoginConsole implements engine.LoginConsoler: machines start the guest's
// own login program; containers have none.
func (p *Provider) LoginConsole(id string) (engine.ConsoleSpec, error) {
	k, native, err := p.route(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	if k != engine.KindMachine {
		return engine.ConsoleSpec{}, engine.ErrUnsupported
	}
	return engine.ConsoleSpec{Argv: []string{p.m.bin(), "run", "-m", native, "-u", "root", "login"}}, nil
}

// HasUser implements engine.LoginConsoler.
func (p *Provider) HasUser(ctx context.Context, id, user string) (bool, error) {
	k, native, err := p.route(id)
	if err != nil {
		return false, err
	}
	if k != engine.KindMachine {
		return false, engine.ErrUnsupported
	}
	if err := consolelogin.ValidateUser(user); err != nil {
		return false, err
	}
	return p.m.HasUser(ctx, native, user)
}

func (p *Provider) cleanupContainer(ctx context.Context, name, pid string) error {
	if pid == "" {
		return fmt.Errorf("console cleanup: empty pid")
	}
	for _, r := range pid {
		if r < '0' || r > '9' {
			return fmt.Errorf("console cleanup: invalid pid %q", pid)
		}
	}
	// Never signal init (pid 1) or the whole process group (0).
	n, err := strconv.Atoi(pid)
	if err != nil || n <= 1 {
		return fmt.Errorf("console cleanup: invalid pid %q", pid)
	}
	_, err = p.c.run(ctx, "exec", "-u", "0", name, "sh", "-c", guestKiller, "sh", strconv.Itoa(n))
	return err
}

// CheckLoginSafe implements engine.LoginConsoler.
func (p *Provider) CheckLoginSafe(ctx context.Context, id string) error {
	k, native, err := p.route(id)
	if err != nil {
		return err
	}
	if k != engine.KindMachine {
		return engine.ErrUnsupported
	}
	err = p.m.CheckNoEmptyPasswords(ctx, native)
	var ce *engine.ConflictError
	if errors.As(err, &ce) {
		return engine.Conflict(ce.Detail + "; set passwords for them first")
	}
	return err
}

// SetUserPassword implements engine.LoginConsoler: it sets the Linux password
// of an existing machine user through chpasswd on stdin.
func (p *Provider) SetUserPassword(ctx context.Context, id, user, password string) error {
	k, native, err := p.route(id)
	if err != nil {
		return err
	}
	if k != engine.KindMachine {
		return engine.ErrUnsupported
	}
	if err := consolelogin.ValidateUser(user); err != nil {
		return err
	}
	if err := consolelogin.ValidatePassword(password); err != nil {
		return err
	}
	return p.m.SetPassword(ctx, native, user, password)
}
