package hoststats

import (
	"context"
	"testing"
	"time"
)

func TestSampleSane(t *testing.T) {
	s := NewSampler()
	snap, err := s.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.MemTotal == 0 || snap.MemUsed > snap.MemTotal {
		t.Fatalf("mem %d/%d", snap.MemUsed, snap.MemTotal)
	}
	if snap.CPUPercent < 0 || snap.CPUPercent > 100 {
		t.Fatalf("cpu %v", snap.CPUPercent)
	}
	if snap.DiskTotal == 0 {
		t.Fatal("disk total 0")
	}
}

func TestNetRateFirstSampleZero(t *testing.T) {
	s := NewSampler()
	snap, err := s.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.NetRxBps != 0 || snap.NetTxBps != 0 {
		t.Fatalf("first sample rates %d/%d", snap.NetRxBps, snap.NetTxBps)
	}
}

func TestNetRateDeltaAndReset(t *testing.T) {
	s := NewSampler()
	clock := time.Unix(1000, 0)
	s.now = func() time.Time { return clock }
	rx, tx := uint64(1000), uint64(500)
	s.netCounters = func(context.Context) (uint64, uint64, error) { return rx, tx, nil }

	if snap, _ := s.Sample(context.Background()); snap.NetRxBps != 0 {
		t.Fatal("first must be 0")
	}
	clock = clock.Add(2 * time.Second)
	rx, tx = 5000, 2500
	snap, _ := s.Sample(context.Background())
	if snap.NetRxBps != 2000 || snap.NetTxBps != 1000 {
		t.Fatalf("rates %d/%d", snap.NetRxBps, snap.NetTxBps)
	}
	clock = clock.Add(2 * time.Second)
	rx, tx = 10, 10 // counters reset
	snap, _ = s.Sample(context.Background())
	if snap.NetRxBps != 0 || snap.NetTxBps != 0 {
		t.Fatalf("reset rates %d/%d", snap.NetRxBps, snap.NetTxBps)
	}
}

func TestSampleConcurrent(t *testing.T) {
	s := NewSampler()
	done := make(chan struct{})
	for i := 0; i < 4; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 3; j++ {
				if _, err := s.Sample(context.Background()); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	for i := 0; i < 4; i++ {
		<-done
	}
}

func TestSampleMinWindowCaches(t *testing.T) {
	s := NewSampler()
	clock := time.Unix(1000, 0)
	s.now = func() time.Time { return clock }
	calls, rx := 0, uint64(0)
	s.netCounters = func(context.Context) (uint64, uint64, error) { calls++; return rx, 0, nil }

	a, _ := s.Sample(context.Background())
	clock = clock.Add(100 * time.Millisecond)
	rx = 99999
	b, _ := s.Sample(context.Background())
	if calls != 1 || a != b {
		t.Fatalf("calls %d, %v vs %v", calls, a, b)
	}
	clock = clock.Add(time.Second)
	if _, _ = s.Sample(context.Background()); calls != 2 {
		t.Fatalf("calls %d", calls)
	}
}

func TestVirtualInterfacesAreNotCountedTwice(t *testing.T) {
	for name, want := range map[string]bool{"lo": true, "lo0": true, "docker0": true, "br-1a2b": true, "veth12": true, "eth0": false, "en0": false, "wlan0": false, "bridge100": false} {
		if virtual(name) != want {
			t.Error(name)
		}
	}
}
