package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// isExecutableFile reports whether p is an absolute path to an executable
// regular file (symlinks are followed via os.Stat).
func isExecutableFile(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// resolveHostShell returns envShell if it points to an executable file, or the
// first usable entry in fallbacks.
func resolveHostShell(envShell string, fallbacks []string) (string, error) {
	if isExecutableFile(envShell) {
		return envShell, nil
	}
	for _, fb := range fallbacks {
		if isExecutableFile(fb) {
			return fb, nil
		}
	}
	return "", errors.New("no usable login shell found")
}

// defaultHostShell resolves the macOS login shell ($SHELL -> /bin/zsh -> /bin/sh)
// and builds a ConsoleSpec starting in the user's home directory.
func defaultHostShell() (engine.ConsoleSpec, error) {
	return defaultHostShellWith("", "")
}

// defaultHostShellWith resolves the macOS login shell ($SHELL -> /bin/zsh -> /bin/sh)
// and builds a ConsoleSpec starting in the user's home directory, setting
// PATH (with binDir appended if non-empty) and MACHARBOR_DATA_DIR when non-empty.
func defaultHostShellWith(dataDir, binDir string) (engine.ConsoleSpec, error) {
	envShell := os.Getenv("SHELL")
	sh, err := resolveHostShell(envShell, []string{"/bin/zsh", "/bin/sh"})
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	home, _ := os.UserHomeDir()
	spec := engine.ConsoleSpec{
		Argv: []string{sh, "-l"},
		Dir:  home,
	}
	if envShell != sh {
		spec.Env = append(spec.Env, "SHELL="+sh)
	}
	if binDir != "" {
		spec.Env = append(spec.Env, "PATH="+appendPath(os.Getenv("PATH"), binDir))
	}
	if dataDir != "" {
		spec.Env = append(spec.Env, "MACHARBOR_DATA_DIR="+dataDir)
	}
	return spec, nil
}

// appendPath appends dir to curPath unless dir is already listed in
// filepath.SplitList(curPath).
func appendPath(curPath, dir string) string {
	if dir == "" {
		return curPath
	}
	if curPath == "" {
		return dir
	}
	if slices.Contains(filepath.SplitList(curPath), dir) {
		return curPath
	}
	return curPath + string(os.PathListSeparator) + dir
}

// hostPromptName returns the hostname shown in the host shell login prompt.
func hostPromptName(opt string, hostFn func() (string, error)) string {
	if name := strings.TrimSpace(opt); name != "" {
		return name
	}
	if hostFn != nil {
		if h, err := hostFn(); err == nil {
			if name := strings.TrimSpace(h); name != "" {
				return name
			}
		}
	}
	return "host"
}

// handleHostConsole serves GET /api/host/console: a WebSocket relaying a
// macOS host login shell behind the panel account prompt.
func (s *server) handleHostConsole(w http.ResponseWriter, r *http.Request) {
	s.serveConsole(w, r,
		func(context.Context) (consoleTarget, loginPlan) {
			target := consoleTarget{
				promptName: hostPromptName(s.opts.HostName, os.Hostname),
				auditID:    "host",
				hintLine:   hostConsoleLoginLine,
			}
			plan := loginPlan{
				method: loginPanel,
				check:  s.opts.Auth.Check,
			}
			return target, plan
		},
		s.opts.HostShell,
		func(_ context.Context, code int) (websocket.StatusCode, string) {
			return closeForExit(code, true)
		},
	)
}
