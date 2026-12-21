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
	"time"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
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
	serveArgs     []string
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

// runSetup serves the first-run setup until it is finished; the port is free
// again when it returns. A nil result means that serve must exit with code.
func runSetup(ctx context.Context, cfg config.Config, p setupParams, errw io.Writer, onListen func(string)) (res *api.SetupResult, code int) {
	cert, mdns, err := serverCert(ctx, cfg.DataDir)
	if err != nil {
		fmt.Fprintln(errw, "Certificate error:", err)
		return nil, 1
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return nil, 1
	}
	addr := ln.Addr().String()
	urls := func() []api.SetupURL { return panelURLs(addr, mdns, interfaceIPs()) }
	setup := api.NewSetup(api.SetupOptions{
		AuthPath: filepath.Join(cfg.DataDir, "admin.json"),
		Engine: func(ctx context.Context) engine.EngineStatus {
			c := cfg
			c.ResolveBins() // each time: OrbStack may be installed meanwhile
			return orbstack.New(execx.OSRunner{}, c.DockerBin, c.OrbBin, "").Status(ctx)
		},
		URLs:          urls,
		TailscaleFlag: p.tailscaleFlag,
		Managed:       underLaunchd(os.Getenv("XPC_SERVICE_NAME"), os.Getppid()),
		Save: func(allow bool) error {
			return config.SaveSettings(p.settingsPath, config.Settings{AllowTailscale: allow})
		},
		Autostart: func() error { return writeAgent(p.serveArgs) },
	})
	// The code protects the setup, so it may be opened over Tailscale before
	// the user has chosen, unless the flag says no.
	tailscale := p.tailscaleFlag == nil || *p.tailscaleFlag
	srv := &http.Server{
		Handler:           netx.LANOnly(setup, netx.LocalPrefixes(), tailscale),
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

	list := urls()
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
		return nil, 1
	case r := <-setup.Done():
		res = &r
	case <-ctx.Done():
	}
	shCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shCtx); err != nil {
		_ = srv.Close()
	}
	return res, 0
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
