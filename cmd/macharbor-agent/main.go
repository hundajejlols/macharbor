// Command macharbor-agent is the service on a Linux device that is managed from
// a MacHarbor panel on another computer. It has no web panel of its own.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/devlink"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/hoststats"
	"github.com/hundajejlols/macharbor/internal/metrics"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// version is set at build time: go build -ldflags "-X main.version=v0.1.0".
var version = "dev"

const (
	defaultDataDir = "/var/lib/macharbor-agent"
	// saveEvery is long, to spare the SD card of a Raspberry Pi.
	saveEvery = 15 * time.Minute
)

const usage = `usage: macharbor-agent <command>
commands:
  pair      show a code that connects this device with a MacHarbor panel
  unpair    stop trusting the panel; containers keep running
  status    show whether this device is paired
  run       run the service (--data-dir, --listen)
  version   print the version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil))
}

// run does one command. onListen, when set, gets the address of the service.
func run(ctx context.Context, args []string, out, errw io.Writer, onListen func(addr string)) int {
	if len(args) == 0 {
		fmt.Fprint(errw, usage)
		return 2
	}
	name := args[0]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errw)
	dir := fs.String("data-dir", defaultDataDir, "folder of the service")
	listen := fmt.Sprintf(":%d", devlink.Port)
	if name == "run" {
		fs.StringVar(&listen, "listen", listen, "address to listen on")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	var err error
	switch {
	case fs.NArg() > 0:
		fmt.Fprint(errw, usage)
		return 2
	case name == "version":
		fmt.Fprintln(out, "macharbor-agent", version)
	case name == "run":
		err = serve(ctx, *dir, listen, onListen)
	case name == "pair":
		err = pair(*dir, out)
	case name == "unpair":
		err = unpair(*dir, out)
	case name == "status":
		err = status(*dir, out)
	default:
		fmt.Fprint(errw, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, dir, listen string, onListen func(addr string)) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cert, err := devlink.Identity(dir)
	if err != nil {
		return err
	}
	st := devlink.OpenState(dir)
	if err := st.Prepare(); err != nil {
		return err
	}
	if _, _, err := st.Panel(); err != nil {
		return err
	}
	runner := execx.OSRunner{}
	prov := orbstack.NewDocker(runner, "docker", filepath.Join(dir, "compose"))
	reg := engine.NewRegistry(prov)
	sampler := hoststats.NewSampler()
	store := metrics.NewStore()
	collector := &metrics.Collector{Store: store, Host: sampler, Registry: reg, SaveEvery: saveEvery, Path: filepath.Join(dir, "metrics.json")}
	collector.LoadFile()
	consoles := api.NewConsoles()

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if err := os.WriteFile(filepath.Join(dir, portFile), []byte(port), 0o600); err != nil {
		ln.Close()
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() { collector.Run(ctx) })
	defer wg.Wait()
	defer cancel() // before the wait

	device := api.NewDevice(reg, api.DeviceOptions{
		Info:     func(ctx context.Context) api.DeviceInfo { return info(ctx, runner, prov) },
		Caller:   devlink.Caller,
		Valid:    st.Trusts,
		Host:     sampler,
		Metrics:  store,
		Tasks:    tasklog.Open(filepath.Join(dir, "tasks.json")),
		Consoles: consoles,
		// Short: whoever unpairs wants the panel out now.
		SessionCheck: 5 * time.Second,
	})
	srv := &http.Server{
		Handler:           devlink.Guard(st, devlink.PrintOf(cert.Certificate[0]), device),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		// Every scan of the network would fill the log of the device.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	local := netx.LocalPrefixes()
	// Before the handshake: nobody from outside gets even that.
	guarded := &localListener{Listener: ln, allowed: func(addr string) bool { return netx.IsLocalPeer(addr, local) }, perHost: 64}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(tls.NewListener(guarded, devlink.ServerTLS(cert, st))) }()
	slog.Info("Ready for the panel", "address", ln.Addr().String(), "version", version)
	if onListen != nil {
		onListen(ln.Addr().String())
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	sctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	consoles.Wait(5 * time.Second)
	return nil
}

// localListener drops connections from outside the local network, and those of
// a computer that has too many.
type localListener struct {
	net.Listener
	allowed func(addr string) bool
	perHost int

	mu   sync.Mutex
	open map[string]int
}

type countedConn struct {
	net.Conn
	done func()
}

func (c *countedConn) Close() error {
	c.done()
	return c.Conn.Close()
}

func (l *localListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		addr := c.RemoteAddr().String()
		host, _, _ := net.SplitHostPort(addr)
		if !l.allowed(addr) || !l.add(host, 1) {
			c.Close()
			continue
		}
		return &countedConn{Conn: c, done: sync.OnceFunc(func() { l.add(host, -1) })}, nil
	}
}

func (l *localListener) add(host string, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > 0 && l.open[host] >= l.perHost {
		return false
	}
	if l.open == nil {
		l.open = map[string]int{}
	}
	if l.open[host] += n; l.open[host] == 0 {
		delete(l.open, host)
	}
	return true
}
