package orbstack

import (
	"context"
	"fmt"
	"regexp"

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
			ids = append(ids, EngineName+"/"+string(engine.KindContainer)+"/"+r.ID)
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

// compose runs a Docker Compose command on a whole project. Compose finds the
// containers and their order by their labels, so the file is not needed. It
// also succeeds for a project that does not exist: see ProjectContainers.
func (p *Provider) compose(ctx context.Context, project, command string) error {
	if !projectRe.MatchString(project) {
		return fmt.Errorf("%w: project %q", engine.ErrNotFound, project)
	}
	_, err := p.c.run(ctx, "compose", "-p", project, command)
	return err
}
