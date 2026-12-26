package tart

import (
	"strings"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// isMac reports whether the VM runs macOS.
func (p *Provider) isMac(name string) bool {
	if meta, ok, err := p.meta.load(name); err == nil && ok && isDarwinOS(meta.OS) {
		return true
	}
	return isDarwinOS(p.cachedOS(name))
}

func isDarwinOS(osName string) bool {
	return strings.EqualFold(osName, "darwin") || strings.EqualFold(osName, "macos")
}

// linuxLogin starts the login program of a Linux VM, so the console asks for
// the user and password of the VM itself. The guest agent usually runs as a
// normal user, and login needs root and a session of its own: it hangs up the
// terminal before it asks. Without sudo, su asks for the password of the
// agent's user. No path may end in a shell without a password: su would not
// ask root for one.
const linuxLogin = `root="sudo -n"
[ "$(id -u)" = 0 ] && root=
if $root setsid -w true 2>/dev/null && command -v login >/dev/null; then
  exec $root setsid -c -w login
fi
[ -n "$root" ] && exec su -l "$(id -un)"
echo "This virtual machine has no login program for the console. Use Display instead."
exit 1`

// Console implements engine.Consoler: it starts the login of the VM.
func (p *Provider) Console(id string) (engine.ConsoleSpec, error) {
	name, err := route(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	start := []string{"/bin/sh", "-c", linuxLogin}
	if p.isMac(name) {
		start = []string{"/usr/bin/login"}
	}
	return engine.ConsoleSpec{Argv: append([]string{p.cli.bin(), "exec", "-it", name}, start...)}, nil
}

// EnterSpec returns the shell for "mhb enter", which a user of this Mac runs
// in a terminal. Like for containers, it asks for no login.
func (p *Provider) EnterSpec(id string) (engine.ConsoleSpec, error) {
	name, err := route(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	shell := "/bin/sh"
	if p.isMac(name) {
		shell = "/bin/zsh"
	}
	return engine.ConsoleSpec{Argv: []string{p.cli.bin(), "exec", "-it", name, shell}}, nil
}
