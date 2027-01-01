// Command macharbor turns a Mac into a homelab server.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/devices"
	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/hoststats"
	"github.com/hundajejlols/macharbor/internal/library"
	"github.com/hundajejlols/macharbor/internal/metrics"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/qemu"
	"github.com/hundajejlols/macharbor/internal/tart"
	"github.com/hundajejlols/macharbor/internal/tasklog"
	"github.com/hundajejlols/macharbor/internal/update"
	"github.com/hundajejlols/macharbor/internal/vmid"
	"github.com/hundajejlols/macharbor/internal/vmjob"
)

// version is set at build time: go build -ldflags "-X main.version=v0.1.0".
var version = "dev"

func progName(arg0 string) string {
	if filepath.Base(arg0) == "mhb" {
		return "mhb"
	}
	return "macharbor"
}

func usage(w io.Writer) {
	usageFor(w, "macharbor")
}

func usageFor(w io.Writer, prog string) {
	if prog == "" {
		prog = "macharbor"
	}
	fmt.Fprintf(w, "usage: %s <command> [flags]\n", prog)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  version   print version")
	fmt.Fprintln(w, "  serve     run the server (--data-dir, --listen, --allow-tailscale, --console-idle, --no-update-check)")
	fmt.Fprintln(w, "  admin     admin set-password --user <name> [--data-dir <dir>]")
	fmt.Fprintln(w, "  server    show or change what makes this Mac a server ([apply|undo [item...]], --data-dir)")
	fmt.Fprintln(w, "  update    install the latest release (--check, --yes, --rollback)")
	fmt.Fprintln(w, "  ls        list containers, machines, and VMs with IDs [--data-dir <dir>]")
	fmt.Fprintln(w, "  enter     open a shell in a container, machine, or VM [--data-dir <dir>] <id|name>")
}

func main() {
	os.Exit(runWithProg(progName(os.Args[0]), os.Args[1:], os.Stdin, os.Stderr))
}

func runWith(args []string, in *os.File, errw io.Writer) int {
	return runWithProg("macharbor", args, in, errw)
}

func runWithProg(prog string, args []string, in *os.File, errw io.Writer) int {
	if len(args) < 1 {
		usageFor(errw, prog)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Println("macharbor", version)
		return 0
	case "admin":
		return adminCmd(args[1:], in, errw)
	case "serve":
		return serve(args[1:], errw)
	case "server":
		return serverCmd(context.Background(), prog, args[1:], errw, defaultServerDeps)
	case "update":
		d, err := defaultUpdateDeps(in, errw)
		if err != nil {
			fmt.Fprintln(errw, "Error:", err)
			return 1
		}
		return runUpdate(prog, args[1:], d)
	case "ls":
		return lsCmd(prog, args[1:], defaultCLIDeps(in, errw))
	case "enter":
		return enterCmd(prog, args[1:], defaultCLIDeps(in, errw))
	default:
		usageFor(errw, prog)
		return 2
	}
}

func serve(args []string, errw io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Looked up first: the update puts another file at this path.
	exe, exeErr := resolvedExecutable()
	code := serveCtx(ctx, args, errw, nil)
	if code != exitUpdateRestart {
		return code
	}
	if ctx.Err() != nil { // stopped by the user in the last moment
		return 0
	}
	if exeErr != nil {
		fmt.Fprintln(errw, "Error:", exeErr)
		return 1
	}
	return restartServer(exe, underLaunchd(os.Getenv("XPC_SERVICE_NAME"), os.Getppid()), syscall.Exec, errw)
}

// resolvedExecutable is the path of the running binary without symlinks.
func resolvedExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// serveCtx runs the server until ctx is done, or until the panel asks for a
// restart into an update; then it returns exitUpdateRestart. onListen, when
// non-nil, is called with the bound address once the listener is open.
func serveCtx(ctx context.Context, args []string, errw io.Writer, onListen func(addr string)) int {
	code := serveOnce(ctx, args, errw, onListen)
	if code != exitHandOver {
		return code
	}
	if handOver(ctx, args, errw) {
		return 0
	}
	return serveOnce(ctx, args, errw, onListen)
}

// exitHandOver is what serveOnce returns when the setup asked for the start at
// login: the port is free, and launchd can start the server.
const exitHandOver = -1

func serveOnce(ctx context.Context, args []string, errw io.Writer, onListen func(addr string)) int {
	cfg := config.Default()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "directory for MacHarbor data")
	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "address to listen on")
	allowTailscale := fs.Bool("allow-tailscale", false, "allow panel access from Tailscale (default: the choice made in the setup, else LAN only)")
	consoleIdle := fs.Duration("console-idle", 15*time.Minute, "close an idle console after this long")
	noUpdateCheck := fs.Bool("no-update-check", false, "do not ask GitHub once a day whether a newer release exists")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *consoleIdle < minConsoleIdle {
		fmt.Fprintln(errw, "--console-idle must be at least 30s")
		return 1
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(errw, err)
		return 1
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	store, err := auth.OpenStore(filepath.Join(cfg.DataDir, "admin.json"))
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	settingsPath := filepath.Join(cfg.DataDir, "settings.json")
	var tailscaleFlag *bool // nil: not given, so the setup's choice counts
	consoleIdleFlag, listenFlag := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "allow-tailscale":
			tailscaleFlag = allowTailscale
		case "console-idle":
			consoleIdleFlag = true
		case "listen":
			listenFlag = true
		}
	})
	if !store.Configured() {
		ok, code := runSetup(ctx, cfg, setupParams{settingsPath: settingsPath, tailscaleFlag: tailscaleFlag}, errw, onListen)
		if !ok {
			return code
		}
		if store, err = auth.OpenStore(filepath.Join(cfg.DataDir, "admin.json")); err != nil {
			fmt.Fprintln(errw, "Error:", err)
			return 1
		}
	}
	settings, err := config.LoadSettings(settingsPath)
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	var tailscale atomic.Bool // the setup can change it while the server runs
	tailscale.Store(settings.AllowTailscale)
	if tailscaleFlag != nil {
		tailscale.Store(*tailscaleFlag)
	}
	if !listenFlag && settings.Port > 0 {
		cfg.Listen = portAddr(settings.Port)
	}
	if m := settings.ConsoleIdleMinutes; !consoleIdleFlag && m > 0 {
		*consoleIdle = time.Duration(m) * time.Minute
	}
	sessions := auth.NewSessions(time.Now)
	sessions.SetTTL(settings.SessionTTL())
	logins, err := consolelogin.Open(filepath.Join(cfg.DataDir, "console-logins.json"))
	if err != nil {
		fmt.Fprintln(errw, "Error: console logins:", err)
		return 1
	}
	vmids, err := vmid.Open(filepath.Join(cfg.DataDir, "vmids.json"))
	if err != nil {
		fmt.Fprintln(errw, "Error: vmids:", err)
		return 1
	}

	firstCert, mdns, err := serverCert(ctx, cfg.DataDir)
	if err != nil {
		fmt.Fprintln(errw, "Certificate error:", err)
		return 1
	}
	var cert atomic.Pointer[tls.Certificate] // the settings can replace it
	cert.Store(&firstCert)

	addToolPaths(cfg.DataDir)
	cfg.ResolveBins()
	prov := orbstack.New(execx.OSRunner{}, cfg.DockerBin, cfg.OrbBin, filepath.Join(cfg.DataDir, "compose"))
	tartProv := tart.New(execx.OSRunner{}, cfg.TartBin, cfg.DataDir)
	tartProv.RemoveUnfinished()
	qemuProv := qemu.New(execx.OSRunner{}, cfg)
	qemuProv.CleanUp()
	reg := engine.NewRegistry(prov, tartProv, qemuProv)
	reg.SetVMIDs(vmids)
	tasks := tasklog.Open(filepath.Join(cfg.DataDir, "tasks.json"))
	vmJobs := vmjob.New(reg)
	vmJobs.Tasks = tasks
	defer vmJobs.Close(8 * time.Second)
	backups, err := openBackups(cfg, prov, reg.VMArchivers(), tasks)
	if err != nil {
		fmt.Fprintln(errw, "Error: backups:", err)
		return 1
	}
	apps := newPrograms(cfg, tasks, prov)
	defer apps.Close()
	appLibrary, err := newLibrary(ctx, cfg, prov, tasks)
	if err != nil {
		fmt.Fprintln(errw, "Error: app library:", err)
		return 1
	}
	defer appLibrary.Close()
	managed := underLaunchd(os.Getenv("XPC_SERVICE_NAME"), os.Getppid())
	var hostBinDir string
	resolvedExe, err := resolvedExecutable()
	if err != nil {
		slog.Warn("could not locate executable for mhb shim", "err", err)
	} else if dir, err := ensureMHBShim(cfg.DataDir, resolvedExe); err != nil {
		slog.Warn("could not create mhb shim", "err", err)
	} else {
		hostBinDir = dir
	}
	serverSetup := newServerSetup(cfg, settingsPath, resolvedExe, managed, tasks)
	defer serverSetup.Close()
	sampler := hoststats.NewSampler()
	metricStore := metrics.NewStore()
	collector := &metrics.Collector{
		Store:    metricStore,
		Host:     sampler,
		Registry: reg,
		Path:     filepath.Join(cfg.DataDir, "metrics.json"),
	}
	collector.LoadFile()
	consoles := api.NewConsoles()
	displays := api.NewConsoles()
	// The checker only reads the latest release from GitHub, at most once a
	// day. The runner installs it, and later restarts the server into it, only
	// when the user asks.
	updated := make(chan struct{}) // closed when the user asked for that restart
	restart := sync.OnceFunc(func() { close(updated) })
	var dailyCheck atomic.Bool
	dailyCheck.Store(!settings.NoUpdateCheck)
	var versions api.Versions
	var checker *update.Checker
	var updateSource api.UpdateSource
	if !*noUpdateCheck {
		checker = &update.Checker{
			Current: version,
			Method:  update.InstallMethod(resolvedExe),
			Path:    filepath.Join(cfg.DataDir, "update-check.json"),
			Daily:   dailyCheck.Load,
		}
		updateCtx, stopUpdate := context.WithCancel(ctx)
		runner := newUpdateRunner(updateCtx, checker, resolvedExe, restart)
		runner.Tasks = tasks
		defer func() { stopUpdate(); runner.Wait() }()
		updateSource, versions = runner, runner
	}
	fallback := ""
	if !listenFlag && settings.Port > 0 {
		fallback = config.Default().Listen
	}
	ln, err := listen(cfg.Listen, fallback)
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	busy := func() string {
		job := vmJobs.Current()
		switch {
		case apps.Installing():
			return "Programs are still being installed. Wait until they are ready."
		case appLibrary.Installing():
			return "An app is being installed. Wait until it is ready."
		case serverSetup.NeedsPassword():
			return "macOS still waits for your password, in a window on the Mac’s screen."
		case backups.Running():
			return "A backup or a restore is running. Wait until it ends."
		case job != nil && job.EndedAt.IsZero():
			return "A virtual machine is being created. Wait until it is ready."
		case updateSource != nil && slices.Contains([]string{"downloading", "verifying", "installing", "restarting"}, updateSource.Status().State):
			return "MacHarbor is being updated. Wait until it is ready."
		}
		return ""
	}
	restarts := newRestartTest(cfg.DataDir, managed, restartDeps{
		orbStack: func(ctx context.Context) bool { return prov.Status(ctx).Available },
		openApps: openAppsSetting(settingsPath).Get,
		busy:     busy,
		url: func() string {
			if list := panelURLs(ln.Addr().String(), mdns, interfaceIPs()); len(list) > 0 {
				return list[0].URL
			}
			return ""
		},
		mdns: mdns,
	})
	defer restarts.Close()
	handedOver := make(chan struct{}) // closed when the setup asked for the start at login
	firstRun := &api.FirstRun{
		Finished:       !settings.SetupPending,
		URLs:           func() []api.SetupURL { return panelURLs(ln.Addr().String(), mdns, interfaceIPs()) },
		TailscaleFlag:  tailscaleFlag,
		AllowTailscale: tailscale.Load,
		Managed:        managed,
		Autostart:      func() error { return writeAgent(args) },
		Save: func(allow bool) error {
			if err := config.UpdateSettings(settingsPath, func(s *config.Settings) { s.AllowTailscale, s.SetupPending = allow, false }); err != nil {
				return err
			}
			if tailscaleFlag == nil {
				tailscale.Store(allow)
			}
			return nil
		},
		HandOver: func() bool {
			// The user may close the terminal now, also during an install.
			signal.Ignore(syscall.SIGHUP)
			waited := make(chan struct{})
			go func() {
				defer close(waited)
				waitInstalls(ctx, apps, serverSetup)
				appLibrary.WaitInstalls(ctx)
				close(handedOver)
			}()
			select {
			case <-waited:
				return true
			case <-time.After(100 * time.Millisecond):
				return false
			}
		},
		Restart: restarts,
	}
	removed := make(chan struct{}) // closed when the user removed MacHarbor
	panel := newPanelSettings(settingsPath, args, managed, consoleIdleFlag)
	panel.Program, panel.DataDir = resolvedExe, cfg.DataDir
	panel.Access = func() api.Access {
		return api.Access{URLs: panelURLs(ln.Addr().String(), mdns, interfaceIPs()), Port: ln.Addr().(*net.TCPAddr).Port, CertExpires: cert.Load().Leaf.NotAfter}
	}
	panel.PortFlag, panel.CheckPort = listenFlag, checkPort
	panel.TailscaleFlag, panel.AllowTailscale, panel.SetTailscale = tailscaleFlag != nil, tailscale.Load, tailscale.Store
	panel.NewCertificate = func() error {
		c, err := newServerCert(cfg.DataDir, mdns)
		if err == nil {
			cert.Store(&c)
		}
		return err
	}
	panel.Versions, panel.DailyCheck, panel.SetDailyCheck = versions, dailyCheck.Load, dailyCheck.Store
	panel.Busy = busy
	panel.Restart = func() { time.AfterFunc(answerDelay, restart) }
	stop := sync.OnceFunc(func() { close(removed) })
	panel.Stop = func() { time.AfterFunc(answerDelay, stop) }
	// The Mac does not depend on its devices: without this file it still works.
	paired, err := devices.Open(filepath.Join(cfg.DataDir, "devices"), vmids)
	if err != nil {
		slog.Error("the Linux devices are not available", "err", err)
	}
	defer paired.Close()
	handler := netx.LANOnly(api.NewServer(reg, api.Options{
		Version:       version,
		Host:          sampler,
		Metrics:       metricStore,
		Auth:          store,
		Sessions:      sessions,
		Limiter:       auth.NewLimiter(time.Now),
		CreateTimeout: 15 * time.Minute,
		ActionTimeout: 2 * time.Minute,
		ConsoleIdle:   *consoleIdle,
		Consoles:      consoles,
		Displays:      displays,
		ConsoleLogins: logins,
		VMIDs:         vmids,
		VMJobs:        vmJobs,
		DataDir:       cfg.DataDir,
		HostBinDir:    hostBinDir,
		Update:        updateSource,
		Backups:       backups,
		Tasks:         tasks,
		Devices:       paired,
		FirstRun:      firstRun,
		Settings:      panel,
		Programs:      apps,
		Library:       appLibrary,
		Server:        serverSetup,
		Restart:       restarts,
	}), netx.LocalPrefixes(), tailscale.Load)

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Addr:              cfg.Listen,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		Handler:           handler,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert.Load(), nil }},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		WriteTimeout:      0, // SSE and long creates
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          serverLog(os.Stderr),
	}

	restarts.Start()
	if onListen != nil {
		onListen(ln.Addr().String())
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	slog.Info("MacHarbor listening", "url", "https://"+displayHost(mdns)+":"+port)
	if tailscale.Load() {
		for _, ip := range netx.TailscaleAddrs(interfaceIPs()) {
			if ip.Is4() {
				slog.Info("Tailscale access enabled", "url", "https://"+ip.String()+":"+port)
			}
		}
	}

	// The collector samples from start, independent of open panels. Stopping
	// it (cancel + wait) saves the history once, before returning.
	collectCtx, stopCollect := context.WithCancel(ctx)
	collectDone := make(chan struct{})
	go func() { defer close(collectDone); collector.Run(collectCtx) }()
	stopCollector := func() { stopCollect(); <-collectDone }
	defer stopCollector()

	// VMs keep running when the server ends; only an unfinished start is undone.
	vmStartCtx, stopVMStart := context.WithCancel(ctx)
	vmStartDone := make(chan struct{})
	go func() {
		defer close(vmStartDone)
		// A new ID at every boot of the Mac.
		boot, err := syscall.Sysctl("kern.bootsessionuuid")
		if err != nil {
			slog.Warn("read the boot ID", "err", err)
		}
		reg.AutoStart(vmStartCtx, filepath.Join(cfg.DataDir, "autostart-boot"), boot, func(name string, start func() error) error {
			return api.RunTask(vmStartCtx, tasks, "start", string(engine.KindVM), name, start)
		})
	}()
	defer func() { stopVMStart(); <-vmStartDone }()

	if managed && settings.OpenApps {
		if session, err := loginSession(ctx, execx.OSRunner{}); err != nil {
			slog.Warn("open the apps at login", "err", err)
		} else {
			go openAppsAtLogin(ctx, execx.OSRunner{}, session, appsMarker(cfg.DataDir), []string{orbStackApp, tailscaleApp})
		}
	}

	if checker != nil {
		checkCtx, stopCheck := context.WithCancel(ctx)
		checkDone := make(chan struct{})
		go func() { defer close(checkDone); checker.Run(checkCtx) }()
		defer func() { stopCheck(); <-checkDone }()
	}

	recoverCtx, stopRecover := context.WithCancel(ctx)
	recoverDone := make(chan struct{})
	go func() {
		defer close(recoverDone)
		backups.RunRecovery(recoverCtx, 10*time.Second)
		backups.RunAuto(recoverCtx, time.Minute)
	}()
	// Closing cancels a running backup, which starts the stopped apps again.
	defer func() { stopRecover(); <-recoverDone; backups.Close(backupCloseTimeout) }()

	exitCode := 0
	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-errc:
		cancelBase()
		fmt.Fprintln(errw, "Server error:", err)
		return 1
	case <-updated:
		slog.Info("restarting")
		exitCode = exitUpdateRestart
	case <-handedOver:
		exitCode = exitHandOver
	case <-removed: // exit code 0: launchd does not start it again
		slog.Info("MacHarbor was removed in the panel")
	case <-ctx.Done():
	}
	// Cancelling the base context ends long-lived requests (SSE streams of
	// open panel tabs), so Shutdown only waits for short in-flight requests.
	cancelBase()
	go backups.Close(backupCloseTimeout) // at the same time as the rest; waited for above
	go appLibrary.Close()
	// Hijacked console/display connections and async VM jobs are not tracked
	// by Shutdown; wait for their cleanup concurrently here.
	var shutdownWG sync.WaitGroup
	shutdownWG.Add(3)
	go func() {
		defer shutdownWG.Done()
		if !consoles.Wait(8 * time.Second) {
			slog.Warn("consoles still closing at shutdown")
		}
	}()
	go func() {
		defer shutdownWG.Done()
		if !displays.Wait(8 * time.Second) {
			slog.Warn("displays still closing at shutdown")
		}
	}()
	go func() {
		defer shutdownWG.Done()
		vmJobs.Close(8 * time.Second)
	}()
	shutdownWG.Wait()
	shCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Warn("shutdown timed out, closing connections", "err", err)
		_ = srv.Close()
	}
	if ctx.Err() != nil { // the user's own stop wins over the restart and the hand-over
		return 0
	}
	return exitCode
}

const (
	shutdownTimeout = 10 * time.Second
	// answerDelay lets the browser get its answer before the server ends.
	answerDelay = 500 * time.Millisecond
	// launchd kills a job 20 seconds after it asked it to stop.
	backupCloseTimeout = 8 * time.Second
	minConsoleIdle     = 30 * time.Second
)

// dockerSocket is where OrbStack listens.
func dockerSocket() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".orbstack", "run", "docker.sock"), err
}

// newLibrary opens the app library and cleans up what a crash has left.
func newLibrary(ctx context.Context, cfg config.Config, prov *orbstack.Provider, tasks *tasklog.Log) (*library.Manager, error) {
	socket, err := dockerSocket()
	if err != nil {
		return nil, err
	}
	m := library.New(library.Options{Dir: filepath.Join(cfg.DataDir, "library"), Engine: prov, Images: dockerapi.New(socket), Tasks: tasks})
	go m.Watch(ctx)
	return m, nil
}

// openBackups sets up backups through OrbStack's Docker socket and the
// engines of virtual machines.
func openBackups(cfg config.Config, prov *orbstack.Provider, vms []engine.VMArchiver, tasks *tasklog.Log) (*backup.Manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	socket, err := dockerSocket()
	if err != nil {
		return nil, err
	}
	return backup.New(backup.Options{
		Docker:   dockerapi.New(socket),
		Machines: prov.Machines(),
		VMs:      vms,
		HasOrbStack: func() bool {
			_, err := os.Stat(filepath.Join(home, ".orbstack"))
			return !errors.Is(err, os.ErrNotExist)
		},
		DataDir:       cfg.DataDir,
		DefaultFolder: filepath.Join(home, "MacHarbor Backups"),
		ComposeDir:    filepath.Join(cfg.DataDir, "compose"),
		Home:          home,
		Version:       version,
		Tasks:         tasks,
	})
}

// serverCert returns the TLS certificate and the mDNS name of this Mac.
func serverCert(ctx context.Context, dataDir string) (tls.Certificate, string, error) {
	hostname, _ := os.Hostname()
	mdns := netx.MDNSName(hostname, func() (string, error) {
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return netx.LocalHostName(lctx, execx.OSRunner{})
	})
	cert, err := netx.LoadOrCreateCert(filepath.Join(dataDir, "tls"), netx.CertHosts(mdns, hostname, interfaceIPs()))
	return cert, mdns, err
}

// newServerCert replaces the certificate of this Mac.
func newServerCert(dataDir, mdns string) (tls.Certificate, error) {
	hostname, _ := os.Hostname()
	return netx.NewCert(filepath.Join(dataDir, "tls"), netx.CertHosts(mdns, hostname, interfaceIPs()))
}

// displayHost is the host shown in the startup URL: the mDNS name, or
// localhost when none is known.
func displayHost(mdnsName string) string {
	if mdnsName == "" {
		return "localhost"
	}
	return mdnsName
}

// interfaceIPs returns the IPs of all network interfaces.
func interfaceIPs() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []netip.Addr
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if a, ok := netip.AddrFromSlice(ipn.IP); ok {
				ips = append(ips, a)
			}
		}
	}
	return ips
}
