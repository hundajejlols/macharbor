// Package hoststats samples CPU, memory, disk and network usage of the host.
package hoststats

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// dataVolume is the macOS user-data volume.
const dataVolume = "/System/Volumes/Data"

// Snapshot is one reading of the host's resource usage.
type Snapshot struct {
	CPUPercent float64 `json:"cpuPercent"`
	MemUsed    uint64  `json:"memUsed"`
	MemTotal   uint64  `json:"memTotal"`
	DiskUsed   uint64  `json:"diskUsed"`
	DiskTotal  uint64  `json:"diskTotal"`
	NetRxBps   uint64  `json:"netRxBps"`
	NetTxBps   uint64  `json:"netTxBps"`
	Uptime     uint64  `json:"uptime"`
	Hostname   string  `json:"hostname"`
}

// Sampler produces snapshots; safe for concurrent use. CPU and network
// figures are deltas since the previous call to Sample.
type Sampler struct {
	mu          sync.Mutex
	now         func() time.Time
	netCounters func(ctx context.Context) (rx, tx uint64, err error)

	haveSnap bool
	snap     Snapshot
	snapAt   time.Time

	haveNet  bool
	lastAt   time.Time
	lastRx   uint64
	lastTx   uint64
	hostname string
}

// NewSampler returns a Sampler reading the real host.
func NewSampler() *Sampler {
	return &Sampler{now: time.Now, netCounters: osNetCounters}
}

// virtual reports an interface whose traffic another one counts too: loopback
// and the ones that Docker makes on Linux.
func virtual(name string) bool {
	return name == "lo0" || name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "docker")
}

// osNetCounters sums byte counters of all real interfaces.
func osNetCounters(ctx context.Context) (uint64, uint64, error) {
	ios, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return 0, 0, err
	}
	var rx, tx uint64
	for _, io := range ios {
		if virtual(io.Name) {
			continue
		}
		rx += io.BytesRecv
		tx += io.BytesSent
	}
	return rx, tx, nil
}

// Sample reads the host. The first call reports 0 for network rates.
func (s *Sampler) Sample(ctx context.Context) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Several clients share one Sampler; deltas over tiny windows are noise.
	if s.haveSnap && s.now().Sub(s.snapAt) < minWindow {
		return s.snap, nil
	}
	snap, err := s.sample(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	s.haveSnap, s.snap, s.snapAt = true, snap, s.now()
	return snap, nil
}

// minWindow is the shortest interval between real samples.
const minWindow = time.Second

// sample takes a real reading; the caller holds s.mu.
func (s *Sampler) sample(ctx context.Context) (Snapshot, error) {
	var snap Snapshot

	// Interval 0: percent used since the previous call (first call: since boot).
	pcts, err := cpu.PercentWithContext(ctx, 0, false)
	if err != nil {
		return Snapshot{}, err
	}
	if len(pcts) > 0 {
		snap.CPUPercent = clamp(pcts[0], 0, 100)
	}

	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snap.MemTotal = vm.Total
	if vm.Available <= vm.Total {
		snap.MemUsed = vm.Total - vm.Available
	}

	du, err := disk.UsageWithContext(ctx, dataVolume)
	if err != nil {
		du, err = disk.UsageWithContext(ctx, "/")
		if err != nil {
			return Snapshot{}, err
		}
	}
	snap.DiskTotal, snap.DiskUsed = du.Total, du.Used

	rx, tx, err := s.netCounters(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	now := s.now()
	if s.haveNet {
		if el := now.Sub(s.lastAt).Seconds(); el > 0 {
			snap.NetRxBps = rate(s.lastRx, rx, el)
			snap.NetTxBps = rate(s.lastTx, tx, el)
		}
	}
	s.haveNet, s.lastAt, s.lastRx, s.lastTx = true, now, rx, tx

	if up, err := host.UptimeWithContext(ctx); err == nil {
		snap.Uptime = up
	}
	if s.hostname == "" {
		s.hostname, _ = os.Hostname()
	}
	snap.Hostname = s.hostname
	return snap, nil
}

// rate is bytes per second; counters that went backwards give 0.
func rate(prev, cur uint64, elapsed float64) uint64 {
	if cur < prev {
		return 0
	}
	return uint64(float64(cur-prev) / elapsed)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
