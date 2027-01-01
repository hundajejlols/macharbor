package devices

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/hoststats"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

type payload struct {
	Engines   []engine.EngineStatus `json:"engines"`
	Workloads []engine.Workload     `json:"workloads"`
}

// follow keeps a connection to d until ctx ends.
func (m *Manager) follow(ctx context.Context, d *device) {
	wait := retryFirst
	for {
		began := time.Now()
		err := m.listen(ctx, d)
		if ctx.Err() != nil {
			return
		}
		link := Offline
		if errors.Is(err, ErrRefused) {
			link = Refused
		}
		first := false
		m.update(d, func(s *State) {
			s.Blocked = Blocked(err)
			if first = s.Link != link; !first {
				return
			}
			if s.Link == Online || s.Since == nil {
				now := time.Now().UTC()
				s.Since = &now
			}
			s.Link, s.Host = link, nil
		})
		if first {
			slog.Warn("A device is not connected", "device", d.ID, "err", err)
		}
		if time.Since(began) > retryMax { // it was connected
			wait = retryFirst
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, retryMax)
	}
}

// listen reads the events of d until the connection ends.
func (m *Manager) listen(ctx context.Context, d *device) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A device without power says nothing at all.
	silence := time.AfterFunc(quiet, cancel)
	defer silence.Stop()

	info, err := readInfo(ctx, d.client, d.Address)
	if err != nil {
		return err
	}
	resp, err := do(ctx, d.client, d.Address, http.MethodGet, "/api/events", nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the device answered with status %d", resp.StatusCode)
	}
	docker := info.Docker.Available
	m.update(d, func(s *State) { s.Link, s.Since, s.Blocked, s.Info = Online, nil, false, &info })

	var asked time.Time
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 64<<10), maxEvent)
	event := ""
	for lines.Scan() {
		silence.Reset(quiet)
		line := lines.Bytes()
		if name, ok := bytes.CutPrefix(line, []byte("event: ")); ok {
			event = string(name)
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			continue
		}
		switch event {
		case "host":
			var h hoststats.Snapshot
			if json.Unmarshal(data, &h) == nil {
				m.setHost(d, &h)
			}
		case "workloads":
			var p payload
			if json.Unmarshal(data, &p) == nil {
				m.setList(d, p)
				// What it can do is not known until Docker runs.
				if len(p.Engines) > 0 && p.Engines[0].Available != docker && time.Since(asked) > infoPause {
					asked = time.Now()
					if fresh, err := readInfo(ctx, d.client, d.Address); err == nil {
						docker = fresh.Docker.Available
						m.update(d, func(s *State) { s.Info = &fresh })
					}
				}
			}
		}
	}
	if err := lines.Err(); err != nil {
		return Explain(err)
	}
	return ErrNoAnswer
}

func (m *Manager) setHost(d *device, h *hoststats.Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.state.Host = h
	m.tellLocked()
}

func vmidPrefix(id string) string { return "device-" + id + "/" }

// numberKey is where the number of an object on a device is stored.
func numberKey(id string, w engine.Workload) string {
	return vmid.Key(vmidPrefix(id)+w.Engine, w.Kind, w.Name)
}

const maxApps = 1000

// A name or ID of Docker. The browser puts them into addresses, where
// something like ".." would lead to an object on the Mac.
var (
	appID   = regexp.MustCompile(`^docker/container/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)
	appName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)
)

// setList takes a new list. Only what a device can have gets in.
func (m *Manager) setList(d *device, p payload) {
	list := []engine.Workload{}
	seen := map[string]bool{}
	for _, w := range p.Workloads {
		ok := appID.MatchString(w.ID) && appName.MatchString(w.Name) && (w.ComposeProject == "" || appName.MatchString(w.ComposeProject))
		if ok && !seen[w.ID] && len(list) < maxApps && w.Engine == "docker" && w.Kind == engine.KindContainer {
			seen[w.ID] = true
			w.VMID = 0
			list = append(list, w)
		}
	}
	m.mu.Lock()
	current := slices.Contains(m.list, d)
	m.mu.Unlock()
	if !current { // removed or replaced meanwhile
		return
	}
	if m.vmids != nil {
		for i := range list {
			list[i].Engine = vmidPrefix(d.ID) + "docker"
		}
		if err := m.vmids.Assign(list); err != nil {
			slog.Error("devices: numbers", "err", err)
		}
		for i := range list {
			list[i].Engine = "docker"
		}
	}
	if p.Engines == nil {
		p.Engines = []engine.EngineStatus{}
	}
	now := time.Now().UTC()
	m.update(d, func(s *State) {
		// Without Docker there is no list; the last one is still of use.
		down := len(p.Engines) > 0 && !p.Engines[0].Available
		if !down || len(list) > 0 {
			s.Workloads, s.Listed = list, &now
		}
		s.Engines = p.Engines
	})
}

// Refresh asks a device for its list now, after something was changed on it.
func (m *Manager) Refresh(ctx context.Context, id string) error {
	d := m.find(id)
	if d == nil {
		return ErrNotFound
	}
	var p payload
	if err := getJSON(ctx, d.client, d.Address, "/api/workloads", &p); err != nil {
		return err
	}
	m.setList(d, p)
	return nil
}

// Forget drops the numbers of deleted objects.
func (m *Manager) Forget(id string, gone []engine.Workload) {
	if m.vmids == nil {
		return
	}
	for _, w := range gone {
		if err := m.vmids.Delete(numberKey(id, w)); err != nil {
			slog.Error("devices: forget a number", "err", err)
		}
	}
}
