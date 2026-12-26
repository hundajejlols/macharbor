// Package qemu runs full virtual machines with QEMU and Apple's Hypervisor
// framework.
package qemu

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/config"
)

const firmwareCodeName = "edk2-aarch64-code.fd"

// firmwareVarsNames are the names of the UEFI variables template, newest first.
var firmwareVarsNames = []string{"edk2-aarch64-vars.fd", "edk2-arm-vars.fd"}

// Env holds the tools and firmware that QEMU VMs need.
type Env struct {
	QEMUBin, QEMUImgBin               string
	FirmwareCode, FirmwareVars        string
	SocketVMNetClient, SocketVMNetDir string
}

// DetectEnv checks that QEMU is installed and finds its UEFI firmware. The
// errors are written for the user.
func DetectEnv(cfg config.Config) (Env, error) {
	env := Env{
		QEMUBin:           cfg.QEMUBin,
		QEMUImgBin:        cfg.QEMUImgBin,
		SocketVMNetClient: cfg.SocketVMNetClient,
		SocketVMNetDir:    cfg.SocketVMNetDir,
	}
	bin, err := exec.LookPath(env.QEMUBin)
	if err != nil {
		return Env{}, errors.New("QEMU is not installed (see Programs in the panel)")
	}
	if _, err := exec.LookPath(env.QEMUImgBin); err != nil {
		return Env{}, errors.New("qemu-img is missing (brew reinstall qemu)")
	}
	// The firmware belongs to the QEMU version in use: a Homebrew bin folder
	// has it in ../share/qemu.
	dirs := []string{filepath.Join(filepath.Dir(filepath.Dir(bin)), "share", "qemu")}
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		dirs = append(dirs, filepath.Join(filepath.Dir(filepath.Dir(real)), "share", "qemu"))
	}
	for _, dir := range dirs {
		code := filepath.Join(dir, firmwareCodeName)
		if !isFile(code) {
			continue
		}
		for _, name := range firmwareVarsNames {
			if vars := filepath.Join(dir, name); isFile(vars) {
				env.FirmwareCode, env.FirmwareVars = code, vars
				return env, nil
			}
		}
	}
	return Env{}, errors.New("QEMU's UEFI firmware is missing (brew reinstall qemu)")
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// bridgeSockPrefix starts the socket names of socket_vmnet's bridged services,
// one per network interface. The plain "socket_vmnet" that Homebrew starts by
// default only shares the Mac's address.
const bridgeSockPrefix = "socket_vmnet.bridged."

func (e Env) bridgeSock(iface string) string {
	return filepath.Join(e.SocketVMNetDir, bridgeSockPrefix+iface)
}

// BridgeInterfaces returns the network interfaces that VMs can join directly.
func (e Env) BridgeInterfaces() []string {
	if _, err := exec.LookPath(e.SocketVMNetClient); err != nil {
		return nil
	}
	socks, _ := filepath.Glob(e.bridgeSock("*"))
	var out []string
	for _, sock := range socks {
		conn, err := net.DialTimeout("unix", sock, time.Second)
		if err != nil {
			continue
		}
		_ = conn.Close()
		out = append(out, strings.TrimPrefix(filepath.Base(sock), bridgeSockPrefix))
	}
	return out
}
