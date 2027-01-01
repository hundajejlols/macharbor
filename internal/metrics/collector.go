package metrics

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/hoststats"
)

// Sampling, persistence and retention periods.
const (
	HostInterval      = 10 * time.Second
	WorkloadsInterval = 30 * time.Second
	SaveInterval      = 60 * time.Second
	// MaxIdle is how long a series without new samples is kept.
	MaxIdle = 30 * 24 * time.Hour

	workloadsTimeout = 20 * time.Second
)

// HostSource reads host statistics (hoststats.Sampler).
type HostSource interface {
	Sample(ctx context.Context) (hoststats.Snapshot, error)
}

// WorkloadSource lists workloads with their usage (engine.Registry).
type WorkloadSource interface {
	Snapshot(ctx context.Context) ([]engine.EngineStatus, []engine.Workload, error)
}

// Collector feeds a Store from the host and the workload engines, and keeps
// the store on disk. Zero optional fields get production defaults.
type Collector struct {
	Store    *Store
	Host     HostSource
	Registry WorkloadSource
	// Path is the file the store is saved to; empty disables saving.
	Path string
	// SaveEvery defaults to SaveInterval.
	SaveEvery time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
	// NewTicker defaults to a time.Ticker; the returned func stops it.
	NewTicker func(d time.Duration) (<-chan time.Time, func())
}

func realTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// LoadFile loads the store from the collector's path. A missing file is the
// normal first start; a corrupt one is logged and the store starts empty.
func (c *Collector) LoadFile() {
	if c.Path == "" {
		return
	}
	if err := c.Store.Load(c.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("could not load metrics history, starting from scratch", "err", err)
	}
}

func (c *Collector) save() {
	if c.Path == "" {
		return
	}
	if err := c.Store.Save(c.Path); err != nil {
		slog.Error("saving metrics history", "err", err)
	}
}

func (c *Collector) sampleHost(ctx context.Context) {
	snap, err := c.Host.Sample(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("host sample", "err", err)
		}
		return
	}
	c.Store.Add("host", c.Now(), map[string]float64{
		"cpu":       snap.CPUPercent,
		"memUsed":   float64(snap.MemUsed),
		"memTotal":  float64(snap.MemTotal),
		"diskUsed":  float64(snap.DiskUsed),
		"diskTotal": float64(snap.DiskTotal),
		"rx":        float64(snap.NetRxBps),
		"tx":        float64(snap.NetTxBps),
	})
}

func (c *Collector) sampleWorkloads(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, workloadsTimeout)
	defer cancel()
	started := c.Now()
	_, ws, err := c.Registry.Snapshot(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("objects sample", "err", err)
		}
		return
	}
	now := c.Now()
	for _, w := range ws {
		// Linux machines report no usage at all: no series, not even zeros
		// while they are stopped.
		if w.Kind == engine.KindMachine {
			continue
		}
		// Unknown stats are a gap, not a zero: skip running workloads
		// without stats (failed `docker stats`).
		switch w.State {
		case engine.StateStopped:
			// recorded as zero, like Proxmox
		case engine.StateRunning:
			if !w.HasStats {
				continue
			}
		default:
			continue
		}
		c.Store.AddSnapshot(w.ID, started, now, map[string]float64{
			"cpu": w.CPUPercent,
			"mem": float64(w.MemBytes),
		})
	}
}

// Run samples until ctx is done, then saves once and returns. Host and
// workload sampling run in separate goroutines so a slow engine CLI cannot
// delay host samples; saving happens only after both have stopped.
func (c *Collector) Run(ctx context.Context) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.SaveEvery <= 0 {
		c.SaveEvery = SaveInterval
	}
	if c.NewTicker == nil {
		c.NewTicker = realTicker
	}
	// The sampler's first reading is not a real one (CPU since boot,
	// network 0): take it now and discard it, so the first recorded host
	// sample is a delta over a full interval.
	if _, err := c.Host.Sample(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("host sample", "err", err)
	}
	loop := func(d time.Duration, fn func(context.Context)) func() {
		ch, stop := c.NewTicker(d)
		return func() {
			defer stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ch:
					fn(ctx)
				}
			}
		}
	}
	periodic := func(context.Context) {
		c.Store.Prune(c.Now(), MaxIdle)
		c.save()
	}
	loops := []func(){
		loop(HostInterval, c.sampleHost),
		loop(WorkloadsInterval, c.sampleWorkloads),
		loop(c.SaveEvery, periodic),
	}
	var wg sync.WaitGroup
	for _, l := range loops {
		wg.Add(1)
		go func() { defer wg.Done(); l() }()
	}
	wg.Wait()
	c.save()
}
