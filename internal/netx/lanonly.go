// Package netx holds network helpers: local TLS certificates and the
// LAN-only access guard.
package netx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

var lanPrefixes = func() []netip.Prefix {
	var ps []netip.Prefix
	for _, s := range []string{
		"127.0.0.0/8", "::1/128",
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"169.254.0.0/16", "fe80::/10", "fc00::/7",
	} {
		ps = append(ps, netip.MustParsePrefix(s))
	}
	return ps
}()

// tailscaleULA is Tailscale's IPv6 range; it sits inside fc00::/7 but is not
// treated as local. tailscaleCGNAT is the IPv4 range Tailscale assigns. Peers
// in either range are allowed only when LANOnly is told allowTailscale.
var (
	tailscaleULA   = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	tailscaleCGNAT = netip.MustParsePrefix("100.64.0.0/10")
)

func isTailscale(ip netip.Addr) bool {
	return tailscaleULA.Contains(ip) || tailscaleCGNAT.Contains(ip)
}

// TailscaleAddrs returns the addresses of ips that lie in the Tailscale ranges.
func TailscaleAddrs(ips []netip.Addr) []netip.Addr {
	var out []netip.Addr
	for _, ip := range ips {
		if ip = ip.Unmap().WithZone(""); isTailscale(ip) {
			out = append(out, ip)
		}
	}
	return out
}

// IsTailscalePeer reports whether remoteAddr ("ip:port") is a Tailscale peer.
func IsTailscalePeer(remoteAddr string) bool {
	ip, ok := parsePeer(remoteAddr)
	return ok && isTailscale(ip)
}

// IsLocalPeer reports whether remoteAddr ("ip:port") is on a local network; see
// LANOnly for local.
func IsLocalPeer(remoteAddr string, local func() []netip.Prefix) bool {
	ip, ok := parsePeer(remoteAddr)
	return ok && isLAN(ip, local)
}

func parsePeer(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap().WithZone(""), true
}

func isLAN(ip netip.Addr, local func() []netip.Prefix) bool {
	if isTailscale(ip) {
		return false
	}
	for _, p := range lanPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	if local != nil {
		for _, p := range local() {
			if p.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// LANOnly rejects requests whose TCP peer is not on a local network: the
// private/link-local ranges, plus any on-link prefix reported by local (the
// host's own interface prefixes, which covers same-LAN clients using global
// IPv6 addresses). local may be nil. Tailscale peers (100.64.0.0/10 and
// fd7a:115c:a1e0::/48) are allowed only while allowTailscale, asked on each
// request, says true; otherwise they get a dedicated 403 message. It looks at RemoteAddr only; proxy headers
// such as X-Forwarded-For are ignored because any client can forge them.
func LANOnly(next http.Handler, local func() []netip.Prefix, allowTailscale func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, ok := parsePeer(r.RemoteAddr)
		if ok && (isLAN(ip, local) || (isTailscale(ip) && allowTailscale())) {
			next.ServeHTTP(w, r)
			return
		}
		msg := "Access is limited to the local network"
		if ok && isTailscale(ip) {
			msg = "Tailscale access is off. Turn it on in the settings of the panel, from your home network."
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"` + msg + `"}` + "\n"))
	})
}

// LocalPrefixes returns the on-link prefixes of the host's interfaces (see
// onLinkPrefixes), re-reading the interfaces at most every 30 s.
func LocalPrefixes() func() []netip.Prefix {
	return cachedPrefixes(func() []netip.Prefix {
		ifs, err := net.Interfaces()
		if err != nil {
			return nil
		}
		var all []ifaceAddrs
		for _, i := range ifs {
			addrs, err := i.Addrs()
			if err != nil {
				continue
			}
			all = append(all, ifaceAddrs{Name: i.Name, Flags: i.Flags, Addrs: addrs})
		}
		return onLinkPrefixes(all)
	}, time.Now)
}

const prefixRefresh = 30 * time.Second

func cachedPrefixes(load func() []netip.Prefix, now func() time.Time) func() []netip.Prefix {
	var (
		mu      sync.Mutex
		cached  []netip.Prefix
		fetched time.Time
		valid   bool
	)
	return func() []netip.Prefix {
		mu.Lock()
		defer mu.Unlock()
		if t := now(); !valid || t.Sub(fetched) >= prefixRefresh || t.Before(fetched) {
			cached, fetched, valid = load(), t, true
		}
		return cached
	}
}

type ifaceAddrs struct {
	Name  string
	Flags net.Flags
	Addrs []net.Addr
}

// onLinkPrefixes turns interface addresses into on-link prefixes (address
// masked by its netmask). It skips interfaces that are down, loopback and
// tunnel/VPN interfaces (utun*, ipsec*, ppp*), anything overlapping the
// Tailscale ranges, and implausibly wide prefixes (shorter than /8 for IPv4
// or /48 for IPv6) so a misconfigured mask cannot open the panel to the
// internet.
func onLinkPrefixes(ifs []ifaceAddrs) []netip.Prefix {
	var out []netip.Prefix
	seen := map[netip.Prefix]bool{}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(i.Name, "utun") || strings.HasPrefix(i.Name, "ipsec") || strings.HasPrefix(i.Name, "ppp") {
			continue
		}
		for _, a := range i.Addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			ones, bits := ipn.Mask.Size()
			if ip.Is4() && bits == 128 && ones >= 96 { // IPv4 with a 16-byte mask
				ones, bits = ones-96, 32
			}
			if bits == 0 || (ip.Is4() && bits != 32) || (ip.Is6() && bits != 128) {
				continue
			}
			if (ip.Is4() && ones < 8) || (ip.Is6() && ones < 48) {
				continue
			}
			p, err := ip.Prefix(ones)
			if err != nil || p.Overlaps(tailscaleULA) || p.Overlaps(tailscaleCGNAT) || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
