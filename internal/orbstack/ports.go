package orbstack

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func (p *Provider) portConflict(port string) error {
	where := "this Mac"
	if p.c.Plain {
		where = "this device"
	}
	return &engine.ConflictError{Field: "ports", Detail: fmt.Sprintf("Something on %s already uses port %s. Choose another one.", where, port)}
}

// checkPorts refuses published ports ("[ip:]host:container[/proto]") that are in
// use. OrbStack itself starts such a container without an error when the port
// belongs to a program of the Mac, but the app cannot be reached.
func (p *Provider) checkPorts(ports []string) error {
	for _, spec := range ports {
		pair, proto, _ := strings.Cut(spec, "/")
		if proto == "" {
			proto = "tcp"
		}
		i := strings.LastIndex(pair, ":")
		if i < 0 || (proto != "tcp" && proto != "udp") {
			continue // docker picks the port
		}
		host := pair[:i]
		if !strings.Contains(host, ":") {
			host = ":" + host
		}
		if p.portTaken(proto, host) {
			return p.portConflict(host[strings.LastIndex(host, ":")+1:])
		}
	}
	return nil
}

// portTaken tries to listen on addr. Without an address in it, the port must be
// free for IPv4, for IPv6 and on this Mac itself: macOS allows different
// programs on each of them.
func portTaken(network, addr string) bool {
	tries := [][2]string{{network, addr}}
	if strings.HasPrefix(addr, ":") {
		tries = [][2]string{{network + "4", "0.0.0.0" + addr}, {network + "6", "[::]" + addr}, {network + "4", "127.0.0.1" + addr}}
	}
	for _, t := range tries {
		var c interface{ Close() error }
		var err error
		if network == "udp" {
			c, err = net.ListenPacket(t[0], t[1])
		} else {
			c, err = net.Listen(t[0], t[1])
		}
		if err == nil {
			c.Close()
		} else if errors.Is(err, syscall.EADDRINUSE) {
			return true
		}
	}
	return false
}

var allocatedRe = regexp.MustCompile(`Bind for \S+:(\d+) failed: port is already allocated`)

// portError names the port when docker could not start a container because
// another container has it; other errors stay as they are.
func (p *Provider) portError(err error) error {
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		if m := allocatedRe.FindStringSubmatch(ee.Stderr); m != nil {
			return p.portConflict(m[1])
		}
	}
	return err
}

// hostFolder prepares the folder of a volume. On a device "~" would be the home
// of the service, which nobody means.
func (p *Provider) hostFolder(volume string) (string, error) {
	if p.c.Plain && strings.HasPrefix(volume, "~") {
		return "", invalid("write the whole path of the folder, for example /srv/photos")
	}
	return expandHome(volume)
}

// expandHome replaces a leading "~/" of a volume: docker knows no "~".
func expandHome(volume string) (string, error) {
	rest, ok := strings.CutPrefix(volume, "~/")
	if !ok {
		return volume, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder: %w", err)
	}
	return filepath.Join(home, rest), nil
}
