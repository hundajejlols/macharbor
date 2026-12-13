package api

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	clPath    = "/api/workloads/" + consoleID + "/console-login"
	clMachine = "/api/workloads/" + machineID + "/console-login"
)

func clBody(user, pass string) string {
	return `{"user":"` + user + `","password":"` + pass + `","panelPassword":"` + testPass + `"}`
}

func clDelBody(panel string) string { return `{"panelPassword":"` + panel + `"}` }

func clGet(t *testing.T, e *consoleEnv, path string) map[string]any {
	t.Helper()
	rec := e.ts.do("GET", path, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestConsoleLoginGetStates(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	if m := clGet(t, e, clPath); m["set"] != false || len(m) != 1 {
		t.Fatalf("none: %v", m)
	}
	// Compose-inherited.
	e.prov.mu.Lock()
	e.prov.wl = engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindContainer, ComposeProject: "proj"}
	e.prov.mu.Unlock()
	setContainerLogin(t, e, consolelogin.ComposeKey("proj"))
	m := clGet(t, e, clPath)
	if m["set"] != true || m["user"] != consoleUser || m["mode"] != "console" || m["source"] != "compose" || m["project"] != "proj" {
		t.Fatalf("compose: %v", m)
	}
	// Own entry overrides.
	if err := e.logins.SetHashed(consolelogin.ContainerKey("a"), "bob", "another-pass"); err != nil {
		t.Fatal(err)
	}
	m = clGet(t, e, clPath)
	if m["user"] != "bob" || m["source"] != "container" {
		t.Fatalf("container: %v", m)
	}
	if _, has := m["project"]; has {
		t.Fatalf("project on a container entry: %v", m)
	}
	if strings.Contains(e.ts.do("GET", clPath, "").Body.String(), "hash") {
		t.Fatal("hash leaked")
	}
}

func TestConsoleLoginGetMachine(t *testing.T) {
	e, _ := newMachineEnv(t, true, nil)
	m := clGet(t, e, clMachine)
	if m["set"] != true || m["user"] != consoleUser || m["mode"] != "linux" || m["source"] != "machine" {
		t.Fatalf("machine: %v", m)
	}
	if err := e.logins.Delete(consolelogin.MachineKey("m")); err != nil {
		t.Fatal(err)
	}
	if m := clGet(t, e, clMachine); m["set"] != false {
		t.Fatalf("machine none: %v", m)
	}
}

func TestConsoleLoginGetUnknownWorkload(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	if rec := e.ts.do("GET", "/api/workloads/orbstack/container/nope/console-login", ""); rec.Code != 404 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := e.ts.do("GET", "/api/workloads/bad/console-login", ""); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
}

func TestConsoleLoginPutContainer(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	h := captureLogs(t)
	e.prov.mu.Lock()
	e.prov.wl = engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindContainer, ComposeProject: "proj"}
	e.prov.mu.Unlock()
	setContainerLogin(t, e, consolelogin.ComposeKey("proj"))
	rec := e.ts.do("PUT", clPath, clBody("bob", "new-secret-pw"))
	if rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	ent, ok := e.logins.Get(consolelogin.ContainerKey("a"))
	if !ok || !consolelogin.CheckHash(ent, "bob", "new-secret-pw") {
		t.Fatalf("entry %+v", ent)
	}
	if m := clGet(t, e, clPath); m["user"] != "bob" || m["source"] != "container" {
		t.Fatalf("get: %v", m)
	}
	r := h.find("console login set")
	if r == nil || r["user"] != testUser || r["workload"] != consoleID || r["console_user"] != "bob" || r["remote"] == "" {
		t.Fatalf("audit %v", r)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, rc := range h.recs {
		for _, v := range rc {
			if strings.Contains(v, "new-secret-pw") || strings.Contains(v, testPass) {
				t.Fatalf("password in log %v", rc)
			}
		}
	}
}

func TestConsoleLoginPutMachine(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	if err := e.logins.Delete(consolelogin.MachineKey("m")); err != nil {
		t.Fatal(err)
	}
	rec := e.ts.do("PUT", clMachine, clBody("bob", "new-secret-pw"))
	if rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if len(prov.asked) != 1 || prov.asked[0] != machineID+" bob" {
		t.Fatalf("asked %v", prov.asked)
	}
	if len(prov.setPw) != 1 || prov.setPw[0] != machineID+" bob new-secret-pw" {
		t.Fatalf("setPw %v", prov.setPw)
	}
	ent, ok := e.logins.Get(consolelogin.MachineKey("m"))
	if !ok || ent.User != "bob" || ent.Mode != consolelogin.ModeLinux || ent.Hash != "" {
		t.Fatalf("entry %+v", ent)
	}
	if strings.Contains(rec.Body.String(), "new-secret-pw") {
		t.Fatal("password in response")
	}
}

func TestConsoleLoginPutMachineMissingUser(t *testing.T) {
	e, prov := newMachineEnv(t, false, nil)
	if err := e.logins.Delete(consolelogin.MachineKey("m")); err != nil {
		t.Fatal(err)
	}
	rec := e.ts.do("PUT", clMachine, clBody("bob", "new-secret-pw"))
	if rec.Code != 400 || !strings.Contains(errText(t, rec), "user bob does not exist in the machine") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if len(prov.setPw) != 0 {
		t.Fatal("password set")
	}
	if _, ok := e.logins.Get(consolelogin.MachineKey("m")); ok {
		t.Fatal("entry stored")
	}
}

func TestConsoleLoginPutMachineSetPasswordFails(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	prov.setErr = errors.New("set console password in machine m failed")
	rec := e.ts.do("PUT", clMachine, clBody("bob", "new-secret-pw"))
	if rec.Code == 204 || strings.Contains(rec.Body.String(), "new-secret-pw") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if ent, _ := e.logins.Get(consolelogin.MachineKey("m")); ent.User != consoleUser {
		t.Fatalf("entry changed: %+v", ent)
	}
}

func TestConsoleLoginPutMachineEmptyPasswordAccounts(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	prov.safeErr = engine.Conflict("machine has accounts with an empty password: guest; set passwords for them first")
	rec := e.ts.do("PUT", clMachine, clBody("bob", "new-secret-pw"))
	if rec.Code != 409 || !strings.Contains(errText(t, rec), "empty password: guest") || strings.Contains(rec.Body.String(), "new-secret-pw") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if ent, _ := e.logins.Get(consolelogin.MachineKey("m")); ent.User != consoleUser {
		t.Fatalf("entry changed: %+v", ent)
	}
}

func TestConsoleLoginPutRejectsBadInput(t *testing.T) {
	for _, tc := range []struct{ body, msg string }{
		{clBody("Bad User", "new-secret-pw"), userMsg},
		{clBody("root", "new-secret-pw"), userMsg},
		{clBody("bob", "short"), passMsg},
	} {
		e := newConsoleEnv(t, false, nil)
		rec := e.ts.do("PUT", clPath, tc.body)
		if rec.Code != 400 || !strings.Contains(errText(t, rec), tc.msg) {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
		if _, ok := e.logins.Get(consolelogin.ContainerKey("a")); ok {
			t.Fatal("entry stored")
		}
	}
	e := newConsoleEnv(t, false, nil)
	if rec := e.ts.do("PUT", clPath, `{"user":"bob","password":"new-secret-pw","panelPassword":"`+testPass+`","extra":1}`); rec.Code != 400 {
		t.Fatal("unknown field", rec.Code)
	}
	if rec := e.ts.do("DELETE", clPath, `{"panelPassword":"x","extra":1}`); rec.Code != 400 {
		t.Fatal("unknown field", rec.Code)
	}
	if rec := e.ts.do("PUT", "/api/workloads/"+consoleID, clBody("bob", "new-secret-pw")); rec.Code != 404 {
		t.Fatal("no action", rec.Code)
	}
}

func TestConsoleLoginPutUnknownWorkload(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	rec := e.ts.do("PUT", "/api/workloads/orbstack/container/nope/console-login", clBody("bob", "new-secret-pw"))
	if rec.Code != 404 {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func TestConsoleLoginWrongPanelPassword(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	bad := `{"user":"bob","password":"new-secret-pw","panelPassword":"nope-nope-nope"}`
	rec := e.ts.do("PUT", clMachine, bad)
	if rec.Code != 403 || !strings.Contains(errText(t, rec), "Wrong panel password") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if len(prov.setPw) != 0 || len(prov.asked) != 0 {
		t.Fatal("machine touched")
	}
	if ent, _ := e.logins.Get(consolelogin.MachineKey("m")); ent.User != consoleUser {
		t.Fatalf("changed %+v", ent)
	}
	if rec := e.ts.do("DELETE", clMachine, clDelBody("nope-nope-nope")); rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	if _, ok := e.logins.Get(consolelogin.MachineKey("m")); !ok {
		t.Fatal("entry deleted")
	}
}

func TestConsoleLoginPanelPasswordLimiter(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	bad := `{"user":"bob","password":"new-secret-pw","panelPassword":"nope-nope-nope"}`
	var last *httptest.ResponseRecorder
	for i := 0; i < 20; i++ {
		last = e.ts.do("PUT", clPath, bad)
		if last.Code == 429 {
			break
		}
	}
	if last.Code != 429 || !strings.Contains(errText(t, last), "Too many attempts, try again in a few minutes") {
		t.Fatal(last.Code, last.Body.String())
	}
	// Even the right panel password is refused while limited.
	if rec := e.ts.do("PUT", clPath, clBody("bob", "new-secret-pw")); rec.Code != 429 {
		t.Fatal(rec.Code)
	}
	if _, ok := e.logins.Get(consolelogin.ContainerKey("a")); ok {
		t.Fatal("entry stored")
	}
}

func TestConsoleLoginDeleteContainer(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	h := captureLogs(t)
	e.prov.mu.Lock()
	e.prov.wl = engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindContainer, ComposeProject: "proj"}
	e.prov.mu.Unlock()
	setContainerLogin(t, e, consolelogin.ComposeKey("proj"))
	if err := e.logins.SetHashed(consolelogin.ContainerKey("a"), "bob", "another-pass"); err != nil {
		t.Fatal(err)
	}
	if rec := e.ts.do("DELETE", clPath, clDelBody(testPass)); rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if _, ok := e.logins.Get(consolelogin.ContainerKey("a")); ok {
		t.Fatal("container key kept")
	}
	if _, ok := e.logins.Get(consolelogin.ComposeKey("proj")); !ok {
		t.Fatal("compose key removed")
	}
	if m := clGet(t, e, clPath); m["source"] != "compose" || m["user"] != consoleUser {
		t.Fatalf("get: %v", m)
	}
	if r := h.find("console login removed"); r == nil || r["user"] != testUser || r["workload"] != consoleID || r["console_user"] != "bob" {
		t.Fatalf("audit %v", r)
	}
	// Missing key is still 204.
	if rec := e.ts.do("DELETE", clPath, clDelBody(testPass)); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
}

func TestConsoleLoginDeleteMachine(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	if rec := e.ts.do("DELETE", clMachine, clDelBody(testPass)); rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if _, ok := e.logins.Get(consolelogin.MachineKey("m")); ok {
		t.Fatal("machine key kept")
	}
	if len(prov.setPw) != 0 {
		t.Fatal("Linux password touched")
	}
	if m := clGet(t, e, clMachine); m["set"] != false {
		t.Fatalf("get: %v", m)
	}
}

func TestConsoleLoginWrongPanelPasswordContainer(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	bad := `{"user":"bob","password":"new-secret-pw","panelPassword":"nope-nope-nope"}`
	rec := e.ts.do("PUT", clPath, bad)
	if rec.Code != 403 || !strings.Contains(errText(t, rec), "Wrong panel password") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if ent, _ := e.logins.Get(consolelogin.ContainerKey("a")); ent.User != consoleUser || !consolelogin.CheckHash(ent, consoleUser, consolePass) {
		t.Fatalf("changed %+v", ent)
	}
	if rec := e.ts.do("DELETE", clPath, clDelBody("nope-nope-nope")); rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	if _, ok := e.logins.Get(consolelogin.ContainerKey("a")); !ok {
		t.Fatal("entry deleted")
	}
}

func TestConsoleLoginPutRequiresCSRF(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	for _, method := range []string{"PUT", "DELETE"} {
		req := httptest.NewRequest(method, clPath, strings.NewReader(clBody("bob", "new-secret-pw")))
		req.AddCookie(e.ts.cookie)
		rec := httptest.NewRecorder()
		e.ts.h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatal(method, rec.Code, rec.Body.String())
		}
	}
	if _, ok := e.logins.Get(consolelogin.ContainerKey("a")); ok {
		t.Fatal("entry stored")
	}
}

func TestRemoveWorkloadNamedConsoleLogin(t *testing.T) {
	f := &fake{avail: true}
	s := newTestServer(t, engine.NewRegistry(f))
	rec := s.do("DELETE", "/api/workloads/orbstack/container/console-login", "")
	if rec.Code != 204 || len(f.calls) != 1 || f.calls[0] != "remove orbstack/container/console-login" {
		t.Fatal(rec.Code, rec.Body.String(), f.calls)
	}
	if rec := s.do("PUT", "/api/workloads/orbstack/container/console-login", clBody("bob", "new-secret-pw")); rec.Code != 404 {
		t.Fatal("put", rec.Code)
	}
	if rec := s.do("GET", "/api/workloads/orbstack/container/console-login", ""); rec.Code != 404 {
		t.Fatal("get", rec.Code)
	}
}
