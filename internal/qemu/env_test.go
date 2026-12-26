package qemu

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/config"
)

// fakePrefix builds a Homebrew-like prefix with the given files, all executable.
func fakePrefix(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const (
	fwCode = "share/qemu/edk2-aarch64-code.fd"
	fwVars = "share/qemu/edk2-arm-vars.fd"
)

func prefixConfig(root string) config.Config {
	return config.Config{
		QEMUBin:    filepath.Join(root, "bin/qemu-system-aarch64"),
		QEMUImgBin: filepath.Join(root, "bin/qemu-img"),
	}
}

func TestDetectEnvFindsFirmwareNextToBinary(t *testing.T) {
	root := fakePrefix(t, "bin/qemu-system-aarch64", "bin/qemu-img", fwCode, fwVars)
	env, err := DetectEnv(prefixConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	if env.FirmwareCode != filepath.Join(root, fwCode) || env.FirmwareVars != filepath.Join(root, fwVars) {
		t.Fatalf("firmware = %q, %q", env.FirmwareCode, env.FirmwareVars)
	}
}

func TestDetectEnvReportsWhatIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		files      []string
	}{
		{"qemu", "Programs in the panel", nil},
		{"qemu-img", "qemu-img", []string{"bin/qemu-system-aarch64"}},
		{"firmware", "firmware", []string{"bin/qemu-system-aarch64", "bin/qemu-img", fwCode}},
	} {
		_, err := DetectEnv(prefixConfig(fakePrefix(t, tc.files...)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

func TestBridgeInterfaces(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mhb") // short: Unix socket paths are limited to 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	env := Env{SocketVMNetClient: filepath.Join(dir, "client"), SocketVMNetDir: dir}
	listen := func(name string) net.Listener {
		t.Helper()
		ln, err := net.Listen("unix", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	bridge := listen("socket_vmnet.bridged.en0")
	if ifs := env.BridgeInterfaces(); len(ifs) != 0 {
		t.Fatalf("without the client: %q", ifs)
	}
	if err := os.WriteFile(env.SocketVMNetClient, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	listen("socket_vmnet") // Homebrew's default service shares the Mac's address: no bridge
	if ifs := env.BridgeInterfaces(); len(ifs) != 1 || ifs[0] != "en0" {
		t.Fatalf("interfaces = %q, want en0", ifs)
	}
	bridge.(*net.UnixListener).SetUnlinkOnClose(false)
	bridge.Close()
	if ifs := env.BridgeInterfaces(); len(ifs) != 0 {
		t.Fatalf("with a dead service: %q", ifs)
	}
}

func TestDetectEnvAcceptsNewFirmwareName(t *testing.T) {
	const vars = "share/qemu/edk2-aarch64-vars.fd" // QEMU 11.2
	root := fakePrefix(t, "bin/qemu-system-aarch64", "bin/qemu-img", fwCode, vars)
	env, err := DetectEnv(prefixConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	if env.FirmwareVars != filepath.Join(root, vars) {
		t.Fatalf("vars = %q", env.FirmwareVars)
	}
}
