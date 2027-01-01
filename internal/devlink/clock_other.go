//go:build !linux

package devlink

import "time"

// sinceStart: the service runs on Linux only; this is for tests on a Mac.
func sinceStart() (boot string, up time.Duration, err error) {
	return "mac", time.Duration(time.Now().UnixNano()), nil
}
