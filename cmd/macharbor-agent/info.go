package main

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/api"
	"github.com/hundajejlols/macharbor/internal/devices"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const infoTimeout = 5 * time.Second

func info(ctx context.Context, r execx.Runner, docker engine.Provider) api.DeviceInfo {
	// A Docker that hangs must not look like a device that is off.
	ctx, cancel := context.WithTimeout(ctx, infoTimeout)
	defer cancel()
	release, _ := os.ReadFile("/etc/os-release")
	_, err := os.Stat("/boot/dietpi")
	name, _ := os.Hostname()
	d := api.DeviceInfo{
		Protocol: devices.Protocol, Version: version, Name: name, Arch: runtime.GOARCH,
		System: systemName(release, err == nil), Docker: docker.Status(ctx),
	}
	d.MemoryMeasured = d.Docker.Available && memoryMeasured(ctx, r, "docker")
	d.Compose = hasCompose(ctx, r, "docker")
	return d
}

// systemName reads the name from /etc/os-release. DietPi calls itself Debian
// there.
func systemName(release []byte, dietPi bool) string {
	name := "Linux"
	for line := range strings.Lines(string(release)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
			if v = strings.Trim(v, `"'`); v != "" {
				name = v
			}
		}
	}
	if dietPi {
		return "DietPi, " + name
	}
	return name
}

func hasCompose(ctx context.Context, r execx.Runner, docker string) bool {
	_, err := r.Run(ctx, docker, "compose", "version")
	return err == nil
}

// memoryMeasured: some systems for the Raspberry Pi do not count the memory of
// containers.
func memoryMeasured(ctx context.Context, r execx.Runner, docker string) bool {
	out, err := r.Run(ctx, docker, "info", "--format", "{{.MemoryLimit}}")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
