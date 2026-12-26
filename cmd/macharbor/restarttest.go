package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/macadmin"
	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/restart"
)

const (
	orbStackApp  = "/Applications/OrbStack.app"
	tailscaleApp = "/Applications/Tailscale.app"
)

// restartMac is replaced in tests. The event goes to loginwindow, which needs
// neither a password nor a permission, and lets open apps save their work.
var restartMac = func(ctx context.Context) error {
	return macadmin.Exec(ctx, nil, "/usr/bin/osascript", "-e", `tell application "loginwindow" to «event aevtrest»`)
}

type restartDeps struct {
	orbStack func(ctx context.Context) bool // it answers
	openApps func() bool                    // MacHarbor opens the apps at login
	busy     func() string
	url      func() string // of the panel, on this Mac
	mdns     string
}

func newRestartTest(dataDir string, managed bool, d restartDeps) *restart.Tester {
	boot, err := syscall.Sysctl("kern.bootsessionuuid")
	if err != nil {
		slog.Warn("read the boot ID", "err", err)
	}
	return restart.New(restart.Options{
		Path: filepath.Join(dataDir, "restart-test.json"), Boot: boot, Managed: managed, Now: time.Now,
		Busy: d.busy, Restart: restartMac,
		Unlock: func() string {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			u, err := user.Current()
			if err != nil || d.mdns == "" || !macsetup.Read(ctx, false).FileVault {
				return ""
			}
			return "ssh " + u.Username + "@" + d.mdns
		},
		Stalled: func(ctx context.Context) {
			if d.openApps() { // macOS has closed them already
				openAll(ctx, execx.OSRunner{}, []string{orbStackApp, tailscaleApp})
			}
		},
		Check: func(ctx context.Context) []restart.Item {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			open := d.openApps()
			return cameBack(macsetup.Read(ctx, open), []appState{
				{"OrbStack", installed(orbStackApp), d.orbStack(ctx), "Open OrbStack on the Mac and look what it says."},
				{"Tailscale", installed(tailscaleApp), len(netx.TailscaleAddrs(interfaceIPs())) > 0, "Open Tailscale on the Mac and log in there."},
			}, answers)
		},
		OpenBrowser: func(ctx context.Context, token string) {
			if url := d.url(); url != "" {
				openBrowser(ctx, url+"/restart#"+token)
			}
		},
	})
}

func installed(app string) bool { _, err := os.Stat(app); return err == nil }

// answers tells whether something listens on a port of this Mac.
func answers(port string) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second)
	if err == nil {
		_ = c.Close()
	}
	return err == nil
}

type appState struct {
	name              string
	installed, runs   bool
	whatToDoOtherwise string
}

// cameBack lists what runs after the restart. Programs that are not installed
// are left out.
func cameBack(facts macsetup.Facts, apps []appState, answers func(port string) bool) []restart.Item {
	state := func(wanted, runs bool) string {
		switch {
		case runs:
			return restart.Running
		case wanted:
			return restart.Starting
		}
		return restart.Off
	}
	items := []restart.Item{{Name: "The Mac", State: restart.Running}}
	if facts.Set["auto"] {
		items = append(items, restart.Item{Name: "Automatic login", State: restart.Worked})
	} else {
		items = append(items, restart.Item{Name: "Automatic login", State: restart.Off, Why: "Somebody had to log in first."})
	}
	items = append(items, restart.Item{Name: "MacHarbor", State: restart.Running})
	for _, a := range apps {
		if a.installed {
			it := restart.Item{Name: a.name, State: state(facts.Set["apps"], a.runs)}
			if it.State == restart.Starting {
				it.Why = a.whatToDoOtherwise
			}
			items = append(items, it)
		}
	}
	for _, s := range []struct{ id, name, port string }{{"ssh", "SSH", "22"}, {"share", "Screen Sharing", "5900"}} {
		items = append(items, restart.Item{Name: s.name, State: state(facts.Set[s.id], facts.Set[s.id] && answers(s.port))})
	}
	return items
}
