package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/vmid"
	"github.com/hundajejlols/macharbor/internal/vmjob"
)

type fakeVMProvider struct {
	mu      sync.Mutex
	ws      []engine.Workload
	info    engine.VMEngineInfo
	removed []string

	createFn func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error)
}

func (f *fakeVMProvider) Name() string { return "tart" }

func (f *fakeVMProvider) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: "tart", Available: true}
}

func (f *fakeVMProvider) List(context.Context) ([]engine.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]engine.Workload, len(f.ws))
	copy(out, f.ws)
	return out, nil
}

func (f *fakeVMProvider) Start(context.Context, string) error   { return nil }
func (f *fakeVMProvider) Stop(context.Context, string) error    { return nil }
func (f *fakeVMProvider) Restart(context.Context, string) error { return nil }
func (f *fakeVMProvider) Remove(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	kept := f.ws[:0]
	for _, w := range f.ws {
		if w.ID != id {
			kept = append(kept, w)
		}
	}
	f.ws = kept
	return nil
}
func (f *fakeVMProvider) Logs(context.Context, string, int) ([]byte, error) { return nil, nil }

func (f *fakeVMProvider) VMInfo(context.Context) engine.VMEngineInfo {
	return f.info
}

func (f *fakeVMProvider) CreateVM(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
	if f.createFn != nil {
		return f.createFn(ctx, spec, onProgress)
	}
	return "tart/vm/" + spec.Name, nil
}

func waitForVMJobState(t *testing.T, srv *tsrv, wantState string) vmjob.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rec := srv.do("GET", "/api/vms/jobs", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/vms/jobs status = %d %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Job *vmjob.Job `json:"job"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal jobs: %v", err)
		}
		if resp.Job != nil && resp.Job.State == wantState {
			return *resp.Job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job state %q", wantState)
	return vmjob.Job{}
}

func TestVMEnginesEmptyWhenNoneRegistered(t *testing.T) {
	srv := newTestServer(t, engine.NewRegistry(&fake{avail: true}))
	rec := srv.do("GET", "/api/vms/engines", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("body = %q, want []", rec.Body.String())
	}
}

func TestVMEnginesAndAsyncCreate(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	blockNext := true

	prov := &fakeVMProvider{
		info: engine.VMEngineInfo{
			Engine:           "tart",
			Label:            "Tart",
			Available:        true,
			AllowCustom:      true,
			SupportsBridge:   true,
			BridgeInterfaces: []string{"en0"},
			Presets: []engine.VMPreset{
				{
					ID:              "ubuntu",
					Label:           "Ubuntu",
					OS:              "linux",
					Source:          "ghcr.io/cirruslabs/ubuntu:latest",
					DefaultCPU:      2,
					DefaultMemoryMB: 4096,
					DefaultDiskGB:   20,
				},
			},
		},
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			mu.Lock()
			block := blockNext
			mu.Unlock()
			onProgress("cloning", 25)
			if block {
				close(started)
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-release:
				}
			}
			onProgress("ready", 100)
			return "tart/vm/" + spec.Name, nil
		},
	}

	reg := engine.NewRegistry(prov)
	jobs := vmjob.New(reg)
	t.Cleanup(func() { jobs.Close(time.Second) })

	srv := newTestServerOpts(t, reg, func(o *Options) {
		o.VMJobs = jobs
	})

	// 1. GET /api/vms/engines returns engine metadata and bridge interfaces.
	rec := srv.do("GET", "/api/vms/engines", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/vms/engines status = %d %s", rec.Code, rec.Body.String())
	}
	var engines []engine.VMEngineInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &engines); err != nil {
		t.Fatalf("unmarshal engines: %v", err)
	}
	if len(engines) != 1 || engines[0].Engine != "tart" || !engines[0].Available {
		t.Fatalf("unexpected engines: %+v", engines)
	}
	if len(engines[0].BridgeInterfaces) != 1 || engines[0].BridgeInterfaces[0] != "en0" {
		t.Fatalf("bridgeInterfaces = %v, want [en0]", engines[0].BridgeInterfaces)
	}

	// 2. GET /api/vms/jobs before any job starts returns {"job":null}.
	rec = srv.do("GET", "/api/vms/jobs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/vms/jobs status = %d", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"job":null}` {
		t.Fatalf("initial jobs body = %q, want {\"job\":null}", rec.Body.String())
	}

	// 3. Invalid request bodies return 400.
	if rec := srv.do("POST", "/api/vms", `{"engine":"tart","bogus":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, want 400", rec.Code)
	}
	if rec := srv.do("POST", "/api/vms", `{"engine":"unknown","name":"mhbtest-vm"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown engine status = %d, want 400", rec.Code)
	}

	// 4. POST /api/vms returns 202 Accepted with running Job.
	rec = srv.do("POST", "/api/vms", `{"engine":"tart","name":"mhbtest-vm","preset":"ubuntu","cpu":2,"memoryMB":4096,"diskGB":20}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/vms status = %d %s, want 202", rec.Code, rec.Body.String())
	}
	var firstJob vmjob.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &firstJob); err != nil {
		t.Fatalf("unmarshal created job: %v", err)
	}
	if firstJob.ID == "" || firstJob.Engine != "tart" || firstJob.Name != "mhbtest-vm" || firstJob.State != vmjob.StateRunning {
		t.Fatalf("unexpected job: %+v", firstJob)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("CreateVM did not start")
	}

	// 5. Concurrent POST /api/vms returns 409 Conflict.
	rec = srv.do("POST", "/api/vms", `{"engine":"tart","name":"mhbtest-vm2","preset":"ubuntu"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("concurrent POST /api/vms status = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// 6. GET /api/vms/jobs reflects the running job.
	rec = srv.do("GET", "/api/vms/jobs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/vms/jobs status = %d", rec.Code)
	}
	var jobResp struct {
		Job *vmjob.Job `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jobResp); err != nil {
		t.Fatalf("unmarshal jobs: %v", err)
	}
	if jobResp.Job == nil || jobResp.Job.ID != firstJob.ID || jobResp.Job.State != vmjob.StateRunning {
		t.Fatalf("running job = %+v", jobResp.Job)
	}

	// 7. Cancelling unknown ID returns 404.
	if rec := srv.do("POST", "/api/vms/jobs/vmjob-999/cancel", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cancel unknown status = %d, want 404", rec.Code)
	}

	// 8. POST /api/vms/jobs/{id}/cancel returns 204 and cancels the job.
	if rec := srv.do("POST", "/api/vms/jobs/"+firstJob.ID+"/cancel", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d %s, want 204", rec.Code, rec.Body.String())
	}
	cancelled := waitForVMJobState(t, srv, vmjob.StateCancelled)
	if cancelled.ID != firstJob.ID {
		t.Fatalf("cancelled job ID = %q, want %q", cancelled.ID, firstJob.ID)
	}

	// 9. Cancelling an already-finished job returns 409 Conflict.
	if rec := srv.do("POST", "/api/vms/jobs/"+firstJob.ID+"/cancel", ""); rec.Code != http.StatusConflict {
		t.Fatalf("re-cancel status = %d, want 409", rec.Code)
	}

	// 10. Starting another VM after cancellation succeeds and transitions to done.
	mu.Lock()
	blockNext = false
	mu.Unlock()
	close(release)

	rec = srv.do("POST", "/api/vms", `{"engine":"tart","name":"mhbtest-vm-ok","preset":"ubuntu","cpu":2,"memoryMB":4096,"diskGB":20}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("second POST /api/vms status = %d %s, want 202", rec.Code, rec.Body.String())
	}
	done := waitForVMJobState(t, srv, vmjob.StateDone)
	if done.WorkloadID != "tart/vm/mhbtest-vm-ok" || done.Percent != 100 {
		t.Fatalf("done job = %+v", done)
	}
}

func TestRemoveVMForgetsConsoleLoginAndVMID(t *testing.T) {
	vmID := "tart/vm/mhbtest-ubuntu"
	prov := &fakeVMProvider{
		ws: []engine.Workload{
			{
				ID:     vmID,
				Name:   "mhbtest-ubuntu",
				Kind:   engine.KindVM,
				Engine: "tart",
				State:  engine.StateRunning,
			},
		},
	}

	vmids := vmid.NewMemory()
	logins := consolelogin.NewMemory()
	logins.SetCost(bcrypt.MinCost)

	reg := engine.NewRegistry(prov)
	reg.SetVMIDs(vmids)

	if _, _, err := reg.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	vmidKey := vmid.Key("tart", engine.KindVM, "mhbtest-ubuntu")
	if id, ok := vmids.Lookup(vmidKey); !ok || id != 100 {
		t.Fatalf("pre-delete VMID Lookup(%q) = (%d, %v), want (100, true)", vmidKey, id, ok)
	}

	srv := newTestServerOpts(t, reg, func(o *Options) {
		o.VMIDs = vmids
		o.ConsoleLogins = logins
	})

	// Set console login for the VM via HTTP API.
	putBody := `{"user":"vmuser","password":"vm-secret-password","panelPassword":"` + testPass + `"}`
	rec := srv.do("PUT", "/api/workloads/"+vmID+"/console-login", putBody)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT console-login status = %d %s", rec.Code, rec.Body.String())
	}

	// Verify GET console-login returns the VM login metadata.
	rec = srv.do("GET", "/api/workloads/"+vmID+"/console-login", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET console-login status = %d %s", rec.Code, rec.Body.String())
	}
	var gotLogin map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &gotLogin); err != nil {
		t.Fatalf("unmarshal console-login: %v", err)
	}
	if gotLogin["set"] != true || gotLogin["user"] != "vmuser" || gotLogin["mode"] != "console" || gotLogin["source"] != "vm" {
		t.Fatalf("GET console-login = %+v", gotLogin)
	}

	// Verify consolelogin.VMKey is present before delete.
	clKey := consolelogin.VMKey("mhbtest-ubuntu")
	if _, ok := logins.Get(clKey); !ok {
		t.Fatalf("expected console login key %q to be set", clKey)
	}

	// Delete the VM workload.
	rec = srv.do("DELETE", "/api/workloads/"+vmID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE workload status = %d %s", rec.Code, rec.Body.String())
	}

	// Both console login and VMID must be forgotten.
	if _, ok := logins.Get(clKey); ok {
		t.Fatalf("console login %q survived VM removal", clKey)
	}
	if _, ok := vmids.Lookup(vmidKey); ok {
		t.Fatalf("VMID %q survived VM removal", vmidKey)
	}
}

func TestVMConsoleLoginDeleteAndPlan(t *testing.T) {
	vmID := "tart/vm/mhbtest-box"
	wl := engine.Workload{
		ID:     vmID,
		Name:   "mhbtest-box",
		Kind:   engine.KindVM,
		Engine: "tart",
		State:  engine.StateRunning,
	}
	prov := &fakeVMProvider{ws: []engine.Workload{wl}}
	logins := consolelogin.NewMemory()
	logins.SetCost(bcrypt.MinCost)

	reg := engine.NewRegistry(prov)
	srv := newTestServerOpts(t, reg, func(o *Options) {
		o.ConsoleLogins = logins
	})

	putBody := `{"user":"vmuser","password":"vm-secret-password","panelPassword":"` + testPass + `"}`
	if rec := srv.do("PUT", "/api/workloads/"+vmID+"/console-login", putBody); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT console-login status = %d %s", rec.Code, rec.Body.String())
	}

	// Verify planLogin uses stored VM console credentials.
	s := &server{reg: reg, opts: Options{Auth: srv.store, ConsoleLogins: logins}}
	var spec engine.ConsoleSpec
	plan := s.planLogin(context.Background(), prov, wl, &spec)
	if plan.method != loginConsole {
		t.Fatalf("planLogin method = %q, want %q", plan.method, loginConsole)
	}
	if !plan.check("vmuser", "vm-secret-password") || plan.check("vmuser", "wrong-password") {
		t.Fatal("planLogin check did not validate VM console credentials")
	}

	// Remove console login via DELETE endpoint.
	delBody := `{"panelPassword":"` + testPass + `"}`
	if rec := srv.do("DELETE", "/api/workloads/"+vmID+"/console-login", delBody); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE console-login status = %d %s", rec.Code, rec.Body.String())
	}
	rec := srv.do("GET", "/api/workloads/"+vmID+"/console-login", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"set":false}` {
		t.Fatalf("after delete GET console-login = %d %s", rec.Code, rec.Body.String())
	}

	// After deletion, planLogin falls back to panel auth.
	plan = s.planLogin(context.Background(), prov, wl, &spec)
	if plan.method != loginPanel {
		t.Fatalf("planLogin after delete = %q, want %q", plan.method, loginPanel)
	}
}
