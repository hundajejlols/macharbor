package tart

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

var _ engine.VMArchiver = (*Provider)(nil)

const testIdentifier = "YnBsaXN0MDDRAQJUVVVJRE8QEPT5/a0UU0Mhr997Rd5iwUUICxAAAAAAAAABAQAAAAAAAAADAAAAAAAAAAAAAAAAAAAAIw=="

func testConfig(identifier string) string {
	return `{"arch":"arm64","macAddress":"46:df:7e:55:8f:d6","machineIdentifier":"` + identifier +
		`","memorySize":9007199254740993,"os":"linux","new":{"x":1}}`
}

func (e *shutdownEnv) write(name, content string) {
	if err := os.WriteFile(filepath.Join(e.dir, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func TestArchiveListsTheFiles(t *testing.T) {
	e := newShutdownEnv(t, "", "2.43.0", "linux") // made outside MacHarbor, and off
	got, err := e.p.Archive(context.Background(), testVM)
	want := engine.VMArchive{Dir: e.dir, Files: []string{"config.json", "nvram.bin", "disk.img"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Archive = %+v, %v", got, err)
	}
	e.p.meta.save(vmMeta{Name: "mhbtest-vm", Network: "bridged", BridgeIf: "en0", AutoStart: true})
	got, err = e.p.Archive(context.Background(), testVM)
	var meta vmMeta
	if err != nil || json.Unmarshal(got.Settings, &meta) != nil || meta.BridgeIf != "en0" || !meta.AutoStart {
		t.Fatalf("settings = %s, %v", got.Settings, err)
	}
	if _, err := e.p.Archive(context.Background(), "tart/vm/mhbtest-gone"); err != engine.ErrNotFound {
		t.Fatalf("a VM that is gone: %v", err)
	}
}

func TestArchiveRefuses(t *testing.T) {
	e := newShutdownEnv(t, "ok", "2.43.0", "linux")
	check := func(want string) {
		t.Helper()
		if _, err := e.p.Archive(context.Background(), testVM); (err == nil) != (want == "") || err != nil && err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	check("")
	e.p.runner.removeState("mhbtest-vm")
	check("This VM was started outside MacHarbor. Shut it down, or start it here, and try again.")
	e = newShutdownEnv(t, "", "2.43.0", "linux")
	e.write("state.vzvmsave", "")
	check("This VM is suspended. Start it or shut it down, and try again.")
	e = newShutdownEnv(t, "", "2.43.0", "linux")
	e.write("overlay.asif", "")
	check("This VM uses a layered disk, which MacHarbor cannot back up.")
}

func TestVMFoldersRefusesPaths(t *testing.T) {
	t.Setenv("TART_HOME", "/tart")
	p := New(nil, "", t.TempDir())
	for _, n := range []string{"", ".", "..", "../x", "a/b", "-x", ".x", "a b"} {
		if _, _, err := p.VMFolders(n); err == nil {
			t.Errorf("%q was accepted", n)
		}
	}
	live, staging, err := p.VMFolders("Web.1")
	if err != nil || live != "/tart/vms/Web.1" || staging != "/tart/macharbor-restore/Web.1" {
		t.Errorf("VMFolders = %q, %q, %v", live, staging, err)
	}
}

func (e *shutdownEnv) prepare(name, settings string, copied bool) (map[string]json.RawMessage, error) {
	e.t.Helper()
	e.write("nvram.bin", "")
	e.write("disk.img", "")
	commit, notes, err := e.p.PrepareVM(context.Background(), e.dir, name, []byte(settings), copied)
	if err != nil {
		return nil, err
	}
	if len(notes) > 0 {
		e.t.Errorf("notes: %v", notes)
	}
	if err := commit(); err != nil {
		e.t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(e.dir, "config.json"))
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		e.t.Fatal(err)
	}
	return out, nil
}

const testSettings = `{"name":"old","source":"img","network":"bridged","bridgeIf":"en0","autoStart":true}`

func TestPrepareCopyGetsItsOwnIdentity(t *testing.T) {
	e := newShutdownEnv(t, "", "2.43.0", "linux")
	e.write("config.json", testConfig(testIdentifier))
	c, err := e.prepare("mhbtest-copy", testSettings, true)
	if err != nil {
		t.Fatal(err)
	}
	mac := string(c["macAddress"])
	if mac == `"46:df:7e:55:8f:d6"` || len(mac) != 19 || !strings.ContainsRune("26ae", rune(mac[2])) {
		t.Errorf("macAddress = %s", mac)
	}
	if string(c["memorySize"]) != "9007199254740993" || !strings.Contains(string(c["new"]), "1") || string(c["os"]) != `"linux"` {
		t.Errorf("other settings changed: %s", c)
	}
	var id string
	json.Unmarshal(c["machineIdentifier"], &id)
	was, _ := base64.StdEncoding.DecodeString(testIdentifier)
	now, _ := base64.StdEncoding.DecodeString(id)
	at := bytes.Index(was, []byte{0x4f, 0x10, 0x10}) + 3 // data, with a length of one byte: 16
	if len(now) != len(was) || bytes.Equal(now[at:at+16], was[at:at+16]) || !bytes.Equal(now[:at], was[:at]) || !bytes.Equal(now[at+16:], was[at+16:]) {
		t.Errorf("machineIdentifier = %x, was %x", now, was)
	}
	m, ok, _ := e.p.meta.load("mhbtest-copy")
	if !ok || m.AutoStart || m.Name != "mhbtest-copy" || m.BridgeIf != "en0" || m.Source != "img" {
		t.Errorf("settings = %+v", m)
	}
}

func TestPrepareCopyWithoutKnownIdentifier(t *testing.T) {
	for _, id := range []string{"AAAA", "not base64", ""} {
		e := newShutdownEnv(t, "", "2.43.0", "linux")
		e.write("config.json", testConfig(id))
		c, err := e.prepare("mhbtest-copy", "", true)
		if _, ok := c["machineIdentifier"]; err != nil || ok {
			t.Errorf("%q: %s, %v", id, c, err)
		}
	}
}

func TestPrepareReplaceKeepsTheIdentity(t *testing.T) {
	e := newShutdownEnv(t, "", "2.43.0", "linux")
	e.write("config.json", testConfig(testIdentifier))
	if _, err := e.prepare("mhbtest-vm", testSettings, false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(e.dir, "config.json"))
	if m, _, _ := e.p.meta.load("mhbtest-vm"); string(raw) != testConfig(testIdentifier) || !m.AutoStart || m.Name != "mhbtest-vm" {
		t.Errorf("config = %s, settings = %+v", raw, m)
	}
	// A backup without settings must not leave those of the replaced VM.
	if _, err := e.prepare("mhbtest-vm", "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := e.p.meta.load("mhbtest-vm"); ok {
		t.Error("the settings of the replaced VM are still there")
	}
}

func TestPrepareWantsExactlyTheFilesOfAVM(t *testing.T) {
	const want = "The backup is damaged: it does not have the files of a VM."
	e := newShutdownEnv(t, "", "2.43.0", "linux")
	e.write("config.json", testConfig(""))
	if _, _, err := e.p.PrepareVM(context.Background(), e.dir, "mhbtest-vm", nil, false); err == nil || err.Error() != want {
		t.Errorf("no disk: %v", err)
	}
	e.write("overlay.asif", "")
	if _, err := e.prepare("mhbtest-vm", "", false); err == nil || err.Error() != want {
		t.Errorf("one more file: %v", err)
	}
}

func TestArchiveRefusesWhatCannotShutDown(t *testing.T) {
	e := newShutdownEnv(t, "ok", "2.11.0", "linux")
	if _, err := e.p.Archive(context.Background(), testVM); err == nil || !strings.Contains(err.Error(), "Update Tart to 2.12.0") {
		t.Errorf("err = %v", err)
	}
}

func TestStartIgnoresAPIDThatBelongsToAnotherProgram(t *testing.T) {
	e := newShutdownEnv(t, "", "2.43.0", "linux")
	e.f.Set("tart get --format json -- mhbtest-vm", []byte(`{"State":"stopped"}`), nil)
	e.saveState(os.Getpid())
	e.p.runner.tartBin = "/usr/bin/false"
	if err := e.p.Start(context.Background(), testVM); err == nil || strings.Contains(err.Error(), "already running") {
		t.Errorf("err = %v, want the failure of the command", err)
	}
}

func TestPrepareRefusesBadSettings(t *testing.T) {
	for _, tc := range [][2]string{
		{"{", ""}, {"null", ""}, {testConfig(""), "{"},
		{testConfig(""), `{"network":"x"}`}, {testConfig(""), `{"network":"bridged","bridgeIf":"../x"}`},
		{testConfig(""), `{"network":"bridged","bridgeIf":"--x"}`},
	} {
		e := newShutdownEnv(t, "", "2.43.0", "linux")
		e.write("config.json", tc[0])
		if _, err := e.prepare("mhbtest-vm", tc[1], true); err == nil || err.Error() != "The backup is damaged: the settings of the VM cannot be used." {
			t.Errorf("%v: %v", tc, err)
		}
	}
}
