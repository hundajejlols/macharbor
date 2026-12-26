package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/hundajejlols/macharbor/internal/execx"
)

// VMIDAssigner assigns persistent numeric VMIDs to workloads in place.
type VMIDAssigner interface {
	Assign([]Workload) error
}

// Registry routes workload operations to registered providers.
type Registry struct {
	providers []Provider
	vmids     VMIDAssigner
}

// NewRegistry builds a registry from providers.
func NewRegistry(ps ...Provider) *Registry {
	return &Registry{providers: ps}
}

// SetVMIDs configures an assigner called at the end of Snapshot.
func (r *Registry) SetVMIDs(a VMIDAssigner) {
	r.vmids = a
}

// Statuses returns the status of every provider (never nil).
func (r *Registry) Statuses(ctx context.Context) []EngineStatus {
	out := make([]EngineStatus, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p.Status(ctx))
	}
	return out
}

// A provider whose List fails is reported as unavailable (with a reason) and
// its workloads are omitted; the snapshot itself does not fail.
//
// Snapshot queries each provider's Status exactly once and lists workloads
// of the providers that reported Available. Workloads are sorted by Name;
// neither slice is nil, and every workload's Ports is non-nil.
func (r *Registry) Snapshot(ctx context.Context) ([]EngineStatus, []Workload, error) {
	sts := make([]EngineStatus, 0, len(r.providers))
	out := []Workload{}
	for _, p := range r.providers {
		st := p.Status(ctx)
		sts = append(sts, st)
		if !st.Available {
			continue
		}
		ws, err := p.List(ctx)
		if err != nil {
			// A failing provider degrades to "unavailable"; it must not
			// hide the other providers or the engine statuses.
			slog.Error("list workloads", "engine", p.Name(), "err", err)
			st.Available = false
			st.Reason = "Could not fetch the list"
			var ee *execx.ExitError
			if errors.As(err, &ee) {
				if line := firstLine(ee.Stderr, maxReasonRunes); line != "" {
					st.Reason += ": " + line
				}
			}
			sts[len(sts)-1] = st
			continue
		}
		out = append(out, ws...)
	}
	for i := range out {
		if out[i].Ports == nil {
			out[i].Ports = []string{}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if r.vmids != nil {
		if err := r.vmids.Assign(out); err != nil {
			slog.Error("assign vmids", "err", err)
		}
	}
	return sts, out, nil
}

// maxReasonRunes caps the stderr excerpt shown in an engine's Reason.
const maxReasonRunes = 200

// firstLine returns the first non-empty line of s, trimmed and cut to max
// runes (with "…" appended when cut).
func firstLine(s string, max int) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > max {
				return string(r[:max]) + "…"
			}
			return l
		}
	}
	return ""
}

// List merges workloads of all available providers, sorted by Name.
// The result is never nil.
func (r *Registry) List(ctx context.Context) ([]Workload, error) {
	_, ws, err := r.Snapshot(ctx)
	return ws, err
}

// Provider routes a full workload ID by the prefix before the first "/".
func (r *Registry) Provider(id string) (Provider, error) {
	prefix, _, ok := strings.Cut(id, "/")
	if ok {
		for _, p := range r.providers {
			if p.Name() == prefix {
				return p, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
}

// Creator returns the first registered provider that can create workloads.
func (r *Registry) Creator() (Creator, bool) {
	for _, p := range r.providers {
		if c, ok := p.(Creator); ok {
			return c, true
		}
	}
	return nil, false
}

// Projects returns the first registered provider that controls Compose projects.
func (r *Registry) Projects() (Projects, bool) {
	for _, p := range r.providers {
		if c, ok := p.(Projects); ok {
			return c, true
		}
	}
	return nil, false
}

// VMArchivers returns the engines whose virtual machines can be backed up.
func (r *Registry) VMArchivers() []VMArchiver {
	var out []VMArchiver
	for _, p := range r.providers {
		if a, ok := p.(VMArchiver); ok {
			out = append(out, a)
		}
	}
	return out
}

// VMCreators returns all registered providers that can create VMs (never nil).
func (r *Registry) VMCreators() []VMCreator {
	out := []VMCreator{}
	for _, p := range r.providers {
		if c, ok := p.(VMCreator); ok {
			out = append(out, c)
		}
	}
	return out
}

// VMCreator returns the registered VMCreator provider with the given engine name.
func (r *Registry) VMCreator(name string) (VMCreator, bool) {
	for _, p := range r.providers {
		if p.Name() == name {
			if c, ok := p.(VMCreator); ok {
				return c, true
			}
		}
	}
	return nil, false
}

// ISOLibrary returns the first registered provider with a library of ISO files.
func (r *Registry) ISOLibrary() (ISOLibrary, bool) {
	for _, p := range r.providers {
		if l, ok := p.(ISOLibrary); ok {
			return l, true
		}
	}
	return nil, false
}

// AutoStart starts the VMs chosen to start with the Mac, once per boot: a VM
// stopped by the user stays off when only MacHarbor restarts. The file at path
// remembers the last boot.
func (r *Registry) AutoStart(ctx context.Context, path, boot string, record StartRecorder) {
	if last, err := os.ReadFile(path); err == nil && boot != "" && string(last) == boot {
		return
	}
	var wg sync.WaitGroup
	for _, p := range r.providers {
		if a, ok := p.(AutoStarter); ok {
			wg.Go(func() { a.AutoStart(ctx, record) })
		}
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	if err := os.WriteFile(path, []byte(boot), 0o600); err != nil {
		slog.Error("remember the VM autostart", "err", err)
	}
}
