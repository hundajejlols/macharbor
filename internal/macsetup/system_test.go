package macsetup

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const mini = `AC Power:
 autorestartatconnect 0
 displaysleep         10
 networkoversleep     0
 sleep                1
 autorestart          1
`

func TestFactsOfAMacMini(t *testing.T) {
	a := answers{
		custom: mini, caps: "Capabilities for AC Power:\n sleep\n autorestart\n autorestartatconnect\n",
		battery: "Now drawing from 'AC Power'\n", fileVault: "FileVault is Off.\n",
		services: "\t\"com.openssh.sshd\" => enabled\n\t\"com.apple.screensharing\" => disabled\n",
		login:    "sysadminctl[1:2] Automatic login is OFF.\n",
		updates:  "{\n    AutomaticDownload = 1;\n}\n", saver: "1200\n",
	}
	f := a.facts(false)
	for id, want := range map[string]bool{"sleep": false, "power": true, "plug": false, "saver": false, "updates": false, "ssh": true, "share": false, "auto": false, "apps": false} {
		if f.Set[id] != want {
			t.Errorf("%s: %v", id, f.Set[id])
		}
	}
	if len(f.Unavailable) != 0 || f.MacBook || f.FileVault || f.Before["sleep"] != "1" || f.Before["plug"] != "failure" || f.Before["saver"] != "1200" || f.Before["ssh"] != "on" {
		t.Fatalf("%+v", f)
	}

	a.custom, a.saver = strings.Replace(mini, "sleep                1", "sleep                0", 1), "0\n"
	a.services, a.login = "\"com.openssh.sshd\" => true\n\"com.apple.screensharing\" => false\n", "sysadminctl[1:2] Automatic login user: ann\n"
	a.user = "ann"
	a.updates = "AutomaticallyInstallMacOSUpdates = 0;\n"
	f = a.facts(true)
	for id, want := range map[string]bool{"sleep": true, "saver": true, "updates": true, "ssh": false, "share": true, "auto": true, "apps": true} {
		if f.Set[id] != want {
			t.Errorf("%s: %v", id, f.Set[id])
		}
	}
	a.user = "bob" // MacHarbor would not start in the account of ann
	if f = a.facts(true); f.Set["auto"] {
		t.Fatal("the login of another user counts")
	}
	a.user = "ann"
	a.updates += "CriticalUpdateInstall = 0;\n" // security fixes must stay on
	a.fileVault = "FileVault is On.\n"
	if f = a.facts(true); f.Set["updates"] || f.Set["auto"] || !f.FileVault {
		t.Fatalf("%+v", f)
	}
}

// macOS has one choice: never, after a power failure, or always. "Always"
// includes the power failure, and pmset then shows autorestart as 0.
func TestStartWithThePowerIsOneChoice(t *testing.T) {
	facts := func(failure, connect string) Facts {
		return answers{custom: "AC Power:\n autorestart " + failure + "\n autorestartatconnect " + connect + "\n", caps: " autorestart\n autorestartatconnect\n"}.facts(false)
	}
	if f := facts("0", "1"); !f.Set["power"] || !f.Set["plug"] {
		t.Errorf("always: %+v", f)
	}
	if f := facts("1", "0"); !f.Set["power"] || f.Set["plug"] || f.Before["plug"] != "failure" {
		t.Errorf("after a power failure: %+v", f)
	}
	if f := facts("0", "0"); f.Set["power"] || f.Set["plug"] || f.Before["power"] != "0" || f.Before["plug"] != "0" {
		t.Errorf("never: %+v", f)
	}
}

func TestPutBack(t *testing.T) {
	ours := map[string]Old{"power": {"0", true}, "plug": {"0", true}}
	always := Facts{Set: map[string]bool{"power": true, "plug": true}}
	for _, c := range []struct {
		name   string
		ids    []string
		before map[string]Old
		facts  Facts
		want   []Change
	}{
		{"both", []string{"power", "plug"}, ours, always, []Change{{"power", "0"}, {"plug", "0"}}},
		{"plug alone leaves the power failure", []string{"plug"}, ours, always, []Change{{"plug", "failure"}}},
		{"the power failure is a part of always", []string{"power"}, ours, always, []Change{{"power", "0"}, {"plug", "0"}}},
		{"only always was ours", []string{"plug"}, map[string]Old{"plug": {"failure", true}}, always, []Change{{"plug", "failure"}}},
		{"always was not chosen", []string{"power"}, map[string]Old{"power": {"0", true}, "plug": {"0", false}}, Facts{Set: map[string]bool{"power": true}}, []Change{{"power", "0"}}},
		{"others", []string{"sleep"}, map[string]Old{"sleep": {"10", true}}, always, []Change{{"sleep", "10"}}},
	} {
		if got := PutBack(c.ids, c.before, c.facts); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestFactsOfOtherMacs(t *testing.T) {
	book := answers{custom: "Battery Power:\n sleep 1\nAC Power:\n sleep 0\n", caps: " autorestart\n", battery: " -InternalBattery-0 (id=1)\t80%\n"}.facts(false)
	if !book.MacBook || !book.Set["sleep"] || book.Unavailable["power"] == "" || book.Unavailable["plug"] == "" {
		t.Fatalf("%+v", book)
	}
	old := answers{custom: mini, caps: " sleep\n autorestart\n"}.facts(false)
	if old.Unavailable["power"] != "" || !strings.Contains(old.Unavailable["plug"], "26.5") {
		t.Fatalf("%+v", old)
	}
	// What could not be read is not a value to go back to.
	if before := (answers{}).facts(false).Before; len(before) != 1 { // apps is a choice of MacHarbor
		t.Error(before)
	}
	// Commands that say nothing must not look like "done".
	for id, set := range (answers{}).facts(false).Set {
		if set {
			t.Error(id)
		}
	}
	if v, ok := (answers{saver: "The domain/default pair of (com.apple.screensaver, idleTime) does not exist"}).facts(false).Before["saver"]; !ok || v != "" {
		t.Error("the default of macOS is a value to go back to")
	}
	for id, set := range (answers{saver: "The domain/default pair of (com.apple.screensaver, idleTime) does not exist"}).facts(false).Set {
		if set {
			t.Error(id)
		}
	}
}

// The script runs here without root, with fake tools.
func TestRootScript(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	fake := filepath.Join(dir, "tool")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("/usr/bin/pmset", fake+" pmset", "/usr/bin/defaults", fake+" defaults", "/bin/launchctl", fake+" launchctl").Replace(rootScript)
	run := func(ids ...string) string {
		_ = os.Remove(log)
		for i, id := range ids {
			if s, ok := find(id); ok {
				ids[i] = id + "=" + s.value
			}
		}
		if out, err := exec.Command("/bin/sh", append([]string{"-c", script, "sh"}, ids...)...).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatal(err, string(out))
		}
		raw, _ := os.ReadFile(log)
		return string(raw)
	}
	if got := run("sleep", "ssh"); got != "pmset -c sleep 0\nlaunchctl enable system/com.openssh.sshd\nlaunchctl bootstrap system /System/Library/LaunchDaemons/ssh.plist\n" {
		t.Fatal(got)
	}
	if got := run("power", "plug"); got != "pmset -a autorestart 1\npmset -a autorestartatconnect 1\n" {
		t.Fatal(got)
	}
	if got := run("plug=failure"); got != "pmset -a autorestart 1\n" {
		t.Fatal(got)
	}
	args, err := rootArgs([]Change{On("updates")})
	if err != nil {
		t.Fatal(err)
	}
	got := run(args...)
	if strings.Count(got, "-bool true") != 4 || !strings.Contains(got, "AutomaticallyInstallMacOSUpdates -bool false") {
		t.Fatal(got)
	}
	args, err = rootArgs([]Change{{"sleep", "10"}, {"ssh", "off"}, {"updates", old("updates")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := run(args...); got != "pmset -c sleep 10\nlaunchctl disable system/com.openssh.sshd\nlaunchctl bootout system/com.openssh.sshd\n"+
		"defaults delete /Library/Preferences/com.apple.SoftwareUpdate AutomaticallyInstallMacOSUpdates\n"+
		"defaults delete /Library/Preferences/com.apple.SoftwareUpdate AutomaticCheckEnabled\n"+
		"defaults write /Library/Preferences/com.apple.SoftwareUpdate AutomaticDownload -bool true\n"+
		"defaults delete /Library/Preferences/com.apple.SoftwareUpdate CriticalUpdateInstall\n"+
		"defaults delete /Library/Preferences/com.apple.SoftwareUpdate ConfigDataInstall\n" {
		t.Fatal(got)
	}
	if got := run("share", "x; id", ""); got != "" {
		t.Fatal(got)
	}
}
