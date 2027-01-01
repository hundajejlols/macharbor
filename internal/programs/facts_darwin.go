package programs

import "syscall"

// macFacts tells an Apple chip, also when Rosetta runs us, and the version of macOS.
func macFacts() (arm bool, version string) {
	v, err := syscall.SysctlUint32("hw.optional.arm64")
	version, _ = syscall.Sysctl("kern.osproductversion")
	return err == nil && v == 1, version
}
