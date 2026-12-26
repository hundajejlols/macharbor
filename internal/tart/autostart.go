package tart

import (
	"context"
	"log/slog"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// SetAutoStart chooses whether a VM starts with the Mac. It works for VMs made
// with the tart command too.
func (p *Provider) SetAutoStart(ctx context.Context, id string, on bool) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	recs, err := p.cli.List(ctx)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if rec.Name != name {
			continue
		}
		meta, _, err := p.meta.load(name)
		if err != nil {
			return err
		}
		meta.Name, meta.AutoStart = name, on
		return p.meta.save(meta)
	}
	return engine.ErrNotFound
}

// AutoStart starts the VMs chosen to start with the Mac.
func (p *Provider) AutoStart(ctx context.Context, record engine.StartRecorder) {
	if !p.Status(ctx).Available {
		return
	}
	recs, err := p.cli.List(ctx)
	if err != nil {
		slog.Error("start VMs automatically", "engine", EngineName, "err", err)
		return
	}
	for _, rec := range recs {
		if ctx.Err() != nil {
			return
		}
		meta, _, err := p.meta.load(rec.Name)
		if err != nil {
			slog.Warn("load tart metadata", "vm", rec.Name, "err", err)
			continue
		}
		if !meta.AutoStart || rec.Running {
			continue
		}
		start := func() error { return p.Start(ctx, EngineName+"/"+string(engine.KindVM)+"/"+rec.Name) }
		if err := record(rec.Name, start); err != nil {
			slog.Error("start VM automatically", "vm", rec.Name, "err", err)
			continue
		}
		slog.Info("VM started automatically", "vm", rec.Name)
	}
}
