package netx

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func no() bool { return false }

func TestLANOnly(t *testing.T) {
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil, no)
	cases := map[string]int{
		"192.168.1.5:1234":         200,
		"10.1.2.3:1":               200,
		"172.16.0.1:1":             200,
		"172.31.255.255:1":         200,
		"172.32.0.1:1":             403,
		"127.0.0.1:1":              200,
		"[::1]:1":                  200,
		"169.254.1.1:1":            200,
		"[fe80::1]:1":              200,
		"[fd00::1]:1":              200,
		"[::ffff:192.168.1.5]:1":   200,
		"[::ffff:8.8.8.8]:1":       403,
		"8.8.8.8:1234":             403,
		"100.64.0.1:1":             403,
		"[2001:4860:4860::8888]:1": 403,
		"[fd7a:115c:a1e0::1]:1":    403,
		"[fe80::1%en0]:1":          200,
		"0.0.0.0:1":                403,
		"[::]:1":                   403,
		"224.0.0.1:1":              403,
		"garbage":                  403,
		"":                         403,
		"notanip:80":               403,
	}
	for addr, want := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%q: got %d want %d", addr, rec.Code, want)
		}
		if want == 403 {
			wantBody := `{"error":"Access is limited to the local network"}` + "\n"
			if strings.HasPrefix(addr, "100.64.") || strings.HasPrefix(addr, "[fd7a:") {
				wantBody = `{"error":"Tailscale access is off. Turn it on in the settings of the panel, from your home network."}` + "\n"
			}
			if rec.Body.String() != wantBody {
				t.Errorf("%q: body %q", addr, rec.Body.String())
			}
			if rec.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%q: content-type %q", addr, rec.Header().Get("Content-Type"))
			}
		}
	}
}

func TestLANOnlyIgnoresForwardedFor(t *testing.T) {
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil, no)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "8.8.8.8:1234"
	req.Header.Set("X-Forwarded-For", "192.168.1.5")
	req.Header.Set("X-Real-IP", "192.168.1.5")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal(rec.Code)
	}
}

func status(h http.Handler, addr string) int {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestLANOnlyAllowsOnLinkGlobalPrefix(t *testing.T) {
	local := func() []netip.Prefix {
		return []netip.Prefix{
			netip.MustParsePrefix("2001:db8:1:2::/64"),
			netip.MustParsePrefix("fd7a:115c:a1e0:ab12::/64"), // must never widen access
			netip.MustParsePrefix("100.64.0.0/10"),
		}
	}
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), local, no)
	cases := map[string]int{
		"[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:1": 200, // same /64 as a local interface
		"[2001:db8:1:3::1]:1":                  403, // neighbouring /64
		"[2001:4860:4860::8888]:1":             403, // foreign global IPv6
		"[fd7a:115c:a1e0:ab12::5]:1":           403, // Tailscale deny wins
		"100.64.0.1:1":                         403, // Tailscale CGNAT deny wins
		"192.168.1.5:1":                        200,
		"8.8.8.8:1":                            403,
	}
	for addr, want := range cases {
		if got := status(h, addr); got != want {
			t.Errorf("%s: got %d want %d", addr, got, want)
		}
	}
}

func TestOnLinkPrefixesFiltersInterfaces(t *testing.T) {
	cidr := func(s string) net.Addr {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		return n
	}
	up := net.FlagUp
	ifs := []ifaceAddrs{
		{Name: "en0", Flags: up, Addrs: []net.Addr{cidr("192.168.1.10/24"), cidr("2001:db8:1:2::10/64"), cidr("fe80::1/64")}},
		{Name: "lo0", Flags: up | net.FlagLoopback, Addrs: []net.Addr{cidr("127.0.0.1/8"), cidr("::1/128")}},
		{Name: "utun3", Flags: up | net.FlagPointToPoint, Addrs: []net.Addr{cidr("2001:db8:aa::1/64")}},
		{Name: "ipsec0", Flags: up, Addrs: []net.Addr{cidr("2001:db8:bb::1/64")}},
		{Name: "ppp0", Flags: up, Addrs: []net.Addr{cidr("2001:db8:cc::1/64")}},
		{Name: "en5", Flags: up, Addrs: []net.Addr{cidr("100.101.1.2/10"), cidr("fd7a:115c:a1e0::2/64")}},
		{Name: "bridge100", Flags: up, Addrs: []net.Addr{cidr("192.168.64.1/24")}},
		{Name: "en7", Flags: 0, Addrs: []net.Addr{cidr("2001:db8:dd::1/64")}},                  // down
		{Name: "en8", Flags: up, Addrs: []net.Addr{cidr("2001:db8::1/16"), cidr("9.9.9.9/0")}}, // absurdly wide
	}
	got := map[string]bool{}
	for _, p := range onLinkPrefixes(ifs) {
		got[p.String()] = true
	}
	want := []string{"192.168.1.0/24", "2001:db8:1:2::/64", "fe80::/64", "192.168.64.0/24"}
	if len(got) != len(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing %s in %v", w, got)
		}
	}
}

func TestCachedPrefixesRefreshesAtMostEvery30s(t *testing.T) {
	now := time.Unix(1000, 0)
	calls := 0
	f := cachedPrefixes(func() []netip.Prefix {
		calls++
		return []netip.Prefix{netip.MustParsePrefix("2001:db8::/64")}
	}, func() time.Time { return now })
	f()
	f()
	now = now.Add(29 * time.Second)
	f()
	if calls != 1 {
		t.Fatalf("calls = %d after 29 s", calls)
	}
	now = now.Add(2 * time.Second)
	if got := f(); len(got) != 1 || calls != 2 {
		t.Fatalf("calls = %d, got %v", calls, got)
	}
}

func TestLANOnlyTailscaleDisabledMessage(t *testing.T) {
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil, no)
	tsMsg := `{"error":"Tailscale access is off. Turn it on in the settings of the panel, from your home network."}` + "\n"
	lanMsg := `{"error":"Access is limited to the local network"}` + "\n"
	for addr, wantBody := range map[string]string{
		"100.101.102.103:1":     tsMsg,
		"[fd7a:115c:a1e0::5]:1": tsMsg,
		"8.8.8.8:1":             lanMsg,
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 403 || rec.Body.String() != wantBody {
			t.Errorf("%s: got %d %q", addr, rec.Code, rec.Body.String())
		}
	}
}

func TestLANOnlyTailscaleAllowed(t *testing.T) {
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil, func() bool { return true })
	for addr, want := range map[string]int{
		"100.101.102.103:1":     200,
		"[fd7a:115c:a1e0::5]:1": 200,
		"192.168.1.5:1":         200,
		"8.8.8.8:1":             403,
		"100.128.0.1:1":         403, // just outside CGNAT
	} {
		if got := status(h, addr); got != want {
			t.Errorf("%s: got %d want %d", addr, got, want)
		}
	}
}

func TestTailscaleAddrs(t *testing.T) {
	in := []netip.Addr{
		netip.MustParseAddr("192.168.1.5"),
		netip.MustParseAddr("100.101.102.103"),
		netip.MustParseAddr("fd7a:115c:a1e0::5"),
		netip.MustParseAddr("8.8.8.8"),
	}
	got := TailscaleAddrs(in)
	if len(got) != 2 || got[0].String() != "100.101.102.103" || got[1].String() != "fd7a:115c:a1e0::5" {
		t.Errorf("got %v", got)
	}
}

func TestLANOnlyFollowsTheChoice(t *testing.T) {
	allowed := false
	h := LANOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil, func() bool { return allowed })
	for _, want := range []int{403, 200, 403} {
		allowed = want == 200
		if got := status(h, "100.64.0.9:1"); got != want {
			t.Fatalf("allowed=%v: %d", allowed, got)
		}
	}
}

func TestIsLocalPeer(t *testing.T) {
	for addr, want := range map[string]bool{
		"10.0.0.5:1234": true, "127.0.0.1:1": true, "[fe80::1%en0]:1": true,
		"192.0.2.7:1": false, "100.64.0.1:1": false, "": false,
	} {
		if got := IsLocalPeer(addr, nil); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}
