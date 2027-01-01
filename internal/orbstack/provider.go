package orbstack

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

var containerRefRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

var distros = []string{"alpine", "arch", "debian", "fedora", "ubuntu"}

// Provider implements engine.Provider and engine.Creator for OrbStack.
type Provider struct {
	c          *Containers
	m          *Machines
	r          execx.Runner
	orbBin     string
	composeDir string
	portTaken  func(network, addr string) bool // is a port of this Mac in use
}

// New builds a Provider. composeDir holds <project>/compose.yaml files.
func New(r execx.Runner, dockerBin, orbBin, composeDir string) *Provider {
	if dockerBin == "" {
		dockerBin = "docker"
	}
	if orbBin == "" {
		orbBin = "orb"
	}
	return &Provider{
		c: &Containers{R: r, Bin: dockerBin}, m: &Machines{R: r, Bin: orbBin},
		r: r, orbBin: orbBin, composeDir: composeDir, portTaken: portTaken,
	}
}

// NewDocker builds a Provider for the Docker of a Linux device. It has no Linux
// machines.
func NewDocker(r execx.Runner, dockerBin, composeDir string) *Provider {
	p := New(r, dockerBin, "", composeDir)
	p.c.Plain, p.m = true, nil
	return p
}

// Machines gives access to the Linux machines, for backups.
func (p *Provider) Machines() *Machines { return p.m }

func (p *Provider) Name() string { return p.c.engine() }

func (p *Provider) Distros() []string {
	if p.m == nil {
		return nil
	}
	return append([]string(nil), distros...)
}

// Status reports whether the engine is running and usable.
func (p *Provider) Status(ctx context.Context) engine.EngineStatus {
	if p.c.Plain {
		return p.dockerStatus(ctx)
	}
	s := engine.EngineStatus{Engine: EngineName}
	out, err := p.r.Run(ctx, p.orbBin, "status")
	if ctx.Err() != nil {
		s.Reason = "Timed out waiting for OrbStack"
		return s
	}
	if err != nil && errors.Is(err, exec.ErrNotFound) {
		s.Reason = "OrbStack is not installed"
		return s
	}
	// orb may exit non-zero while still printing its state, so the output
	// decides first.
	switch strings.TrimSpace(string(out)) {
	case "Running":
		s.Available = true
	case "Stopped":
		s.Reason = "OrbStack is not running"
	default:
		s.Reason = "OrbStack is waiting for the user to sign in"
	}
	return s
}

func (p *Provider) dockerStatus(ctx context.Context) engine.EngineStatus {
	s := engine.EngineStatus{Engine: DockerName}
	_, err := p.c.run(ctx, "version", "--format", "{{.Server.Version}}")
	var ee *execx.ExitError
	switch {
	case ctx.Err() != nil:
		s.Reason = "Timed out waiting for Docker"
	case err == nil:
		s.Available = true
	case errors.Is(err, exec.ErrNotFound):
		s.Reason = "Docker is not installed"
	case errors.As(err, &ee) && strings.Contains(ee.Stderr, "permission denied"):
		s.Reason = "No permission to use Docker"
	default:
		s.Reason = "Docker is not running"
	}
	return s
}

// List returns containers and machines. Callers gate it on Status (see
// engine.Registry.Snapshot), so it does not check availability again.
func (p *Provider) List(ctx context.Context) ([]engine.Workload, error) {
	cs, err := p.c.List(ctx)
	if err != nil {
		return nil, err
	}
	if p.m == nil {
		return cs, nil
	}
	ms, err := p.m.List(ctx)
	if err != nil {
		return nil, err
	}
	return append(append([]engine.Workload{}, cs...), ms...), nil
}

// route splits a full workload ID into its kind and native ID.
func (p *Provider) route(id string) (engine.Kind, string, error) {
	parts := strings.SplitN(id, "/", 3)
	if len(parts) != 3 || parts[0] != p.Name() || parts[2] == "" {
		return "", "", fmt.Errorf("%w: %q", engine.ErrNotFound, id)
	}
	k := engine.Kind(parts[1])
	switch {
	case k == engine.KindContainer && containerRefRe.MatchString(parts[2]):
	case k == engine.KindMachine && p.m != nil && nameRe.MatchString(parts[2]):
	default:
		return "", "", fmt.Errorf("%w: %q", engine.ErrNotFound, id)
	}
	return k, parts[2], nil
}

func (p *Provider) do(id string, cf func(string) error, mf func(string) error) error {
	k, native, err := p.route(id)
	if err != nil {
		return err
	}
	if k == engine.KindMachine {
		return mf(native)
	}
	return cf(native)
}

func (p *Provider) Start(ctx context.Context, id string) error {
	return p.do(id, func(n string) error { return p.c.Start(ctx, n) }, func(n string) error { return p.m.Start(ctx, n) })
}

func (p *Provider) Stop(ctx context.Context, id string) error {
	return p.do(id, func(n string) error { return p.c.Stop(ctx, n) }, func(n string) error { return p.m.Stop(ctx, n) })
}

func (p *Provider) Restart(ctx context.Context, id string) error {
	return p.do(id, func(n string) error { return p.c.Restart(ctx, n) }, func(n string) error { return p.m.Restart(ctx, n) })
}

func (p *Provider) Remove(ctx context.Context, id string) error {
	return p.do(id, func(n string) error { return p.c.Remove(ctx, n) }, func(n string) error { return p.m.Remove(ctx, n) })
}

func (p *Provider) Logs(ctx context.Context, id string, tail int) ([]byte, error) {
	k, native, err := p.route(id)
	if err != nil {
		return nil, err
	}
	if k == engine.KindMachine {
		return nil, engine.ErrUnsupported
	}
	return p.c.Logs(ctx, native, tail)
}

func invalid(format string, a ...any) error {
	return engine.Invalid(fmt.Sprintf(format, a...))
}

const nameRule = "lowercase letters, digits, '-' and '_', at most 63 characters, must start with a letter or digit"

// CreateContainer starts a new managed container and returns its full ID. A
// container that cannot start is removed again, so that its name stays free.
func (p *Provider) CreateContainer(ctx context.Context, s engine.ContainerSpec) (string, error) {
	if !nameRe.MatchString(s.Name) {
		return "", invalid("invalid container name (%s)", nameRule)
	}
	image := strings.TrimSpace(s.Image)
	if image == "" {
		return "", invalid("image is required")
	}
	if strings.HasPrefix(image, "-") || strings.ContainsFunc(image, unicode.IsSpace) {
		return "", invalid("invalid image name (no spaces, must not start with '-')")
	}
	restart := s.Restart
	if restart == "" {
		restart = "unless-stopped"
	}
	if err := p.checkPorts(s.Ports); err != nil {
		return "", err
	}
	args := []string{"create", "--name", s.Name, "--restart", restart, "--label", "macharbor.managed=true"}
	for _, port := range s.Ports {
		args = append(args, "-p", port)
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+s.Env[k])
	}
	for _, v := range s.Volumes {
		v, err := p.hostFolder(v)
		if err != nil {
			return "", err
		}
		args = append(args, "-v", v)
	}
	args = append(args, image)
	out, err := p.c.run(ctx, args...)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", errors.New("docker create returned no container id")
	}
	if err := p.c.Start(ctx, id); err != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if rerr := p.c.Remove(rctx, id); rerr != nil {
			slog.Error("remove a container that did not start", "container", s.Name, "err", rerr)
		}
		return "", p.portError(err)
	}
	return p.Name() + "/" + string(engine.KindContainer) + "/" + id, nil
}

func (p *Provider) composeFile(project string) (dir, path string) {
	dir = filepath.Join(p.composeDir, project)
	return dir, filepath.Join(dir, "compose.yaml")
}

// CreateCompose writes the project file and brings the project up.
func (p *Provider) CreateCompose(ctx context.Context, project string, yaml []byte) error {
	if err := p.ReserveProject(ctx, project, yaml); err != nil {
		return err
	}
	if err := p.UpProject(ctx, project); err != nil {
		dir, path := p.composeFile(project)
		p.cleanupFailedCompose(ctx, project, dir, path)
		return err
	}
	return nil
}

// UpProject creates and starts the containers of a project from its file.
func (p *Provider) UpProject(ctx context.Context, project string) error {
	_, path := p.composeFile(project)
	_, err := p.c.run(ctx, "compose", "-p", project, "-f", path, "up", "-d")
	return err
}

// InstallLabel marks what one install of an app has made: its containers,
// volumes and network.
const InstallLabel = "macharbor.install"

var installRe = regexp.MustCompile(`^[0-9a-f]{16,}$`)

// DiscardProject deletes what the install made for a project, and the file of
// the project if it is still the one of that install. It goes by the label and
// not by the name of the project: something else may have that name by now.
func (p *Provider) DiscardProject(ctx context.Context, project, install string) error {
	if !nameRe.MatchString(project) || !installRe.MatchString(install) {
		return invalid("invalid project name (%s)", nameRule)
	}
	filter := "label=" + InstallLabel + "=" + install
	for _, c := range []struct{ list, remove []string }{
		{[]string{"ps", "-a", "-q", "--no-trunc", "--filter", filter}, []string{"rm", "-f", "-v"}},
		{[]string{"network", "ls", "-q", "--no-trunc", "--filter", filter}, []string{"network", "rm"}},
		{[]string{"volume", "ls", "-q", "--filter", filter}, []string{"volume", "rm"}},
	} {
		out, err := p.c.run(ctx, c.list...)
		if err != nil {
			return err
		}
		if ids := strings.Fields(string(out)); len(ids) > 0 {
			if _, err := p.c.run(ctx, append(c.remove, ids...)...); err != nil {
				return err
			}
		}
	}
	dir, path := p.composeFile(project)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && !strings.Contains(string(raw), install) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	_ = os.Remove(dir) // fails (harmlessly) unless the folder is empty
	return nil
}

// ReserveProject writes the file of a new project, so that nobody else gets the
// name.
func (p *Provider) ReserveProject(ctx context.Context, project string, yaml []byte) error {
	if !nameRe.MatchString(project) {
		return invalid("invalid project name (%s)", nameRule)
	}
	dir, path := p.composeFile(project)
	// Never overwrite an existing project: neither one created here before
	// (its compose file) nor one started elsewhere (its containers).
	if _, err := os.Stat(path); err == nil {
		return errProjectExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check compose file: %w", err)
	}
	exists, err := p.c.composeProjectExists(ctx, project)
	if err != nil {
		return err
	}
	if exists {
		return errProjectExists
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create compose dir: %w", err)
	}
	if err := writeNewFile(path, yaml); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errProjectExists
		}
		return fmt.Errorf("write compose file: %w", err)
	}
	return nil
}

// cleanupFailedCompose removes the compose file (and its directory, if then
// empty) after a failed `compose up`, so the name can be reused. It keeps
// everything when any container of the project exists or when that cannot be
// determined. The check ignores cancellation of ctx (e.g. a timed-out create).
func (p *Provider) cleanupFailedCompose(ctx context.Context, project, dir, path string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	exists, err := p.c.composeProjectExists(cctx, project)
	if err != nil || exists {
		return
	}
	if err := os.Remove(path); err != nil {
		return
	}
	_ = os.Remove(dir) // fails (harmlessly) unless the directory is empty
}

var errProjectExists = invalid("a project with this name already exists")

// writeNewFile creates path with mode 0600, failing with os.ErrExist when it
// already exists (so concurrent creates cannot overwrite each other).
func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// CreateMachine creates a Linux machine from a supported distro.
// The machine gets a default Linux user with the given password, so the
// console can run the guest's own login.
func (p *Provider) CreateMachine(ctx context.Context, distro, name, user, password string) error {
	if p.m == nil {
		return engine.ErrUnsupported
	}
	ok := false
	for _, d := range distros {
		ok = ok || d == distro
	}
	if !ok {
		return invalid("unsupported distribution (available: %s)", strings.Join(distros, ", "))
	}
	if !nameRe.MatchString(name) {
		return invalid("invalid machine name (%s)", nameRule)
	}
	if err := consolelogin.ValidateUser(user); err != nil {
		return err
	}
	if err := consolelogin.ValidatePassword(password); err != nil {
		return err
	}
	if err := p.m.Create(ctx, distro, name, user); err != nil {
		return err
	}
	err := p.m.SetPassword(ctx, name, user, password)
	if err == nil {
		err = p.m.CheckNoEmptyPasswords(ctx, name)
	}
	if err != nil {
		// Best-effort rollback; the request context may be the reason we failed.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if rerr := p.m.Remove(rctx, name); rerr != nil {
			slog.Error("machine create rollback failed", "machine", name, "err", rerr)
		}
		var ce *engine.ConflictError
		if errors.As(err, &ce) {
			return engine.Conflict(ce.Detail + "; the machine was removed")
		}
		return err
	}
	return nil
}
