package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/devlink"
)

// state opens the files of a service that has run before. The commands never
// make its folder: it would belong to the wrong account.
func state(dir string) (*devlink.State, error) {
	_, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("the service has not run yet (no folder %s)", dir)
	case errors.Is(err, os.ErrPermission):
		return nil, errors.New("run this command with sudo")
	case err != nil:
		return nil, err
	}
	return devlink.OpenState(dir), nil
}

// portFile tells the other commands where the service listens.
const portFile = "port"

func servicePort(dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, portFile)); err == nil && len(b) > 0 {
		return string(b)
	}
	return strconv.Itoa(devlink.Port)
}

func serviceRuns(port string) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 2*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func pair(dir string, out io.Writer) error {
	st, err := state(dir)
	if err != nil {
		return err
	}
	_, paired, err := st.Panel()
	if err != nil {
		return err
	}
	code, err := st.OpenCode()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "In the MacHarbor panel choose Add device and enter:")
	fmt.Fprintln(out)
	port := servicePort(dir)
	list := addresses()
	if len(list) == 0 {
		fmt.Fprintln(out, "  Address: none, this device has no network")
	}
	for i, a := range list {
		if port != strconv.Itoa(devlink.Port) {
			a = net.JoinHostPort(a, port)
		}
		label := "Address:"
		if i > 0 {
			label = "     or:"
		}
		fmt.Fprintln(out, " ", label, a)
	}
	fmt.Fprintln(out, "  Code:   ", code)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The code works once, for 10 minutes. Whoever has it can control this device.")
	if !serviceRuns(port) {
		fmt.Fprintln(out, "Warning: the service does not run. Start it: sudo systemctl start macharbor-agent")
	}
	if paired {
		fmt.Fprintln(out, "This device is paired already. The new panel will replace the old one.")
	}
	return nil
}

func unpair(dir string, out io.Writer) error {
	st, err := state(dir)
	if err != nil {
		return err
	}
	if err := st.Forget(); err != nil {
		return err
	}
	fmt.Fprintln(out, "This device trusts no panel now. Containers keep running.")
	return nil
}

func status(dir string, out io.Writer) error {
	st, err := state(dir)
	if err != nil {
		return err
	}
	_, paired, err := st.Panel()
	if err != nil {
		return err
	}
	if paired {
		fmt.Fprintln(out, "Paired with a panel.")
	} else {
		fmt.Fprintln(out, "Not paired. Run: sudo macharbor-agent pair")
	}
	if st.Waiting() {
		fmt.Fprintln(out, "A code is open.")
	}
	return nil
}

// addresses are where a panel can find this device. IPv6 is for a device
// without the other kind.
func addresses() []string {
	var out, v6 []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || ofDocker(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			switch {
			case !ok || n.IP.IsLinkLocalUnicast():
			case n.IP.To4() != nil:
				out = append(out, n.IP.String())
			default:
				v6 = append(v6, n.IP.String())
			}
		}
	}
	if len(out) == 0 {
		return v6
	}
	return out
}

func ofDocker(name string) bool {
	return name == "docker0" || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth")
}
