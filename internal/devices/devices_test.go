package devices

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/devlink"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

func init() {
	retryFirst, retryMax, infoPause = 20*time.Millisecond, 50*time.Millisecond, 20*time.Millisecond
}

// box is a device with the real pairing and made-up answers.
type box struct {
	t     *testing.T
	st    *devlink.State
	cert  tls.Certificate
	addr  string
	srv   *http.Server
	list  atomic.Pointer[string]
	hosts atomic.Int64
	info  atomic.Pointer[Info]
}

func workload(name string) string {
	return fmt.Sprintf(`{"id":"docker/container/%s","name":%q,"kind":"container","engine":"docker","state":"running"}`, name, name)
}

func newBox(t *testing.T, workloads ...string) *box {
	t.Helper()
	cert, err := devlink.Identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &box{t: t, st: devlink.OpenState(t.TempDir()), cert: cert}
	b.info.Store(&Info{Protocol: 1, Name: "pi", Arch: "arm64", Docker: engine.EngineStatus{Engine: "docker", Available: true}})
	b.setList(workloads...)
	b.on("127.0.0.1:0")
	t.Cleanup(func() { b.srv.Close() })
	return b
}

func (b *box) setList(workloads ...string) {
	s := `{"engines":[{"engine":"docker","available":true}],"workloads":[` + strings.Join(workloads, ",") + `]}`
	b.list.Store(&s)
}

func (b *box) on(addr string) {
	b.t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/device", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(b.info.Load())
	})
	mux.HandleFunc("GET /api/workloads", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, *b.list.Load()) })
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		for b.st.Trusts(devlink.Caller(r)) {
			fmt.Fprintf(w, "event: host\ndata: {\"uptime\":%d}\n\n: ping\n\nevent: workloads\ndata: %s\n\n", b.hosts.Add(1), *b.list.Load())
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	var ln net.Listener
	wait(b.t, "the port", func() (err2 bool) {
		var err error
		ln, err = tls.Listen("tcp", addr, devlink.ServerTLS(b.cert, b.st))
		return err == nil
	})
	b.addr = ln.Addr().String()
	b.srv = &http.Server{Handler: devlink.Guard(b.st, devlink.PrintOf(b.cert.Certificate[0]), mux), ErrorLog: log.New(io.Discard, "", 0)}
	go b.srv.Serve(ln)
}

func (b *box) code() string {
	b.t.Helper()
	c, err := b.st.OpenCode()
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("waited too long for", what)
}

func open(t *testing.T, dir string, ids *vmid.Store) *Manager {
	t.Helper()
	m, err := Open(dir, ids)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func add(t *testing.T, m *Manager, b *box) State {
	t.Helper()
	d, err := m.Add(t.Context(), b.addr, b.code())
	if err != nil {
		t.Fatal(err)
	}
	waitLink(t, m, d.ID, Online)
	wait(t, "the list", func() bool { d, _ = m.Get(d.ID); return d.Listed != nil && d.Host != nil })
	return d
}

func waitLink(t *testing.T, m *Manager, id string, want Link) {
	t.Helper()
	wait(t, string(want), func() bool { d, _ := m.Get(id); return d.Link == want })
}

func TestAddFollowAndReopen(t *testing.T) {
	ids, dir := vmid.NewMemory(), filepath.Join(t.TempDir(), "devices")
	_ = ids.Assign([]engine.Workload{{Engine: "orbstack", Kind: engine.KindContainer, Name: "uptime"}})
	b := newBox(t, workload("uptime"), workload("dns"))
	m := open(t, dir, ids)
	d := add(t, m, b)
	if d.Name != "pi" || d.Info.Arch != "arm64" || len(d.Workloads) != 2 || d.Since != nil {
		t.Fatalf("%+v", d)
	}
	// The same name on the Mac has a number of its own.
	if n := []int{d.Workloads[0].VMID, d.Workloads[1].VMID}; n[0] != 102 || n[1] != 101 || d.Workloads[0].Engine != "docker" {
		t.Error("numbers", n)
	}
	m.Close()
	if fi, err := os.Stat(filepath.Join(dir, "devices.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error(fi, err)
	}
	m = open(t, dir, ids)
	waitLink(t, m, d.ID, Online)
}

func TestOnlyListsWhatADeviceHas(t *testing.T) {
	b := newBox(t, workload("ok"),
		`{"id":"orbstack/container/x","name":"x","kind":"container","engine":"orbstack"}`,
		`{"id":"docker/container/y","name":"y","kind":"vm","engine":"docker"}`)
	d := add(t, open(t, t.TempDir(), nil), b)
	if len(d.Workloads) != 1 || d.Workloads[0].Name != "ok" {
		t.Errorf("%+v", d.Workloads)
	}
}

func TestOfflineKeepsTheListAndComesBack(t *testing.T) {
	b := newBox(t, workload("a"))
	m := open(t, t.TempDir(), nil)
	d := add(t, m, b)
	b.srv.Close()
	waitLink(t, m, d.ID, Offline)
	off, _ := m.Get(d.ID)
	if off.Since == nil || off.Host != nil || len(off.Workloads) != 1 {
		t.Errorf("%+v", off)
	}
	time.Sleep(100 * time.Millisecond) // more attempts do not move the time
	if again, _ := m.Get(d.ID); !again.Since.Equal(*off.Since) {
		t.Error("the time moved")
	}
	if _, err := m.Do(t.Context(), d.ID, "GET", "/api/device", nil, nil); !errors.Is(err, ErrNoAnswer) {
		t.Error(err)
	}
	b.on(b.addr)
	waitLink(t, m, d.ID, Online)
	if on, _ := m.Get(d.ID); on.Since != nil {
		t.Error("still has a time")
	}
}

func TestUnpairedOnTheDevice(t *testing.T) {
	b := newBox(t, workload("a"))
	m := open(t, t.TempDir(), nil)
	d := add(t, m, b)
	if err := b.st.Forget(); err != nil {
		t.Fatal(err)
	}
	waitLink(t, m, d.ID, Refused)
	// A new code brings it back under the same ID and name.
	if err := m.Change(t.Context(), d.ID, "attic", b.addr); err != nil {
		t.Fatal(err)
	}
	again, err := m.Add(t.Context(), b.addr, b.code())
	if err != nil || again.ID != d.ID || again.Name != "attic" {
		t.Fatal(again, err)
	}
	waitLink(t, m, d.ID, Online)
	if l, _ := m.List(); len(l) != 1 {
		t.Error("listed twice")
	}
}

func TestAddErrors(t *testing.T) {
	b := newBox(t)
	dir := t.TempDir()
	m := open(t, dir, nil)
	code := b.code()
	for _, tt := range []struct {
		addr, code string
		want       error
	}{
		{"not an address!", code, ErrAddress},
		{"127.0.0.1:1", code, ErrNoAnswer},
		{b.addr, "nonsense", ErrCode},
		{b.addr, "0000-0000-0000-0000", ErrCode},
	} {
		if _, err := m.Add(t.Context(), tt.addr, tt.code); !errors.Is(err, tt.want) {
			t.Errorf("%s %s: %v", tt.addr, tt.code, err)
		}
	}
	if l, _ := m.List(); len(l) != 0 {
		t.Error(l)
	}
	// What cannot be saved is not left half paired.
	if err := os.Mkdir(filepath.Join(dir, "devices.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(t.Context(), b.addr, code); err == nil {
		t.Error("added without a file")
	}
	if _, paired, _ := b.st.Panel(); paired {
		t.Error("the device still trusts this panel")
	}
}

func TestChange(t *testing.T) {
	m := open(t, t.TempDir(), nil)
	b, other := newBox(t, workload("a")), newBox(t)
	d, d2 := add(t, m, b), add(t, m, other)
	if d2.Name != "pi 2" {
		t.Error(d2.Name)
	}
	var ne NameError
	for _, name := range []string{"", "PI 2", strings.Repeat("x", 41), "a\nb"} {
		if err := m.Change(t.Context(), d.ID, name, b.addr); !errors.As(err, &ne) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if err := m.Change(t.Context(), d.ID, "pi", other.addr); !errors.Is(err, ErrRefused) {
		t.Error("another device:", err)
	}
	if err := m.Change(t.Context(), d.ID, "pi", "127.0.0.1:1"); !errors.Is(err, ErrNoAnswer) {
		t.Error("nobody:", err)
	}
	if got, _ := m.Get(d.ID); got.Link != Online || got.Address != b.addr {
		t.Errorf("a refused change did something: %+v", got)
	}
	// The same device on another port.
	b.srv.Close()
	b.on("127.0.0.1:0")
	if err := m.Change(t.Context(), d.ID, "attic", b.addr); err != nil {
		t.Fatal(err)
	}
	waitLink(t, m, d.ID, Online)
	if got, _ := m.Get(d.ID); got.Name != "attic" || got.Address != b.addr {
		t.Errorf("%+v", got)
	}
}

func TestRemove(t *testing.T) {
	ids, dir := vmid.NewMemory(), t.TempDir()
	m := open(t, dir, ids)
	b, off := newBox(t, workload("a")), newBox(t)
	d, d2 := add(t, m, b), add(t, m, off)
	told, err := m.Remove(t.Context(), d.ID)
	if _, paired, _ := b.st.Panel(); !told || err != nil || paired {
		t.Error(told, err, paired)
	}
	if _, ok := ids.Lookup(numberKey(d.ID, d.Workloads[0])); ok {
		t.Error("the number is still there")
	}
	off.srv.Close()
	waitLink(t, m, d2.ID, Offline)
	if told, err := m.Remove(t.Context(), d2.ID); told || err != nil {
		t.Error(told, err)
	}
	if _, err := m.Remove(t.Context(), d2.ID); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if l, _ := open(t, dir, ids).List(); len(l) != 0 {
		t.Error(l)
	}
}

func TestRevisionIgnoresReadings(t *testing.T) {
	b := newBox(t)
	m := open(t, t.TempDir(), nil)
	d := add(t, m, b)
	ch, stop := m.Watch()
	defer stop()
	dev := m.find(d.ID)
	_, before := m.List()
	// Only readings: no new number, but a signal.
	dev.stop()
	<-dev.done
	for len(ch) > 0 {
		<-ch
	}
	_, before = m.List()
	m.setHost(dev, nil)
	if _, rev := m.List(); rev != before || len(ch) != 1 {
		t.Error(before, rev, len(ch))
	}
	if err := m.Retry(d.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRetryDoesNotWait(t *testing.T) {
	first, last := retryFirst, retryMax
	retryFirst, retryMax = time.Hour, time.Hour
	defer func() { retryFirst, retryMax = first, last }()
	b := newBox(t)
	m := open(t, t.TempDir(), nil)
	d := add(t, m, b)
	b.srv.Close()
	waitLink(t, m, d.ID, Offline)
	b.on(b.addr)
	if err := m.Retry(d.ID); err != nil {
		t.Fatal(err)
	}
	waitLink(t, m, d.ID, Online)
	m.Close()
}

func TestNoManager(t *testing.T) {
	var m *Manager
	if l, _ := m.List(); l == nil || len(l) != 0 {
		t.Error(l)
	}
	if _, err := m.Remove(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	_, stop := m.Watch()
	stop()
	m.Close()
}

// A device decides what is in its list. Nothing there may lead the browser to
// an object on the Mac, or break the page.
func TestOnlyCleanObjectsOfADevice(t *testing.T) {
	up := "docker/container/../../../../../workloads/orbstack/container/a"
	b := newBox(t, workload("good"), workload("good"),
		fmt.Sprintf(`{"id":%q,"name":"a","kind":"container","engine":"docker","state":"running"}`, up),
		`{"id":"docker/container/b","name":"../b","kind":"container","engine":"docker"}`,
		`{"id":"docker/container/c","name":"c","composeProject":"..","kind":"container","engine":"docker"}`,
		`{"id":"docker/container/..","name":"d","kind":"container","engine":"docker"}`)
	d := add(t, open(t, t.TempDir(), vmid.NewMemory()), b)
	if len(d.Workloads) != 1 || d.Workloads[0].Name != "good" {
		t.Fatalf("%+v", d.Workloads)
	}
}

func TestInfoIsReadAgainWhenDockerStarts(t *testing.T) {
	b := newBox(t)
	b.info.Store(&Info{Protocol: 1, Name: "pi"}) // no Docker yet
	m := open(t, t.TempDir(), nil)
	d := add(t, m, b)
	b.info.Store(&Info{Protocol: 1, Name: "pi", MemoryMeasured: true, Compose: true, Docker: engine.EngineStatus{Available: true}})
	wait(t, "the new info", func() bool { d, _ = m.Get(d.ID); return d.Info.MemoryMeasured && d.Info.Compose })
}
