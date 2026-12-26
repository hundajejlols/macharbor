package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

type fakeISOProvider struct {
	fakeVMProvider
	saved, deleted, ejected, autoStart string
	size                               int64
	saveErr                            error
}

func (f *fakeISOProvider) Name() string { return "qemu" }
func (f *fakeISOProvider) ISOs() ([]engine.ISOInfo, error) {
	return []engine.ISOInfo{{Name: "a.iso", Size: 3}}, nil
}
func (f *fakeISOProvider) SaveISO(name string, r io.Reader, size int64) (engine.ISOInfo, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		f.saveErr = err
		return engine.ISOInfo{}, err
	}
	if strings.Contains(name, "/") {
		return engine.ISOInfo{}, engine.Invalid("bad name")
	}
	f.saved, f.size = name+"="+string(b), size
	return engine.ISOInfo{Name: name, Size: int64(len(b))}, nil
}
func (f *fakeISOProvider) DeleteISO(name string) error {
	if strings.Contains(name, "/") {
		return engine.ErrNotFound
	}
	f.deleted = name
	return nil
}
func (f *fakeISOProvider) EjectISO(_ context.Context, id string) error { f.ejected = id; return nil }

func TestISOEndpointsAndEject(t *testing.T) {
	p := &fakeISOProvider{}
	srv := newTestServer(t, engine.NewRegistry(&fake{avail: true}, p))
	for _, tc := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/api/vms/isos", "", 200, `[{"name":"a.iso","size":3,`},
		{"POST", "/api/vms/isos?name=b.iso", "data", 201, `"name":"b.iso"`},
		{"POST", "/api/vms/isos?name=..%2Fevil.iso", "data", 400, "bad name"},
		{"DELETE", "/api/vms/isos/..%2Fevil.iso", "", 404, ""},
		{"DELETE", "/api/vms/isos/b.iso", "", 204, ""},
		{"POST", "/api/workloads/qemu/vm/test/eject-iso", "", 204, ""},
	} {
		rec := srv.do(tc.method, tc.path, tc.body)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if p.saved != "b.iso=data" || p.size != 4 || p.deleted != "b.iso" || p.ejected != "qemu/vm/test" {
		t.Fatalf("provider got %q %d %q %q", p.saved, p.size, p.deleted, p.ejected)
	}
}

func TestISOEndpointsWithoutALibrary(t *testing.T) {
	srv := newTestServer(t, engine.NewRegistry(&fakeVMProvider{}))
	if rec := srv.do("GET", "/api/vms/isos", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("list = %d %s", rec.Code, rec.Body)
	}
	if rec := srv.do("POST", "/api/vms/isos?name=a.iso", "x"); rec.Code != http.StatusNotImplemented {
		t.Errorf("upload = %d", rec.Code)
	}
	if rec := srv.do("POST", "/api/workloads/tart/vm/x/eject-iso", ""); rec.Code != http.StatusNotImplemented {
		t.Errorf("eject = %d", rec.Code)
	}
}

// The server cuts requests off after its ReadTimeout; a large upload takes longer.
func TestISOUploadOutlivesTheReadTimeout(t *testing.T) {
	p := &fakeISOProvider{}
	srv := newTestServer(t, engine.NewRegistry(p))
	hs := httptest.NewUnstartedServer(srv.h)
	hs.Config.ReadTimeout = 200 * time.Millisecond
	hs.Start()
	defer hs.Close()

	body, w := io.Pipe()
	go func() {
		for range 5 {
			io.WriteString(w, "x")
			time.Sleep(100 * time.Millisecond)
		}
		w.Close()
	}()
	req, _ := http.NewRequest("POST", hs.URL+"/api/vms/isos?name=a.iso", body)
	req.AddCookie(srv.cookie)
	req.Header.Set("X-CSRF-Token", srv.csrf)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var ne net.Error
	if resp.StatusCode != 201 || errors.As(p.saveErr, &ne) || p.saved != "a.iso=xxxxx" {
		t.Fatalf("status %d, saved %q, err %v", resp.StatusCode, p.saved, p.saveErr)
	}
}

func (f *fakeISOProvider) SetAutoStart(_ context.Context, id string, on bool) error {
	f.autoStart = fmt.Sprint(id, on)
	return nil
}
func (f *fakeISOProvider) AutoStart(context.Context, engine.StartRecorder) {}

func TestSetAutoStart(t *testing.T) {
	p := &fakeISOProvider{}
	srv := newTestServer(t, engine.NewRegistry(&fake{avail: true}, p))
	if rec := srv.do("PUT", "/api/workloads/qemu/vm/test/autostart", `{"enabled":true}`); rec.Code != 204 || p.autoStart != "qemu/vm/testtrue" {
		t.Errorf("PUT = %d %s, provider got %q", rec.Code, rec.Body, p.autoStart)
	}
	if rec := srv.do("PUT", "/api/workloads/qemu/vm/test/autostart", `{}`); rec.Code != 400 {
		t.Errorf("without a value = %d", rec.Code)
	}
	if rec := srv.do("PUT", "/api/workloads/orbstack/container/x/autostart", `{"enabled":true}`); rec.Code != 501 {
		t.Errorf("container = %d", rec.Code)
	}
}
