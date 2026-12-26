package main

import (
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/macsetup"
)

func TestCameBack(t *testing.T) {
	list := func(set map[string]bool, apps []appState, ports string) string {
		var out []string
		for _, it := range cameBack(macsetup.Facts{Set: set}, apps, func(p string) bool { return strings.Contains(ports, p) }) {
			out = append(out, it.Name+" "+it.State)
		}
		return strings.Join(out, ", ")
	}
	all := map[string]bool{"auto": true, "apps": true, "ssh": true, "share": true}
	if got := list(all, []appState{{"OrbStack", true, true, ""}, {"Tailscale", true, false, ""}}, "22"); got !=
		"The Mac running, Automatic login worked, MacHarbor running, OrbStack running, Tailscale starting, SSH running, Screen Sharing starting" {
		t.Error(got)
	}
	// Something else on the port is not the service.
	if got := list(nil, []appState{{"OrbStack", true, false, ""}, {"Tailscale", false, false, ""}}, "22 5900"); got !=
		"The Mac running, Automatic login off, MacHarbor running, OrbStack off, SSH off, Screen Sharing off" {
		t.Error(got)
	}
}
