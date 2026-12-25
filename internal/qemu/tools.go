package qemu

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// freeFloor is the disk space that must stay free for the Mac itself.
const freeFloor = 5 << 30

// runTool runs a helper; its stderr becomes the error.
func runTool(ctx context.Context, stdout io.Writer, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// checkFree fails when writing need bytes next to path would leave the Mac
// with too little disk space.
func checkFree(path string, need int64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(path), &st); err != nil {
		return err
	}
	if int64(st.Bavail)*int64(st.Bsize)-need < freeFloor {
		return engine.Conflict("not enough free disk space: at least 5 GB must stay free")
	}
	return nil
}
