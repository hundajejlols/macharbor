package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/hundajejlols/macharbor/internal/update"
)

// exitUpdateRestart is the exit code of `serve` after an update. It is not 0,
// so the launchd agent (KeepAlive: SuccessfulExit=false) starts the new binary.
const exitUpdateRestart = 75

// newUpdateRunner makes the Runner behind the panel's Update button; a
// variable so that tests never replace their own binary.
var newUpdateRunner = func(ctx context.Context, c *update.Checker, exe string, restart func()) *update.Runner {
	return update.NewRunner(ctx, c, &update.Installer{Exe: exe, Current: version}, restart)
}

// underLaunchd reports whether launchd runs this process as the MacHarbor
// agent. The service name alone is not enough: a shell opened in the panel
// inherits it, and nobody would restart a server started there.
func underLaunchd(serviceName string, ppid int) bool {
	return serviceName == agentLabel && ppid == 1
}

// restartServer starts exe, the updated binary, in place of this process. The
// server must have shut down already. Under launchd the exit code asks the
// agent to do it; otherwise execve keeps the process, its terminal and its
// arguments, and returns only if it failed.
func restartServer(exe string, launchd bool, execve func(string, []string, []string) error, errw io.Writer) int {
	if launchd {
		return exitUpdateRestart
	}
	err := execve(exe, os.Args, os.Environ())
	fmt.Fprintln(errw, "Error: cannot start the new version:", err)
	return 1
}
