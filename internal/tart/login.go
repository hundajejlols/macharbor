package tart

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const (
	defaultAgentWait  = 2 * time.Minute // for the first start of an image
	agentPollInterval = 500 * time.Millisecond
	defaultLoginWait  = 2 * time.Minute
	// tart stop itself waits up to 30 seconds.
	defaultRollbackStop = 40 * time.Second
)

// setLoginScript runs as root in a new VM. $1 is the user, stdin holds
// "user:password". The ready images have the user and password "admin"; that
// account must stay, because the guest agent runs as it, but its password is
// locked when another user is chosen.
const setLoginScript = `set -e
user=$1
# It may still be creating accounts of its own.
if command -v cloud-init >/dev/null; then timeout 60 cloud-init status --wait >/dev/null 2>&1 || true; fi
taken() { echo "The user name $user is taken by the system. Choose another one."; exit 1; }
if uid=$(id -u "$user" 2>/dev/null); then
  { [ "$uid" -ge 1000 ] && [ "$uid" -lt 60000 ]; } || taken >&2
else
  if getent group "$user" >/dev/null; then taken >&2; fi
  useradd -m -s /bin/bash "$user"
fi
admins=$(getent group sudo || getent group wheel || true)
if [ -n "$admins" ]; then usermod -aG "${admins%%:*}" "$user"; fi
chpasswd
if [ "$user" != admin ]; then usermod -L admin; fi
sync`

// checkLogin refuses a login that is wrong, missing or not possible.
func checkLogin(l *engine.VMLogin, needed bool) error {
	switch {
	case l == nil && !needed:
		return nil
	case l == nil:
		return engine.Invalid("choose a user and a password for this virtual machine")
	case !needed:
		return engine.Invalid("a user and a password can be chosen only for the ready-made Linux systems")
	}
	if err := consolelogin.ValidateUser(l.User); err != nil {
		return engine.Invalid("the user must be 1-32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root")
	}
	if err := consolelogin.ValidatePassword(l.Password); err != nil {
		return engine.Invalid("the password must be 8 to 72 bytes, without line breaks")
	}
	return nil
}

// setLogin starts a new VM and replaces the well-known password of its image.
// It uses NAT, whatever the VM will use later, so that nobody on the network
// can log in before. The VM is left running.
func (p *Provider) setLogin(ctx context.Context, name string, l engine.VMLogin) error {
	if _, err := p.runner.Start(ctx, name, runOpts{Network: "nat"}); err != nil {
		return err
	}
	deadline := time.Now().Add(p.agentWait)
	for {
		actx, cancel := context.WithTimeout(ctx, agentTimeout)
		err := p.cli.Exec(actx, name, "true")
		cancel()
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return errors.New("the virtual machine did not answer after its first start, so its password could not be set")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(agentPollInterval):
		}
	}
	sctx, cancel := context.WithTimeout(ctx, p.loginWait)
	defer cancel()
	err := p.cli.ExecInput(sctx, name, []byte(l.User+":"+l.Password+"\n"), "sudo", "-n", "sh", "-c", setLoginScript, "sh", l.User)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && sctx.Err() != nil {
		return errors.New("setting the user and password took too long")
	}
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		// Only the reason: the command holds the whole script.
		return fmt.Errorf("could not set the user and password: %s", strings.TrimSpace(ee.Stderr))
	}
	return err
}

// RemoveUnfinished removes the VMs whose creation was interrupted when
// MacHarbor was killed: they have the well-known password of their image, and
// `tart run` goes on without MacHarbor. Call it before new VMs can be created.
func (p *Provider) RemoveUnfinished() {
	for _, name := range p.meta.names() {
		if m, ok, err := p.meta.load(name); err != nil || !ok || !m.Unfinished {
			continue
		}
		if p.rollbackCreate(context.Background(), name) == nil {
			slog.Info("removed a VM whose creation was interrupted", "vm", name)
		}
	}
}
