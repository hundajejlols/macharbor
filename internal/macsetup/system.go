package macsetup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/macadmin"
)

// rootScript sets the items that are its arguments, each as name=value. The
// caller looks at the Mac afterwards, so a command that fails does not stop the
// others.
const rootScript = `updates=/Library/Preferences/com.apple.SoftwareUpdate
for item in "$@"; do
value=${item#*=}
case $item in
sleep=*) /usr/bin/pmset -c sleep "$value" ;;
power=*) /usr/bin/pmset -a autorestart "$value" ;;
plug=failure) /usr/bin/pmset -a autorestart 1 ;;
plug=*) /usr/bin/pmset -a autorestartatconnect "$value" ;;
ssh=on)
/bin/launchctl enable system/com.openssh.sshd
/bin/launchctl bootstrap system /System/Library/LaunchDaemons/ssh.plist ;;
ssh=off)
/bin/launchctl disable system/com.openssh.sshd
/bin/launchctl bootout system/com.openssh.sshd ;;
*=0) /usr/bin/defaults write $updates "${item%%=*}" -bool false ;;
*=1) /usr/bin/defaults write $updates "${item%%=*}" -bool true ;;
*=) /usr/bin/defaults delete $updates "${item%%=*}" ;;
esac
done >/dev/null 2>&1
exit 0`

var validValue = map[string]*regexp.Regexp{
	"sleep": regexp.MustCompile(`^\d{1,5}$`),
	"power": regexp.MustCompile(`^[01]$`),
	"plug":  regexp.MustCompile(`^([01]|failure)$`),
	"saver": regexp.MustCompile(`^\d{0,9}$`),
	"updates": regexp.MustCompile(`^AutomaticallyInstallMacOSUpdates=[01]? AutomaticCheckEnabled=[01]? ` +
		`AutomaticDownload=[01]? CriticalUpdateInstall=[01]? ConfigDataInstall=[01]?$`),
}

var onOff = regexp.MustCompile(`^(on|off)$`)

// Check refuses a value that no Mac has: it comes from a file and goes to root.
func (c Change) Check() error {
	valid := validValue[c.ID]
	if valid == nil {
		valid = onOff
	}
	if Name(c.ID) == "" || !valid.MatchString(c.Value) {
		return engine.Conflict("The value from before of “" + Name(c.ID) + "” cannot be read, so MacHarbor cannot put it back.")
	}
	return nil
}

// rootArgs are the arguments of rootScript.
func rootArgs(list []Change) ([]string, error) {
	var args []string
	for _, c := range list {
		if err := c.Check(); err != nil {
			return nil, err
		}
		if c.ID == "updates" {
			args = append(args, strings.Fields(c.Value)...)
		} else {
			args = append(args, c.ID+"="+c.Value)
		}
	}
	return args, nil
}

// Apps is the choice to open OrbStack and Tailscale at login. MacHarbor does
// that itself when launchd starts it.
type Apps struct {
	Get func() bool
	Set func(bool) error
}

// Mac is the System of this Mac.
func Mac(apps Apps) System {
	return System{
		Read: func(ctx context.Context) Facts { return Read(ctx, apps.Get()) },
		Change: func(ctx context.Context, c Change) error {
			switch c.ID {
			case "saver":
				return ScreenSaver(ctx, c.Value)
			case "apps":
				return apps.Set(c.Value == "on")
			}
			return errors.New("unknown item")
		},
		Admin: func(ctx context.Context, list []Change) error {
			args, err := rootArgs(list)
			if err != nil {
				return err
			}
			err = macadmin.Run(ctx, "MacHarbor wants to change how this Mac works as a server.", rootScript, args...)
			if errors.Is(err, macadmin.ErrNoWindow) {
				return errors.New(err.Error() + ". Use the command for a terminal")
			}
			return err
		},
		Open: func(ctx context.Context, id string) error {
			return macadmin.Exec(ctx, nil, "/usr/bin/open", settingsPlace[id])
		},
	}
}

var settingsPlace = map[string]string{
	"share":     "x-apple.systempreferences:com.apple.Sharing-Settings.extension",
	"auto":      "x-apple.systempreferences:com.apple.Users-Groups-Settings.extension",
	"filevault": "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?FileVault",
}

// ScreenSaver sets after how many seconds the screen saver starts: "0" is
// never, "" is what macOS does when nobody has chosen.
func ScreenSaver(ctx context.Context, seconds string) error {
	args := []string{"-currentHost", "write", "com.apple.screensaver", "idleTime", "-int", seconds}
	if seconds == "" {
		args = []string{"-currentHost", "delete", "com.apple.screensaver", "idleTime"}
	}
	return macadmin.Exec(ctx, nil, "/usr/bin/defaults", args...)
}

// Sudo sets password items from a terminal.
func Sudo(ctx context.Context, list []Change) error {
	args, err := rootArgs(list)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", append([]string{"/bin/sh", "-c", rootScript, "sh"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// NeedsPassword are the changes that need root.
func NeedsPassword(list []Change) []Change {
	return slices.DeleteFunc(slices.Clone(list), func(c Change) bool { s, ok := find(c.ID); return !ok || s.way != password })
}

// answers are what the commands print that tell the state of the Mac.
type answers struct {
	custom, caps, battery, services, login, fileVault, updates, saver string
	user                                                              string // who runs MacHarbor
}

// Read asks the Mac. None of the commands needs special rights.
func Read(ctx context.Context, apps bool) Facts {
	var a answers
	var wg sync.WaitGroup
	for out, cmd := range map[*string][]string{
		&a.custom:    {"/usr/bin/pmset", "-g", "custom"},
		&a.caps:      {"/usr/bin/pmset", "-g", "cap"},
		&a.battery:   {"/usr/bin/pmset", "-g", "batt"},
		&a.services:  {"/bin/launchctl", "print-disabled", "system"},
		&a.login:     {"/usr/sbin/sysadminctl", "-autologin", "status"},
		&a.fileVault: {"/usr/bin/fdesetup", "status"},
		&a.updates:   {"/usr/bin/defaults", "read", "/Library/Preferences/com.apple.SoftwareUpdate"},
		&a.saver:     {"/usr/bin/defaults", "-currentHost", "read", "com.apple.screensaver", "idleTime"},
	} {
		wg.Go(func() {
			raw, _ := exec.CommandContext(ctx, cmd[0], cmd[1:]...).CombinedOutput() // sysadminctl answers on stderr
			*out = string(raw)
		})
	}
	wg.Wait()
	if u, err := user.Current(); err == nil {
		a.user = u.Username
	}
	return a.facts(apps)
}

var number = regexp.MustCompile(`^\s*\d+\s*$`)

func (a answers) facts(apps bool) Facts {
	f := Facts{Set: map[string]bool{}, Unavailable: map[string]string{}, Before: map[string]string{}}
	f.MacBook = strings.Contains(a.battery, "InternalBattery")
	f.FileVault = strings.Contains(a.fileVault, "FileVault is On")

	// The part for the charger; a Mac without a battery has only that one.
	_, ac, _ := strings.Cut(a.custom, "AC Power:")
	ac, _, _ = strings.Cut(ac, "Battery Power:")
	power := func(key string) string { return match(ac, `(?m)^\s*`+key+`\s+(\d+)`) }
	can := func(key string) bool { return regexp.MustCompile(`(?m)^\s*` + key + `\s*$`).MatchString(a.caps) }

	f.Before["sleep"], f.Set["sleep"] = power("sleep"), power("sleep") == "0"
	f.Before["power"], f.Set["power"] = power("autorestart"), power("autorestart") == "1"
	f.Before["plug"], f.Set["plug"] = power("autorestartatconnect"), power("autorestartatconnect") == "1"
	// These two are one choice in macOS: never, after a power failure, or
	// always. "Always" includes the power failure and shows autorestart as 0.
	if f.Set["plug"] {
		f.Set["power"] = true
	} else if f.Set["power"] && f.Before["plug"] != "" {
		f.Before["plug"] = "failure"
	}
	switch {
	case f.MacBook:
		f.Unavailable["power"], f.Unavailable["plug"] = "A MacBook has its own battery.", "Only for Mac mini, iMac and Mac Studio."
	default:
		if !can("autorestart") {
			f.Unavailable["power"] = "This Mac has no such setting."
		}
		if !can("autorestartatconnect") {
			f.Unavailable["plug"] = "Needs macOS 26.5 on a newer desktop Mac."
		}
	}

	if saver := strings.TrimSpace(a.saver); number.MatchString(saver) {
		f.Before["saver"], f.Set["saver"] = saver, saver == "0"
	} else if strings.Contains(saver, "does not exist") {
		f.Before["saver"] = "" // nobody has chosen
	}

	var updates []string
	f.Set["updates"] = true
	for _, k := range []struct{ key, bad string }{
		{"AutomaticallyInstallMacOSUpdates", "1"}, {"AutomaticCheckEnabled", "0"}, {"AutomaticDownload", "0"},
		{"CriticalUpdateInstall", "0"}, {"ConfigDataInstall", "0"},
	} {
		v := match(a.updates, `(?m)^\s*`+k.key+` = (\d);`)
		if v == k.bad || v == "" && k.bad == "1" { // macOS installs updates unless it is told not to
			f.Set["updates"] = false
		}
		updates = append(updates, k.key+"="+v)
	}
	f.Before["updates"] = strings.Join(updates, " ")

	for id, service := range map[string]string{"ssh": "com.openssh.sshd", "share": "com.apple.screensharing"} {
		f.Set[id] = match(a.services, `"`+regexp.QuoteMeta(service)+`" => (enabled|false)`) != ""
	}
	f.Set["auto"] = a.user != "" && match(a.login, `(?m)Automatic login user: (\S+)\s*$`) == a.user && !f.FileVault
	f.Set["apps"] = apps
	for _, id := range []string{"ssh", "share", "auto", "apps"} {
		f.Before[id] = map[bool]string{true: "on", false: "off"}[f.Set[id]]
	}
	for _, id := range []string{"sleep", "power", "plug"} {
		if f.Before[id] == "" {
			delete(f.Before, id)
		}
	}
	// An answer that did not come is not a value to go back to.
	for _, from := range []struct {
		answer string
		ids    []string
	}{{a.custom, []string{"sleep", "power", "plug"}}, {a.saver, []string{"saver"}}, {a.updates, []string{"updates"}}, {a.services, []string{"ssh", "share"}}, {a.login, []string{"auto"}}} {
		if from.answer == "" {
			for _, id := range from.ids {
				delete(f.Before, id)
			}
		}
	}
	return f
}

func match(text, pattern string) string {
	if m := regexp.MustCompile(pattern).FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}
