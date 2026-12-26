package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// openAppsSetting is the choice in settings.json to open the apps at login.
func openAppsSetting(settingsPath string) macsetup.Apps {
	return macsetup.Apps{
		Get: func() bool { s, err := config.LoadSettings(settingsPath); return err == nil && s.OpenApps },
		Set: func(on bool) error {
			return config.UpdateSettings(settingsPath, func(s *config.Settings) { s.OpenApps = on })
		},
	}
}

func appsMarker(dataDir string) string { return filepath.Join(dataDir, "apps-login") }

func beforePath(dataDir string) string { return filepath.Join(dataDir, "server-before.json") }

func newServerSetup(cfg config.Config, settingsPath, exe string, managed bool, tasks *tasklog.Log) *macsetup.Manager {
	apps := openAppsSetting(settingsPath)
	if set := apps.Set; managed {
		// The choice is for the next login; a later restart of MacHarbor in this
		// session must not open what the user has quit.
		apps.Set = func(on bool) error {
			if session, err := loginSession(context.Background(), execx.OSRunner{}); err == nil {
				if err := auth.WriteFileAtomic(appsMarker(cfg.DataDir), []byte(session)); err != nil {
					return err
				}
			}
			return set(on)
		}
	}
	return macsetup.New(macsetup.Options{System: macsetup.Mac(apps), Tasks: tasks, Before: beforePath(cfg.DataDir), Exe: exe})
}

// loginSession is another text after each login: macOS starts a new
// loginwindow then.
func loginSession(ctx context.Context, r execx.Runner) (string, error) {
	boot, err := syscall.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return "", err
	}
	pid, err := r.Run(ctx, "/usr/bin/pgrep", "-u", fmt.Sprint(os.Getuid()), "-x", "loginwindow")
	if err != nil {
		return "", err
	}
	return boot + " " + strings.TrimSpace(string(pid)), nil
}

var openRetry = 10 * time.Second // shorter in tests

// openAppsAtLogin opens the installed apps once per login. An app that the user
// quits later stays closed, also when MacHarbor starts again.
func openAppsAtLogin(ctx context.Context, r execx.Runner, session, marker string, apps []string) {
	if last, err := os.ReadFile(marker); err == nil && string(last) == session {
		return
	}
	if err := auth.WriteFileAtomic(marker, []byte(session)); err != nil {
		slog.Warn("open the apps at login", "err", err)
		return
	}
	for _, app := range apps {
		if _, err := os.Stat(app); err != nil {
			continue
		}
		for try := 1; ; try++ {
			_, err := r.Run(ctx, "/usr/bin/open", "-g", "-j", app)
			if err == nil || ctx.Err() != nil {
				break
			}
			if try == 3 {
				slog.Warn("open at login", "app", app, "err", err)
				break
			}
			select { // the Mac is busy right after the login
			case <-time.After(openRetry):
			case <-ctx.Done():
			}
		}
	}
}

type serverDeps struct {
	read  func(ctx context.Context) macsetup.Facts
	saver func(ctx context.Context) error
	sudo  func(ctx context.Context, ids []string) error
	apps  func(bool) error
	out   io.Writer
	root  bool
}

// serverCmd shows or changes what makes this Mac a server, for people who have
// only a terminal.
func serverCmd(ctx context.Context, prog string, args []string, errw io.Writer, deps func(cfg config.Config) serverDeps) int {
	apply := len(args) > 0 && args[0] == "apply"
	if apply {
		args = args[1:]
	}
	cfg := config.Default()
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "directory for MacHarbor data")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ids := fs.Args()
	if !apply && len(ids) > 0 || slices.ContainsFunc(ids, func(id string) bool { return macsetup.Name(id) == "" }) {
		fmt.Fprintf(errw, "usage: %s server [apply [%s]]\n", prog, strings.Join(macsetup.IDs(), "|"))
		return 2
	}
	d := deps(cfg)
	facts := d.read(ctx)
	if !apply {
		printServer(d.out, facts, macsetup.IDs())
		return 0
	}
	if d.root {
		// The files of MacHarbor would belong to root, and the choices to the
		// account of root.
		fmt.Fprintln(errw, "Run this without sudo. It asks for the password itself.")
		return 1
	}
	if len(ids) == 0 {
		ids = macsetup.IDs()
	}
	todo := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return facts.Set[id] || facts.Unavailable[id] != "" })
	if err := change(ctx, d, cfg, facts, todo); err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	facts = d.read(ctx)
	printServer(d.out, facts, ids)
	for _, id := range ids {
		if !facts.Set[id] && facts.Unavailable[id] == "" && !macsetup.ByHand(id) {
			return 1
		}
	}
	return 0
}

func change(ctx context.Context, d serverDeps, cfg config.Config, facts macsetup.Facts, todo []string) error {
	if len(todo) == 0 {
		return nil
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	if err := macsetup.Remember(beforePath(cfg.DataDir), facts, todo); err != nil {
		return err
	}
	var errs []error
	if slices.Contains(todo, "saver") {
		errs = append(errs, d.saver(ctx))
	}
	if slices.Contains(todo, "apps") {
		errs = append(errs, d.apps(true))
	}
	if root := macsetup.PasswordItems(todo); len(root) > 0 {
		errs = append(errs, d.sudo(ctx, root))
	}
	return errors.Join(errs...)
}

func printServer(w io.Writer, facts macsetup.Facts, ids []string) {
	for _, id := range ids {
		state := "off"
		switch why := facts.Unavailable[id]; {
		case why != "":
			state = "not available: " + why
		case facts.Set[id]:
			state = "on"
			if id == "apps" {
				state = "on, MacHarbor opens them when it starts at login"
			}
		case id == "auto" && facts.FileVault:
			state = "off, because the disk is encrypted (FileVault)"
		case macsetup.ByHand(id):
			state = "off, turn it on in System Settings on the Mac"
		}
		fmt.Fprintf(w, "  %-8s %-40s %s\n", id, macsetup.Name(id), state)
	}
}

func defaultServerDeps(cfg config.Config) serverDeps {
	apps := openAppsSetting(filepath.Join(cfg.DataDir, "settings.json"))
	return serverDeps{
		read:  func(ctx context.Context) macsetup.Facts { return macsetup.Read(ctx, apps.Get()) },
		saver: macsetup.ScreenSaverOff,
		sudo:  func(ctx context.Context, ids []string) error { return macsetup.Sudo(ctx, ids).Run() },
		apps:  apps.Set,
		out:   os.Stdout,
		root:  os.Geteuid() == 0,
	}
}
