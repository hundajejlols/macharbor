package tart

import (
	"strings"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func (p *Provider) vmShell(name string) string {
	if meta, ok, err := p.meta.load(name); err == nil && ok {
		if isDarwinOS(meta.OS) {
			return "/bin/zsh"
		}
	}
	if isDarwinOS(p.cachedOS(name)) {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

func isDarwinOS(osName string) bool {
	return strings.EqualFold(osName, "darwin") || strings.EqualFold(osName, "macos")
}

// Console implements engine.Consoler using `tart exec -it <name> <shell>`.
func (p *Provider) Console(id string) (engine.ConsoleSpec, error) {
	name, err := route(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	return engine.ConsoleSpec{
		Argv: []string{p.cli.bin(), "exec", "-it", name, p.vmShell(name)},
	}, nil
}

// EnterSpec returns an interactive console spec for direct terminal entry
// (`mhb enter`), matching Console for Tart VMs.
func (p *Provider) EnterSpec(id string) (engine.ConsoleSpec, error) {
	return p.Console(id)
}
