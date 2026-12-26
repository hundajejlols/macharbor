package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/programs"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// Replaced in tests, which must not touch the browser or launchd.
var (
	openBrowser = openInBrowser
	writeAgent  = func(args []string) error {
		a, err := launchAgent(args)
		if err != nil {
			return err
		}
		return a.Write()
	}
	startAgent = func(ctx context.Context, args []string) (logPath string, err error) {
		a, err := launchAgent(args)
		if err != nil {
			return "", err
		}
		return a.LogPath(), a.Start(ctx)
	}
)

// launchAgent is the launchd agent that runs this binary with the same flags.
func launchAgent(serveArgs []string) (autostart.Agent, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return autostart.Agent{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return autostart.Agent{}, err
	}
	return autostart.Agent{Home: home, Exe: exe, Args: serveArgs, UID: os.Getuid(), Runner: execx.OSRunner{}}, nil
}

// openInBrowser opens url through a script on stdin: unlike the arguments of
// `open`, other users of the Mac cannot read it, and it contains the code.
func openInBrowser(ctx context.Context, url string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := (execx.OSRunner{}).RunInput(ctx, []byte(`open location "`+url+`"`), "/usr/bin/osascript", "-"); err != nil && ctx.Err() == nil {
		slog.Warn("could not open the browser", "err", err)
	}
}

type setupParams struct {
	settingsPath  string
	tailscaleFlag *bool
}

// panelURLs lists the addresses of the panel for a listener bound to addr,
// the one for this Mac first.
func panelURLs(addr, mdns string, ips []netip.Addr) []api.SetupURL {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return nil
	}
	port := fmt.Sprint(ap.Port())
	url := func(host string) string { return "https://" + net.JoinHostPort(host, port) }
	if ip := ap.Addr().Unmap(); !ip.IsUnspecified() {
		return []api.SetupURL{{URL: url(ip.String()), Tailscale: len(netx.TailscaleAddrs([]netip.Addr{ip})) > 0}}
	}
	out := []api.SetupURL{{URL: url("localhost")}}
	if mdns != "" {
		out = append(out, api.SetupURL{URL: url(mdns)})
	}
	for _, ip := range netx.TailscaleAddrs(ips) {
		if ip.Is4() {
			out = append(out, api.SetupURL{URL: url(ip.String()), Tailscale: true})
		}
	}
	return out
}

// runSetup serves the first step of the setup until the account exists; the
// port is free again when it returns. When ok is false, serve must exit with
// code.
func runSetup(ctx context.Context, cfg config.Config, p setupParams, errw io.Writer, onListen func(string)) (ok bool, code int) {
	cert, mdns, err := serverCert(ctx, cfg.DataDir)
	if err != nil {
		fmt.Fprintln(errw, "Certificate error:", err)
		return false, 1
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return false, 1
	}
	addr := ln.Addr().String()
	setup := api.NewSetup(api.SetupOptions{
		AuthPath: filepath.Join(cfg.DataDir, "admin.json"),
		Save: func(allow bool) error {
			return config.UpdateSettings(p.settingsPath, func(s *config.Settings) { s.AllowTailscale, s.SetupPending = allow, true })
		},
	})
	// The code protects the setup, so it may be opened over Tailscale before
	// the user has chosen, unless the flag says no.
	tailscale := p.tailscaleFlag == nil || *p.tailscaleFlag
	srv := &http.Server{
		Handler:           netx.LANOnly(setup, netx.LocalPrefixes(), func() bool { return tailscale }),
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		// Browsers that do not trust the certificate yet would bury the links.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()

	list := panelURLs(addr, mdns, interfaceIPs())
	printSetupLinks(errw, list, setup.Code(), tailscale)
	if onListen != nil {
		onListen(addr)
	}
	if os.Getenv("SSH_CONNECTION") == "" && len(list) > 0 {
		openCtx, cancelOpen := context.WithCancel(ctx)
		opened := make(chan struct{})
		go func() { defer close(opened); openBrowser(openCtx, list[0].URL+"/setup#"+setup.Code()) }()
		defer func() { cancelOpen(); <-opened }()
	}

	select {
	case err := <-errc:
		fmt.Fprintln(errw, "Server error:", err)
		return false, 1
	case <-setup.Done():
		ok = true
	case <-ctx.Done():
	}
	shCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shCtx); err != nil {
		_ = srv.Close()
	}
	return ok, 0
}

func printSetupLinks(w io.Writer, urls []api.SetupURL, code string, tailscale bool) {
	fmt.Fprint(w, "\nWelcome to MacHarbor. Finish the setup in a browser, on this Mac or on\nanother computer in your network:\n\n")
	for _, u := range urls {
		if u.Tailscale && !tailscale {
			continue
		}
		note := ""
		if u.Tailscale {
			note = "   (over Tailscale)"
		}
		fmt.Fprintf(w, "  %s/setup#%s%s\n", u.URL, code, note)
	}
	fmt.Fprint(w, "\nThe links contain a one-time code: whoever has it can take over the setup, so\ndo not share them. The browser warns once about the certificate, because\nMacHarbor signs its own.\n\n")
}

// programsDir is where MacHarbor puts the programs that it installs itself.
func programsDir(dataDir string) string { return filepath.Join(dataDir, "programs") }

// addToolPaths lets MacHarbor find programs in the folders that they install
// into, also those that come while it runs: launchd starts it with a short PATH.
// Folders of the user's own PATH win.
func addToolPaths(dataDir string) {
	home, _ := os.UserHomeDir()
	have := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range []string{filepath.Join(home, ".orbstack", "bin"), "/opt/homebrew/bin", "/usr/local/bin", programs.Path(programsDir(dataDir))} {
		if !slices.Contains(have, dir) {
			have = append(have, dir)
		}
	}
	_ = os.Setenv("PATH", strings.Join(have, string(filepath.ListSeparator)))
}

func newPrograms(cfg config.Config, tasks *tasklog.Log, orb *orbstack.Provider) *programs.Manager {
	sys := programs.Mac()
	sys.OrbStackReady = func(ctx context.Context) bool { return orb.Status(ctx).Available }
	sys.TailscaleReady = func(context.Context) bool { return len(netx.TailscaleAddrs(interfaceIPs())) > 0 }
	return programs.New(programs.Options{Dir: programsDir(cfg.DataDir), Tasks: tasks, System: sys})
}

// waitInstalls is replaced in tests, which must not install anything.
var waitInstalls = func(ctx context.Context, p *programs.Manager, s *macsetup.Manager) {
	// An install can start while the password window is open.
	for p.WaitInstalls(ctx); s.WaitPassword(ctx); p.WaitInstalls(ctx) {
	}
}

// handOver starts the launchd agent that the setup has written. False means
// that this process has to go on as the server.
func handOver(ctx context.Context, serveArgs []string, errw io.Writer) bool {
	logPath, err := startAgent(ctx, serveArgs)
	if err != nil {
		fmt.Fprintln(errw, "Could not start MacHarbor in the background:", err)
		fmt.Fprintln(errw, "It will start when you log in next time. Keep this window open until then.")
		return false
	}
	fmt.Fprintln(errw, "MacHarbor now runs in the background and starts when you log in.")
	fmt.Fprintln(errw, "You can close this window. Log:", logPath)
	return true
}
