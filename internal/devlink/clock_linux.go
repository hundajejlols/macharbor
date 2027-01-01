package devlink

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// sinceStart names this start of the device and how long it has been on. A
// Raspberry Pi has no clock of its own: the time of day can jump by years.
func sinceStart() (boot string, up time.Duration, err error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", 0, err
	}
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "", 0, err
	}
	first, _, _ := strings.Cut(string(raw), " ")
	s, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return "", 0, fmt.Errorf("/proc/uptime: %w", err)
	}
	return strings.TrimSpace(string(id)), time.Duration(s * float64(time.Second)), nil
}
