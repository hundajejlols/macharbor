// Package devices keeps the Linux devices that were paired with this panel, and
// one open connection to each, which tells what happens on it.
package devices

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/devlink"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/hoststats"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

// Protocol grows when a panel can no longer use an older service.
const Protocol = 1

// Info is what the service on a device tells about it.
type Info struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	Name     string `json:"name"`
	System   string `json:"system"` // e.g. "Debian GNU/Linux 13 (trixie)"
	Arch     string `json:"arch"`   // as Docker names it: arm64, amd64
	// MemoryMeasured is false when the system does not count the memory of
	// containers; Docker then reports none.
	MemoryMeasured bool                `json:"memoryMeasured"`
	Docker         engine.EngineStatus `json:"docker"`
	Compose        bool                `json:"compose"` // a separate package on some systems
}

// Link is how the connection to a device is.
type Link string

const (
	Connecting Link = "connecting"
	Online     Link = "online"
	Offline    Link = "offline"
	Refused    Link = "refused" // it does not trust this panel any more, or is another device
)

// State is a device as the panel shows it.
type State struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Address string     `json:"address"` // without the port, unless it is another one
	Link    Link       `json:"link"`
	Since   *time.Time `json:"since,omitempty"` // not online since
	Blocked bool       `json:"blocked"`         // see func Blocked
	Info    *Info      `json:"info,omitempty"`
	// The last known list, and when it came; nil when there is none yet.
	Engines   []engine.EngineStatus `json:"engines"`
	Workloads []engine.Workload     `json:"workloads"`
	Listed    *time.Time            `json:"listed,omitempty"`

	Host *hoststats.Snapshot `json:"host,omitempty"`
}

var (
	ErrNotFound = errors.New("no such device")
	ErrNoAnswer = devlink.ErrNoAnswer
	ErrCode     = devlink.ErrCode
	ErrAddress  = errors.New("not an address")
	// ErrRefused: the device answers, but it is not ours.
	ErrRefused = errors.New("the device does not trust this panel")
)

// NameError says what is wrong with a name.
type NameError string

func (e NameError) Error() string { return string(e) }

const (
	maxName   = 40
	maxAnswer = 16 << 20
	maxEvent  = 8 << 20
	infoWait  = 15 * time.Second
	// quiet is how long a device may say nothing; it samples every 2 s.
	quiet = 25 * time.Second
)

// Times between two attempts; variables for tests.
var (
	retryFirst, retryMax = 2 * time.Second, 15 * time.Second
	infoPause            = 30 * time.Second
)

type saved struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Address string        `json:"address"` // host:port
	Print   devlink.Print `json:"print"`
}

type device struct {
	saved
	client *http.Client
	stop   context.CancelFunc
	done   chan struct{}
	state  State // the slices in it are replaced, never changed
}

// Manager holds the paired devices. A nil Manager has none.
type Manager struct {
	dir   string
	vmids *vmid.Store
	adds  sync.Mutex // one at a time: Add, Change, Remove

	mu       sync.Mutex
	panel    *tls.Certificate
	list     []*device
	rev      int64 // of everything but Host
	closed   bool
	watchers map[chan struct{}]bool
}

// Open reads the devices of dir and connects to them.
func Open(dir string, vmids *vmid.Store) (*Manager, error) {
	m := &Manager{dir: dir, vmids: vmids, rev: 1, watchers: map[chan struct{}]bool{}}
	raw, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	var list []saved
	if err == nil {
		err = json.Unmarshal(raw, &list)
	}
	if err != nil {
		return nil, fmt.Errorf("devices: %w", err)
	}
	if len(list) == 0 {
		return m, nil
	}
	if err := m.identity(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range list {
		m.startLocked(&device{saved: s})
	}
	return m, nil
}

func (m *Manager) file() string { return filepath.Join(m.dir, "devices.json") }

// identity reads the certificate of this panel, or makes it for the first device.
func (m *Manager) identity() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.panel != nil {
		return nil
	}
	c, err := devlink.Identity(m.dir)
	if err == nil {
		m.panel = &c
	}
	return err
}

// Close ends all connections.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	list := slices.Clone(m.list)
	m.mu.Unlock()
	for _, d := range list {
		d.stop()
	}
	for _, d := range list {
		<-d.done
	}
}

// startLocked begins to follow d, which may be a changed device.
func (m *Manager) startLocked(d *device) {
	d.client = devlink.Client(*m.panel, d.Print)
	d.state.ID, d.state.Name, d.state.Address = d.ID, d.Name, shortAddress(d.Address)
	d.state.Link = Connecting
	if d.state.Workloads == nil {
		d.state.Workloads, d.state.Engines = []engine.Workload{}, []engine.EngineStatus{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.stop, d.done = cancel, make(chan struct{})
	if i := slices.IndexFunc(m.list, func(x *device) bool { return x.ID == d.ID }); i >= 0 {
		m.list[i] = d
	} else {
		m.list = append(m.list, d)
	}
	m.changedLocked()
	if m.closed {
		cancel()
	}
	go func() { defer close(d.done); m.follow(ctx, d) }()
}

func shortAddress(addr string) string {
	if host, port, err := net.SplitHostPort(addr); err == nil && port == fmt.Sprint(devlink.Port) {
		return host
	}
	return addr
}

func (m *Manager) find(id string) *device {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.list {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// Get returns one device.
func (m *Manager) Get(id string) (State, bool) {
	d := m.find(id)
	if d == nil {
		return State{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return d.state, true
}

// List returns the devices in the order they were added, and a number that
// grows with every change except new readings in Host.
func (m *Manager) List() ([]State, int64) {
	out := []State{}
	if m == nil {
		return out, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.list {
		out = append(out, d.state)
	}
	return out, m.rev
}

// Watch returns a channel that gets a value after changes, and a function that
// ends it. Changes while nobody reads count as one.
func (m *Manager) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	if m == nil {
		return ch, func() {}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watchers[ch] = true
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.watchers, ch)
	}
}

func (m *Manager) tellLocked() {
	for ch := range m.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) changedLocked() {
	m.rev++
	m.tellLocked()
}

// update changes the state of d, unless another connection has replaced it.
func (m *Manager) update(d *device, fn func(*State)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.list, d) {
		fn(&d.state)
		m.changedLocked()
	}
}

// Add pairs with the device at address. A device that is already in the list
// keeps its entry and its name.
func (m *Manager) Add(ctx context.Context, address, code string) (State, error) {
	m.adds.Lock()
	defer m.adds.Unlock()
	addr, err := devlink.Address(address)
	if err != nil {
		return State{}, ErrAddress
	}
	if err := m.identity(); err != nil {
		return State{}, err
	}
	print, err := devlink.Pair(ctx, addr, *m.panel, code)
	if err != nil {
		return State{}, err
	}
	// From here on the device trusts this panel, whatever becomes of ctx.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), infoWait)
	defer cancel()
	client := devlink.Client(*m.panel, print)
	defer client.CloseIdleConnections()
	info, err := readInfo(ctx, client, addr)
	if err != nil {
		unpair(ctx, client, addr)
		return State{}, err
	}

	m.mu.Lock()
	var old *device
	for _, d := range m.list {
		if d.Print == print {
			old = d
		}
	}
	m.mu.Unlock()
	d := &device{saved: saved{ID: newID(), Name: m.freeName(info.Name), Address: addr, Print: print}}
	if old != nil {
		d.ID, d.Name = old.ID, old.Name
	}
	d.state.Info = &info
	if err := m.replace(old, d); err != nil {
		unpair(ctx, client, addr)
		return State{}, err
	}
	st, _ := m.Get(d.ID)
	return st, nil
}

// replace saves the list with d instead of old and then follows d. Without d,
// old is gone.
func (m *Manager) replace(old, d *device) error {
	m.mu.Lock()
	list := []saved{}
	for _, x := range m.list {
		if x != old {
			list = append(list, x.saved)
		} else if d != nil {
			list = append(list, d.saved)
		}
	}
	m.mu.Unlock()
	if old == nil {
		list = append(list, d.saved)
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := auth.WriteFileAtomic(m.file(), raw); err != nil {
		return fmt.Errorf("devices: %w", err)
	}
	if old != nil {
		old.stop()
		<-old.done
		old.client.CloseIdleConnections()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d != nil {
		m.startLocked(d)
		return nil
	}
	m.list = slices.DeleteFunc(m.list, func(x *device) bool { return x == old })
	m.changedLocked()
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// freeName is the name that the device has, with a number if it is taken.
func (m *Manager) freeName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name))
	if r := []rune(name); len(r) > maxName-4 {
		name = string(r[:maxName-4])
	}
	if name == "" {
		name = "device"
	}
	for i, try := 2, name; ; i++ {
		if m.checkName("", try) == nil {
			return try
		}
		try = fmt.Sprintf("%s %d", name, i)
	}
}

func (m *Manager) checkName(id, name string) error {
	if name == "" || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return NameError(fmt.Sprintf("Enter a name of 1 to %d characters.", maxName))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.list {
		if d.ID != id && strings.EqualFold(d.Name, name) {
			return NameError("There is already a device with this name.")
		}
	}
	return nil
}

// Change gives a device another name or address. At a new address the same
// device must answer.
func (m *Manager) Change(ctx context.Context, id, name, address string) error {
	if m == nil {
		return ErrNotFound
	}
	m.adds.Lock()
	defer m.adds.Unlock()
	old := m.find(id)
	if old == nil {
		return ErrNotFound
	}
	name = strings.TrimSpace(name)
	if err := m.checkName(id, name); err != nil {
		return err
	}
	addr, err := devlink.Address(address)
	if err != nil {
		return ErrAddress
	}
	if addr == old.Address {
		if name == old.Name {
			return nil
		}
		// The connection stays as it is.
		m.mu.Lock()
		was := old.Name
		old.Name = name
		m.mu.Unlock()
		if err := m.save(); err != nil {
			m.mu.Lock()
			old.Name = was
			m.mu.Unlock()
			return err
		}
		m.update(old, func(s *State) { s.Name = name })
		return nil
	}
	ictx, cancel := context.WithTimeout(ctx, infoWait)
	defer cancel()
	if _, err := readInfo(ictx, old.client, addr); err != nil {
		return err
	}
	st, _ := m.Get(id)
	d := &device{saved: old.saved, state: st}
	d.Name, d.Address = name, addr
	return m.replace(old, d)
}

func (m *Manager) save() error {
	m.mu.Lock()
	list := []saved{}
	for _, d := range m.list {
		list = append(list, d.saved)
	}
	m.mu.Unlock()
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(m.file(), raw)
}

// Remove forgets a device. told is false when the device could not be reached:
// then it still trusts this panel.
func (m *Manager) Remove(ctx context.Context, id string) (told bool, err error) {
	if m == nil {
		return false, ErrNotFound
	}
	m.adds.Lock()
	defer m.adds.Unlock()
	old := m.find(id)
	if old == nil {
		return false, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, infoWait)
	defer cancel()
	told = unpair(ctx, old.client, old.Address)
	if err := m.replace(old, nil); err != nil {
		return told, err
	}
	if m.vmids != nil {
		if err := m.vmids.DeletePrefix(vmidPrefix(id)); err != nil {
			slog.Error("devices: forget numbers", "err", err)
		}
	}
	return told, nil
}

// Retry connects now instead of at the next attempt.
func (m *Manager) Retry(id string) error {
	if m == nil {
		return ErrNotFound
	}
	m.adds.Lock()
	defer m.adds.Unlock()
	old := m.find(id)
	if old == nil {
		return ErrNotFound
	}
	if st, _ := m.Get(id); st.Link == Online {
		return nil
	}
	old.stop()
	<-old.done
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startLocked(&device{saved: old.saved, state: old.state})
	return nil
}

func unpair(ctx context.Context, c *http.Client, addr string) bool {
	resp, err := do(ctx, c, addr, http.MethodDelete, devlink.PairPath, nil, nil)
	if err != nil {
		return errors.Is(err, ErrRefused) // it has forgotten this panel before
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

func readInfo(ctx context.Context, c *http.Client, addr string) (Info, error) {
	var info Info
	err := getJSON(ctx, c, addr, "/api/device", &info)
	return info, err
}

func getJSON(ctx context.Context, c *http.Client, addr, path string, v any) error {
	resp, err := do(ctx, c, addr, http.MethodGet, path, nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the device answered with status %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(v)
}

// do sends a request to a device. Errors match ErrRefused or ErrNoAnswer.
func do(ctx context.Context, c *http.Client, addr, method, path string, header http.Header, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://"+addr+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, Explain(err)
	}
	if resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, ErrRefused
	}
	return resp, nil
}

// Blocked says if macOS refused the connection: a program needs a permission
// for the local network. A device that is off does not answer at all instead.
func Blocked(err error) bool { return errors.Is(err, syscall.EHOSTUNREACH) }

// Explain adds ErrRefused or ErrNoAnswer to an error of a connection.
func Explain(err error) error {
	var op *net.OpError
	if errors.Is(err, devlink.ErrOtherDevice) || errors.As(err, &op) && op.Op == "remote error" {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return fmt.Errorf("%w: %w", ErrNoAnswer, err)
}

// Do sends a request to a device. The caller closes the body of the answer.
func (m *Manager) Do(ctx context.Context, id, method, path string, header http.Header, body []byte) (*http.Response, error) {
	d := m.find(id)
	if d == nil {
		return nil, ErrNotFound
	}
	return do(ctx, d.client, d.Address, method, path, header, body)
}

// Dialer is what a WebSocket to a device needs.
func (m *Manager) Dialer(id string) (c *http.Client, addr string, err error) {
	d := m.find(id)
	if d == nil {
		return nil, "", ErrNotFound
	}
	return d.client, d.Address, nil
}
