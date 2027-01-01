package orbstack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// projectRe is the rule of Docker Compose for project names.
var projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ProjectContainers returns the workload IDs of the containers of a Compose
// project, or ErrNotFound when it has none.
func (p *Provider) ProjectContainers(ctx context.Context, project string) ([]string, error) {
	notFound := fmt.Errorf("%w: project %q", engine.ErrNotFound, project)
	if !projectRe.MatchString(project) {
		return nil, notFound
	}
	rows, err := p.c.ps(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		if parseLabels(r.Labels)["com.docker.compose.project"] == project {
			ids = append(ids, p.Name()+"/"+string(engine.KindContainer)+"/"+r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, notFound
	}
	return ids, nil
}

func (p *Provider) StartProject(ctx context.Context, project string) error {
	return p.compose(ctx, project, "start")
}

func (p *Provider) StopProject(ctx context.Context, project string) error {
	return p.compose(ctx, project, "stop")
}

func (p *Provider) RestartProject(ctx context.Context, project string) error {
	return p.compose(ctx, project, "restart")
}

// RemoveProject deletes the containers and networks of a project, and the
// compose file when the project was created here: the file would block the name.
// Volumes stay, and so does everything else in the folder of the project.
func (p *Provider) RemoveProject(ctx context.Context, project string) error {
	if err := p.compose(ctx, project, "down", "--remove-orphans"); err != nil {
		return err
	}
	left, err := p.c.composeProjectExists(ctx, project)
	if err != nil {
		return err
	}
	if left {
		return engine.Conflict("Some containers of this project could not be deleted")
	}
	dir := filepath.Join(p.composeDir, project)
	if err := os.Remove(filepath.Join(dir, "compose.yaml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete the compose file: %w", err)
	}
	_ = os.Remove(dir) // fails (harmlessly) unless the folder is empty
	return nil
}

// ContainerList returns the containers without their CPU and memory use.
func (p *Provider) ContainerList(ctx context.Context) ([]engine.Workload, error) {
	return p.c.list(ctx)
}

// VolumeNames returns the names of all volumes.
func (p *Provider) VolumeNames(ctx context.Context) ([]string, error) {
	out, err := p.c.run(ctx, "volume", "ls", "-q")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// HasProjectFile reports whether a project was created here and not deleted.
func (p *Provider) HasProjectFile(project string) bool {
	_, path := p.composeFile(project)
	_, err := os.Lstat(path)
	return err == nil
}

// PortTaken reports whether a program of this computer uses the TCP port.
func (p *Provider) PortTaken(port int) bool { return p.portTaken("tcp", ":"+strconv.Itoa(port)) }

const detailsFormat = `{"created":{{json .Created}},"started":{{json .State.StartedAt}},"running":{{json .State.Running}},"mounts":{{json .Mounts}}}`

// Details implements engine.Detailer for containers.
func (p *Provider) Details(ctx context.Context, ids []string) (engine.Details, error) {
	args := []string{"inspect", "--type", "container", "--format", detailsFormat}
	for _, id := range ids {
		kind, native, err := p.route(id)
		if err != nil {
			return engine.Details{}, err
		}
		if kind != engine.KindContainer {
			return engine.Details{}, engine.ErrUnsupported
		}
		args = append(args, native)
	}
	if len(ids) == 0 {
		return engine.Details{}, engine.ErrNotFound
	}
	out, err := p.c.run(ctx, args...)
	if err != nil {
		return engine.Details{}, err
	}
	var d engine.Details
	folders := map[string]bool{}
	for _, line := range splitLines(out) {
		var c struct {
			Created, Started time.Time
			Running          bool
			Mounts           []struct{ Type, Source string }
		}
		if err := json.Unmarshal(line, &c); err != nil {
			return engine.Details{}, fmt.Errorf("parse docker inspect: %w", err)
		}
		if d.Created.IsZero() || c.Created.Before(d.Created) {
			d.Created = c.Created
		}
		if c.Running && c.Started.After(d.StartedAt) {
			d.StartedAt = c.Started
		}
		for _, m := range c.Mounts {
			if m.Type == "bind" {
				folders[m.Source] = true
			}
		}
	}
	d.Folders = slices.AppendSeq([]string{}, maps.Keys(folders))
	slices.Sort(d.Folders)
	return d, nil
}

// compose runs a Docker Compose command on a whole project. Compose finds the
// containers and their order by their labels, so the file is not needed. It
// also succeeds for a project that does not exist: see ProjectContainers.
func (p *Provider) compose(ctx context.Context, project string, command ...string) error {
	if !projectRe.MatchString(project) {
		return fmt.Errorf("%w: project %q", engine.ErrNotFound, project)
	}
	_, err := p.c.run(ctx, append([]string{"compose", "-p", project}, command...)...)
	return err
}
