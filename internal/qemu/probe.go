package qemu

import (
	"encoding/binary"
	"net"
	"time"
)

const (
	probeEvery    = 30 * time.Second
	probeMaxHosts = 1024
)

// probeNetwork sends an empty packet to every address of the interface's
// network. The Mac then looks all of them up, so the addresses of VMs, which
// they get from the router, appear in its ARP table.
func probeNetwork(iface string) {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return
	}
	defer conn.Close()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		for i, ip := range subnetHosts(n) {
			_, _ = conn.WriteToUDP(nil, &net.UDPAddr{IP: ip, Port: 9}) // discard
			if i%32 == 31 {
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
}

// subnetHosts returns the host addresses of an IPv4 network of a usual size.
func subnetHosts(n *net.IPNet) []net.IP {
	base := n.IP.Mask(n.Mask).To4()
	ones, bits := n.Mask.Size()
	if base == nil || bits != 32 || bits-ones < 2 || 1<<(bits-ones) > probeMaxHosts {
		return nil
	}
	first := binary.BigEndian.Uint32(base)
	var out []net.IP
	for i := uint32(1); i < 1<<(bits-ones)-1; i++ {
		out = append(out, binary.BigEndian.AppendUint32(nil, first+i))
	}
	return out
}
