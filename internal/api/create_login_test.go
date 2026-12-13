package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	userMsg = "console user must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root"
	passMsg = "console password must be 8 to 72 bytes"
)

func loginServer(t *testing.T, reg *engine.Registry, st *consolelogin.Store) *tsrv {
	t.Helper()
	return newTestServerOpts(t, reg, func(o *Options) { o.ConsoleLogins = st })
}

func memStore() *consolelogin.Store {
	st := consolelogin.NewMemory()
	st.SetCost(bcrypt.MinCost)
	return st
}

func TestCreateContainerStoresConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	st := memStore()
	s := loginServer(t, engine.NewRegistry(c), st)
	rec := s.do("POST", "/api/containers", `{"name":"jf","image":"jellyfin","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 201 || strings.TrimSpace(rec.Body.String()) != `{"id":"orbstack/container/new"}` || c.spec.Name != "jf" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	e, ok := st.Get(consolelogin.ContainerKey("jf"))
	if !ok || e.User != "bob" || !consolelogin.CheckHash(e, "bob", "s3cret-pass") {
		t.Fatalf("entry %+v ok=%v", e, ok)
	}
}

func TestCreateContainerRejectsBadConsoleLogin(t *testing.T) {
	for _, tc := range []struct{ console, msg string }{
		{`{"user":"Bad User","password":"s3cret-pass"}`, userMsg},
		{`{"user":"root","password":"s3cret-pass"}`, userMsg},
		{`{"user":"bob","password":"short"}`, passMsg},
	} {
		c := &creatorFake{}
		st := memStore()
		rec := loginServer(t, engine.NewRegistry(c), st).do("POST", "/api/containers", `{"name":"a","image":"b","console":`+tc.console+`}`)
		if rec.Code != 400 || !strings.Contains(errText(t, rec), tc.msg) || c.creates != 0 {
			t.Fatalf("%s: %d %s creates=%d", tc.console, rec.Code, rec.Body.String(), c.creates)
		}
		if _, ok := st.Get(consolelogin.ContainerKey("a")); ok {
			t.Fatal("entry stored")
		}
	}
}

func TestCreateComposeConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	st := memStore()
	s := loginServer(t, engine.NewRegistry(c), st)
	rec := s.do("POST", "/api/compose", `{"project":"p","yaml":"x","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 201 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if e, ok := st.Get(consolelogin.ComposeKey("p")); !ok || !consolelogin.CheckHash(e, "bob", "s3cret-pass") {
		t.Fatalf("entry %+v ok=%v", e, ok)
	}
}

func TestCreateComposeRejectsBadConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), memStore())
	rec := s.do("POST", "/api/compose", `{"project":"p","yaml":"x","console":{"user":"bob","password":"short"}}`)
	if rec.Code != 400 || !strings.Contains(errText(t, rec), passMsg) || c.creates != 0 {
		t.Fatal(rec.Code, rec.Body.String(), c.creates)
	}
	rec = s.do("POST", "/api/compose", `{"project":"p","yaml":"x","console":{"user":"Bob","password":"s3cret-pass"}}`)
	if rec.Code != 400 || !strings.Contains(errText(t, rec), userMsg) || c.creates != 0 {
		t.Fatal(rec.Code, rec.Body.String(), c.creates)
	}
}

func TestCreateMachineConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	st := memStore()
	s := loginServer(t, engine.NewRegistry(c), st)
	rec := s.do("POST", "/api/machines", `{"distro":"ubuntu","name":"m","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 201 || c.muser != "bob" || c.mpass != "s3cret-pass" {
		t.Fatal(rec.Code, rec.Body.String(), c.muser)
	}
	e, ok := st.Get(consolelogin.MachineKey("m"))
	if !ok || e.User != "bob" || e.Mode != consolelogin.ModeLinux || e.Hash != "" {
		t.Fatalf("entry %+v ok=%v", e, ok)
	}
}

func TestCreateMachineRejectsBadConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), memStore())
	for _, tc := range []struct{ console, msg string }{
		{`{"user":"root","password":"s3cret-pass"}`, userMsg},
		{`{"user":"bob","password":"short"}`, passMsg},
	} {
		rec := s.do("POST", "/api/machines", `{"distro":"ubuntu","name":"m","console":`+tc.console+`}`)
		if rec.Code != 400 || !strings.Contains(errText(t, rec), tc.msg) || c.creates != 0 {
			t.Fatalf("%s: %d %s creates=%d", tc.console, rec.Code, rec.Body.String(), c.creates)
		}
	}
}

// failingStore returns a store whose writes fail (read-only directory).
func failingStore(t *testing.T) *consolelogin.Store {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := consolelogin.Open(filepath.Join(dir, "console-logins.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(bcrypt.MinCost)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	return st
}

func TestCreateContainerRollsBackWhenStoreFails(t *testing.T) {
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), failingStore(t))
	rec := s.do("POST", "/api/containers", `{"name":"jf","image":"j","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 500 || strings.Join(c.calls, ",") != "remove orbstack/container/new" {
		t.Fatal(rec.Code, rec.Body.String(), c.calls)
	}
}

func TestCreateMachineRollsBackWhenStoreFails(t *testing.T) {
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), failingStore(t))
	rec := s.do("POST", "/api/machines", `{"distro":"ubuntu","name":"m","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 500 || strings.Join(c.calls, ",") != "remove orbstack/machine/m" {
		t.Fatal(rec.Code, rec.Body.String(), c.calls)
	}
}

func TestCreateComposeKeepsProjectWhenStoreFails(t *testing.T) {
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), failingStore(t))
	rec := s.do("POST", "/api/compose", `{"project":"p","yaml":"x","console":{"user":"bob","password":"s3cret-pass"}}`)
	if rec.Code != 500 || len(c.calls) != 0 || !strings.Contains(rec.Body.String(), "the project was created and its console uses the panel account") {
		t.Fatal(rec.Code, rec.Body.String(), c.calls)
	}
}

func TestRemoveDeletesConsoleLogin(t *testing.T) {
	c := &creatorFake{}
	c.ws = []engine.Workload{
		{ID: "orbstack/container/abc", Name: "jf", Kind: engine.KindContainer},
		{ID: "orbstack/machine/m", Name: "m", Kind: engine.KindMachine},
	}
	st := memStore()
	st.SetHashed(consolelogin.ContainerKey("jf"), "bob", "s3cret-pass")
	st.SetLinux(consolelogin.MachineKey("m"), "bob")
	st.SetHashed(consolelogin.ContainerKey("other"), "bob", "s3cret-pass")
	s := loginServer(t, engine.NewRegistry(c), st)
	for _, id := range []string{"orbstack/container/abc", "orbstack/machine/m"} {
		if rec := s.do("DELETE", "/api/workloads/"+id, ""); rec.Code != 204 {
			t.Fatal(id, rec.Code)
		}
	}
	if _, ok := st.Get(consolelogin.ContainerKey("jf")); ok {
		t.Fatal("container login kept")
	}
	if _, ok := st.Get(consolelogin.MachineKey("m")); ok {
		t.Fatal("machine login kept")
	}
	if _, ok := st.Get(consolelogin.ContainerKey("other")); !ok {
		t.Fatal("unrelated login removed")
	}
}

func TestCreateResponsesNeverContainPassword(t *testing.T) {
	const pw = "s3cret-pass"
	c := &creatorFake{}
	s := loginServer(t, engine.NewRegistry(c), memStore())
	for path, body := range map[string]string{
		"/api/containers": `{"name":"a","image":"b","console":{"user":"bob","password":"` + pw + `"}}`,
		"/api/compose":    `{"project":"p","yaml":"x","console":{"user":"bob","password":"` + pw + `"}}`,
		"/api/machines":   `{"distro":"ubuntu","name":"m","console":{"user":"bob","password":"` + pw + `"}}`,
	} {
		if rec := s.do("POST", path, body); strings.Contains(rec.Body.String(), pw) {
			t.Fatalf("%s leaks password: %s", path, rec.Body.String())
		}
	}
	bad := `{"name":"a","image":"b","console":{"user":"bob","password":"` + pw + `x` + strings.Repeat("y", 70) + `"}}`
	if rec := s.do("POST", "/api/containers", bad); strings.Contains(rec.Body.String(), pw) {
		t.Fatal("error leaks password")
	}
}
