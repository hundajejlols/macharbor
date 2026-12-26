package qemu

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	cdromID        = "cd0"
	startTimeout   = 15 * time.Second
	defaultGrace   = 30 * time.Second
	forceTimeout   = 5 * time.Second
	pollInterval   = 50 * time.Millisecond
	connectTimeout = time.Second
)

// Runner starts QEMU processes that outlive the daemon, and controls them.
type Runner struct {
	store     *Store
	env       func() (Env, error)
	stopGrace time.Duration // how long a guest may take to shut down

	mu       sync.Mutex
	busy     map[string]bool // VMs being started or stopped
	starting map[string]bool
	known    map[string]int // PIDs already checked to be QEMU of the VM
}

// NewRunner returns a runner for the VMs in store.
func NewRunner(store *Store, env func() (Env, error)) *Runner {
	return &Runner{store: store, env: env, stopGrace: defaultGrace, busy: map[string]bool{}, starting: map[string]bool{}, known: map[string]int{}}
}

// optPath escapes a path for a comma-separated QEMU option.
func optPath(p string) string { return strings.ReplaceAll(p, ",", ",,") }

// BuildArgv returns the command that runs a VM. It never holds a password:
// QEMU refuses VNC logins until one is set over QMP.
func BuildArgv(env Env, cfg VMConfig, p VMPaths) (bin string, args []string) {
	file := func(name string) string { return optPath(filepath.Join(p.Dir, name)) }
	args = []string{
		"-no-user-config", "-nodefaults",
		"-name", cfg.Name,
		"-machine", "virt", "-accel", "hvf", "-cpu", "host",
		"-smp", strconv.Itoa(cfg.CPU), "-m", strconv.Itoa(cfg.MemoryMB),
		"-display", "none", "-monitor", "none",
		"-drive", "if=pflash,format=raw,readonly=on,file=" + optPath(env.FirmwareCode),
		"-drive", "if=pflash,format=raw,file=" + file("efivars.fd"),
		"-drive", "if=none,id=hd,format=qcow2,file=" + file("disk.qcow2"),
		"-device", "virtio-blk-pci,drive=hd,bootindex=0",
		"-device", "virtio-gpu-pci",
		"-device", "virtio-rng-pci",
		"-device", "qemu-xhci", "-device", "usb-kbd", "-device", "usb-tablet",
		"-chardev", "socket,id=con,path=" + optPath(p.Serial) + ",server=on,wait=off",
		"-serial", "chardev:con",
		"-qmp", "unix:" + optPath(p.QMP) + ",server=on,wait=off",
		// Displays 1000-1999 are ports 6900-7899; QEMU takes the first free one.
		"-vnc", "127.0.0.1:1000,to=1999,password=on",
	}
	if cfg.ISOPath != "" {
		// The disk boots first, so an installed system wins over its installer.
		args = append(args,
			"-drive", "if=none,id=cd,media=cdrom,readonly=on,format=raw,file="+optPath(cfg.ISOPath),
			"-device", "virtio-scsi-pci,id=scsi",
			"-device", "scsi-cd,id="+cdromID+",bus=scsi.0,drive=cd,bootindex=1")
	}
	bridged := cfg.Network == "bridged"
	netdev := "user,id=net0"
	if bridged {
		netdev = "socket,id=net0,fd=3" // opened by socket_vmnet_client
	}
	args = append(args, "-netdev", netdev, "-device", "virtio-net-pci,netdev=net0,mac="+cfg.MACAddr)
	if bridged {
		return env.SocketVMNetClient, append([]string{env.bridgeSock(cfg.BridgeIf), env.QEMUBin}, args...)
	}
	return env.QEMUBin, args
}

// claim marks a VM as being changed, or fails with a conflict.
func (r *Runner) claim(name string) (release func(), err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy[name] {
		return nil, engine.Conflict("the VM is already starting or stopping")
	}
	r.busy[name] = true
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.busy, name)
		delete(r.starting, name)
	}, nil
}

// Start runs a VM in a session of its own and prepares its display.
func (r *Runner) Start(ctx context.Context, cfg VMConfig) (RunState, error) {
	release, err := r.claim(cfg.Name)
	if err != nil {
		return RunState{}, err
	}
	defer release()
	return r.start(ctx, cfg)
}

func (r *Runner) start(ctx context.Context, cfg VMConfig) (RunState, error) {
	if r.alive(cfg.Name) {
		return RunState{}, engine.Conflict("the VM is already running")
	}
	env, err := r.env()
	if err != nil {
		return RunState{}, engine.Conflict(err.Error())
	}
	r.mu.Lock()
	r.starting[cfg.Name] = true
	r.mu.Unlock()

	paths := r.store.Paths(cfg.Name)
	r.store.removeRun(cfg.Name)
	_ = os.Remove(paths.QMP)
	_ = os.Remove(paths.Serial)
	logPath := filepath.Join(paths.Dir, "qemu.log")
	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return RunState{}, err
	}
	bin, args := BuildArgv(env, cfg, paths)
	cmd := exec.Command(bin, args...) // not CommandContext: the VM outlives the request
	cmd.Dir = paths.Dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = logFile.Close()
	if err != nil {
		return RunState{}, fmt.Errorf("start QEMU: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()

	st, err := r.configure(ctx, cfg.Name, cmd.Process.Pid, paths.QMP, exited)
	if err == nil {
		return st, nil
	}
	select {
	case <-exited:
		if line := lastLine(logPath); line != "" {
			err = fmt.Errorf("QEMU stopped during startup: %s", line)
		}
	default:
		_ = cmd.Process.Kill()
		<-exited
	}
	r.store.removeRun(cfg.Name)
	return RunState{}, err
}

// configure waits for QMP, sets the VNC password and saves the run state.
func (r *Runner) configure(ctx context.Context, name string, pid int, sock string, exited <-chan struct{}) (RunState, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	var client *QMPClient
	for client == nil {
		var err error
		if client, err = DialQMP(ctx, sock); err == nil {
			break
		}
		select {
		case <-exited:
			return RunState{}, errors.New("QEMU stopped during startup")
		case <-ctx.Done():
			return RunState{}, fmt.Errorf("QEMU did not start: %w", ctx.Err())
		case <-time.After(pollInterval):
		}
	}
	defer client.Close()
	password := rand.Text()[:8] // VNC uses no more than 8 characters
	if err := client.SetVNCPassword(ctx, password); err != nil {
		return RunState{}, err
	}
	addr, err := client.VNCAddr(ctx)
	if err != nil {
		return RunState{}, err
	}
	st := RunState{PID: pid, VNCAddr: addr, VNCPassword: password, StartedAt: time.Now().UTC()}
	return st, r.store.saveRun(name, st)
}

// Stop asks the guest to shut down and ends QEMU when it does not in time.
func (r *Runner) Stop(ctx context.Context, name string) error {
	release, err := r.claim(name)
	if err != nil {
		return err
	}
	defer release()
	return r.stop(ctx, name, r.stopGrace)
}

// ShutDown asks the guest to shut down and waits until it has. It never forces:
// after limit it returns ErrStillOn, and the guest may still do so later.
func (r *Runner) ShutDown(ctx context.Context, name string, limit time.Duration) error {
	release, err := r.claim(name)
	if err != nil {
		return err
	}
	defer release()
	st, err := r.store.loadRun(name)
	if errors.Is(err, engine.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.owns(st.PID, name) {
		r.send(ctx, name, (*QMPClient).SystemPowerdown)
		if !r.waitGone(ctx, st.PID, name, limit) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return engine.ErrStillOn
		}
	}
	r.store.removeRun(name)
	return nil
}

// Kill ends a VM at once, like pulling the plug.
func (r *Runner) Kill(ctx context.Context, name string) error {
	release, err := r.claim(name)
	if err != nil {
		return err
	}
	defer release()
	return r.stop(ctx, name, 0)
}

// Restart stops a VM if it runs, and starts it with its current configuration.
func (r *Runner) Restart(ctx context.Context, cfg VMConfig) error {
	release, err := r.claim(cfg.Name)
	if err != nil {
		return err
	}
	defer release()
	if err := r.stop(ctx, cfg.Name, r.stopGrace); err != nil {
		return err
	}
	_, err = r.start(ctx, cfg)
	return err
}

// update changes the saved configuration of a VM. It holds the same claim as
// Eject, so neither can undo the other's change.
func (r *Runner) update(name string, change func(*VMConfig)) error {
	release, err := r.claim(name)
	if err != nil {
		return err
	}
	defer release()
	cfg, err := r.store.Load(name)
	if err != nil {
		return err
	}
	change(&cfg)
	return r.store.Save(cfg)
}

// Eject takes the installer disc out of a VM, running or not, for good.
func (r *Runner) Eject(ctx context.Context, name string) error {
	release, err := r.claim(name)
	if err != nil {
		return err
	}
	defer release()
	cfg, err := r.store.Load(name)
	if err != nil {
		return err
	}
	if cfg.ISOPath == "" {
		return engine.Conflict("no ISO is attached")
	}
	if r.alive(name) {
		ctx, cancel := context.WithTimeout(ctx, forceTimeout)
		defer cancel()
		c, err := r.dial(ctx, name)
		if err != nil {
			return err
		}
		defer c.Close()
		if err := c.EjectCDROM(ctx, cdromID); err != nil {
			return err
		}
	}
	cfg.ISOPath = ""
	return r.store.Save(cfg)
}

func (r *Runner) stop(ctx context.Context, name string, grace time.Duration) error {
	st, err := r.store.loadRun(name)
	if errors.Is(err, engine.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !r.owns(st.PID, name) {
		r.store.removeRun(name)
		return nil
	}
	gone := false
	if grace > 0 {
		r.send(ctx, name, (*QMPClient).SystemPowerdown)
		gone = r.waitGone(ctx, st.PID, name, grace)
	}
	if err := ctx.Err(); err != nil && !gone {
		return err
	}
	if !gone {
		r.send(ctx, name, (*QMPClient).Quit)
		gone = r.waitGone(ctx, st.PID, name, forceTimeout)
	}
	if !gone && r.owns(st.PID, name) {
		_ = syscall.Kill(st.PID, syscall.SIGTERM)
		gone = r.waitGone(ctx, st.PID, name, forceTimeout)
	}
	if !gone {
		return errors.New("QEMU does not stop")
	}
	r.store.removeRun(name)
	return nil
}

// send runs a command of a VM that is about to end.
func (r *Runner) send(ctx context.Context, name string, cmd func(*QMPClient, context.Context) error) {
	ctx, cancel := context.WithTimeout(ctx, forceTimeout)
	defer cancel()
	if c, err := r.dial(ctx, name); err == nil {
		_ = cmd(c, ctx) // QEMU may exit before it replies
		_ = c.Close()
	}
}

func (r *Runner) waitGone(ctx context.Context, pid int, name string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for r.owns(pid, name) {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(pollInterval):
		}
	}
	return true
}

func pidAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

// owns reports whether pid is the QEMU process of the VM. After a reboot a
// saved PID can belong to any other program.
func (r *Runner) owns(pid int, name string) bool {
	if !pidAlive(pid) {
		return false
	}
	out, err := exec.Command("/bin/ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	qmp, _ := r.store.Sockets(name)
	return err == nil && strings.Contains(string(out), optPath(qmp))
}

// alive reports whether QEMU runs. It is called on every refresh of the list,
// so the owner of a PID is looked up only once. It must not connect to QMP,
// which takes one client at a time.
func (r *Runner) alive(name string) bool {
	st, err := r.store.loadRun(name)
	if err != nil {
		return false
	}
	r.mu.Lock()
	known := r.known[name] == st.PID
	r.mu.Unlock()
	if known && pidAlive(st.PID) {
		return true
	}
	ok := r.owns(st.PID, name)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ok {
		r.known[name] = st.PID
	} else {
		delete(r.known, name)
	}
	return ok
}

// dial connects to QMP of a running VM. QEMU refuses connections while it
// serves another one, so it tries until ctx ends.
func (r *Runner) dial(ctx context.Context, name string) (*QMPClient, error) {
	qmp, _ := r.store.Sockets(name)
	for {
		c, err := DialQMP(ctx, qmp)
		if err == nil || !errors.Is(err, syscall.ECONNREFUSED) {
			return c, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(pollInterval):
		}
	}
}

// Status returns the state of a VM.
func (r *Runner) Status(ctx context.Context, name string) engine.State {
	r.mu.Lock()
	starting := r.starting[name]
	r.mu.Unlock()
	if starting {
		return engine.StateStarting
	}
	if !r.alive(name) {
		return engine.StateStopped
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	c, err := r.dial(ctx, name)
	if err != nil {
		return engine.StateRunning // QMP serves one client at a time and is busy
	}
	defer c.Close()
	st, err := c.QueryStatus(ctx)
	if err != nil {
		return engine.StateRunning
	}
	return st
}

// Display returns the VNC endpoint of a running VM.
func (r *Runner) Display(ctx context.Context, name string) (engine.DisplaySpec, error) {
	st, err := r.store.loadRun(name)
	if err != nil {
		return engine.DisplaySpec{}, err
	}
	if !r.alive(name) {
		return engine.DisplaySpec{}, engine.ErrNotFound
	}
	return engine.DisplaySpec{Addr: st.VNCAddr, Password: st.VNCPassword}, nil
}

func lastLine(path string) string {
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
