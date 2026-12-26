package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/qemu"
	"github.com/hundajejlols/macharbor/internal/tart"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

var shimSeq atomic.Uint64

// ensureMHBShim creates <dataDir>/bin (0700) and atomically updates
// <dataDir>/bin/mhb to symlink to exePath, returning the bin directory path.
func ensureMHBShim(dataDir, exePath string) (string, error) {
	if dataDir == "" || exePath == "" {
		return "", errors.New("mhb shim requires non-empty dataDir and exePath")
	}
	binDir := filepath.Join(dataDir, "bin")
	linkPath := filepath.Join(binDir, "mhb")
	if filepath.Clean(exePath) == filepath.Clean(linkPath) {
		return "", fmt.Errorf("mhb shim target %q cannot equal shim path %q", exePath, linkPath)
	}
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	tmpPath := filepath.Join(binDir, fmt.Sprintf(".mhb.tmp.%d.%d", os.Getpid(), shimSeq.Add(1)))
	_ = os.Remove(tmpPath)
	if err := os.Symlink(exePath, tmpPath); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, linkPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return binDir, nil
}

type enterProvider interface {
	engine.Provider
	EnterSpec(id string) (engine.ConsoleSpec, error)
}

type cliDeps struct {
	providersFactory func(cfg config.Config) []engine.Provider
	providerFactory  func(cfg config.Config) enterProvider
	isTTY            func() bool
	execFn           func(argv, env []string) error
	stdout           io.Writer
	stderr           io.Writer
	getenv           func(string) string
	environ          func() []string
}

func defaultCLIDeps(in *os.File, errw io.Writer) cliDeps {
	return cliDeps{
		providersFactory: func(cfg config.Config) []engine.Provider {
			return []engine.Provider{
				orbstack.New(execx.OSRunner{}, cfg.DockerBin, cfg.OrbBin, filepath.Join(cfg.DataDir, "compose")),
				tart.New(execx.OSRunner{}, cfg.TartBin, cfg.DataDir),
				qemu.New(execx.OSRunner{}, cfg),
			}
		},
		isTTY: func() bool {
			return in != nil && term.IsTerminal(int(in.Fd()))
		},
		execFn:  execLookPathAndExec,
		stdout:  os.Stdout,
		stderr:  errw,
		getenv:  os.Getenv,
		environ: os.Environ,
	}
}

func execLookPathAndExec(argv, env []string) error {
	if len(argv) == 0 {
		return errors.New("empty command")
	}
	bin := argv[0]
	if !filepath.IsAbs(bin) {
		resolved, err := exec.LookPath(bin)
		if err != nil {
			return err
		}
		bin = resolved
	}
	return syscall.Exec(bin, argv, env)
}

func lsCmd(prog string, args []string, deps cliDeps) int {
	stdout := deps.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := deps.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet(prog+" ls", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDirFlag := fs.String("data-dir", "", "directory for MacHarbor data")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "usage: %s ls [--data-dir <dir>]\n", prog)
		return 2
	}

	dataDir, err := resolveDataDirFromFlag(fs, *dataDirFlag, deps.getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	_, workloads, code := loadSnapshot(dataDir, deps, stderr)
	if code != 0 {
		return code
	}

	if len(workloads) == 0 {
		fmt.Fprintln(stdout, "No containers or machines found.")
		return 0
	}

	sortWorkloadsByVMID(workloads)

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTYPE\tSTATE\tNAME")
	for _, w := range workloads {
		idStr := "-"
		if w.VMID > 0 {
			idStr = strconv.Itoa(w.VMID)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", idStr, w.Kind, w.State, w.Name)
	}
	_ = tw.Flush()
	return 0
}

func enterCmd(prog string, args []string, deps cliDeps) int {
	stderr := deps.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet(prog+" enter", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDirFlag := fs.String("data-dir", "", "directory for MacHarbor data")
	if err := fs.Parse(insertEndOfFlagsForNegativeTarget(args)); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(stderr, "usage: %s enter [--data-dir <dir>] <id|name>\n", prog)
		return 2
	}

	dataDir, err := resolveDataDirFromFlag(fs, *dataDirFlag, deps.getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	if deps.isTTY == nil || !deps.isTTY() {
		fmt.Fprintln(stderr, "enter requires an interactive terminal")
		return 1
	}

	reg, workloads, code := loadSnapshot(dataDir, deps, stderr)
	if code != 0 {
		return code
	}

	w, code := resolveTarget(prog, fs.Arg(0), workloads, stderr)
	if code != 0 {
		return code
	}

	if w.State != engine.StateRunning {
		if w.VMID > 0 {
			fmt.Fprintf(stderr, "%d (%s) is %s; start it first\n", w.VMID, w.Name, w.State)
		} else {
			fmt.Fprintf(stderr, "%s is %s; start it first\n", w.Name, w.State)
		}
		return 1
	}

	prov, err := reg.Provider(w.ID)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	ep, ok := prov.(enterProvider)
	if !ok {
		fmt.Fprintf(stderr, "Error: %s does not support enter, use the Console tab in the panel\n", prov.Name())
		return 1
	}
	spec, err := ep.EnterSpec(w.ID)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	if len(spec.Argv) == 0 {
		fmt.Fprintln(stderr, "Error: empty enter command")
		return 1
	}

	extraEnv := append([]string(nil), spec.Env...)
	if deps.getenv == nil || deps.getenv("TERM") == "" {
		extraEnv = append(extraEnv, "TERM=xterm-256color")
	}
	var baseEnv []string
	if deps.environ != nil {
		baseEnv = deps.environ()
	}
	env := mergeEnv(baseEnv, extraEnv)

	if err := deps.execFn(spec.Argv, env); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
}

func resolveDataDirFromFlag(fs *flag.FlagSet, flagVal string, getenv func(string) string) (string, error) {
	flagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data-dir" {
			flagSet = true
		}
	})
	if flagSet && flagVal == "" {
		cfg := config.Default()
		cfg.DataDir = ""
		return "", cfg.Validate()
	}
	return resolveDataDir(flagVal, getenv)
}

func resolveDataDir(flagVal string, getenv func(string) string) (string, error) {
	cfg := config.Default()
	if flagVal != "" {
		cfg.DataDir = flagVal
	} else if getenv != nil {
		if envVal := getenv("MACHARBOR_DATA_DIR"); envVal != "" {
			cfg.DataDir = envVal
		}
	}
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	return cfg.DataDir, nil
}

func loadSnapshot(dataDir string, deps cliDeps, stderr io.Writer) (*engine.Registry, []engine.Workload, int) {
	cfg := config.Default()
	cfg.DataDir = dataDir
	addToolPaths(cfg.DataDir)
	cfg.ResolveBins()

	store, err := vmid.Open(filepath.Join(dataDir, "vmids.json"))
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return nil, nil, 1
	}

	var providers []engine.Provider
	switch {
	case deps.providersFactory != nil:
		providers = deps.providersFactory(cfg)
	case deps.providerFactory != nil:
		if p := deps.providerFactory(cfg); p != nil {
			providers = []engine.Provider{p}
		}
	}
	reg := engine.NewRegistry(providers...)
	reg.SetVMIDs(store)

	statuses, workloads, err := reg.Snapshot(context.Background())
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return nil, nil, 1
	}

	if allEnginesUnavailable(statuses) {
		for _, st := range statuses {
			if st.Reason != "" {
				if st.Engine != "" {
					fmt.Fprintf(stderr, "%s unavailable: %s\n", st.Engine, st.Reason)
				} else {
					fmt.Fprintln(stderr, st.Reason)
				}
			} else if st.Engine != "" {
				fmt.Fprintf(stderr, "%s is unavailable\n", st.Engine)
			} else {
				fmt.Fprintln(stderr, "engine is unavailable")
			}
		}
		return nil, nil, 1
	}

	return reg, workloads, 0
}

func allEnginesUnavailable(statuses []engine.EngineStatus) bool {
	if len(statuses) == 0 {
		return false
	}
	for _, st := range statuses {
		if st.Available {
			return false
		}
	}
	return true
}

func resolveTarget(prog, arg string, workloads []engine.Workload, stderr io.Writer) (engine.Workload, int) {
	if id, ok := isPositiveDigits(arg); ok {
		for _, w := range workloads {
			if w.VMID == id {
				return w, 0
			}
		}
		fmt.Fprintf(stderr, "object %q not found (run \"%s ls\" to list objects)\n", arg, prog)
		return engine.Workload{}, 1
	}

	var matches []engine.Workload
	for _, w := range workloads {
		if w.Name == arg {
			matches = append(matches, w)
		}
	}
	switch len(matches) {
	case 0:
		fmt.Fprintf(stderr, "object %q not found (run \"%s ls\" to list objects)\n", arg, prog)
		return engine.Workload{}, 1
	case 1:
		return matches[0], 0
	default:
		sortWorkloadsByVMID(matches)
		parts := make([]string, 0, len(matches))
		for _, m := range matches {
			if m.VMID > 0 {
				parts = append(parts, fmt.Sprintf("%d (%s)", m.VMID, m.Kind))
			} else {
				parts = append(parts, fmt.Sprintf("%s (%s)", m.ID, m.Kind))
			}
		}
		fmt.Fprintf(stderr, "multiple objects named %q: %s; specify the numeric ID\n", arg, strings.Join(parts, ", "))
		return engine.Workload{}, 1
	}
}

func sortWorkloadsByVMID(ws []engine.Workload) {
	slices.SortFunc(ws, func(a, b engine.Workload) int {
		av, bv := a.VMID, b.VMID
		if av <= 0 {
			av = 0
		}
		if bv <= 0 {
			bv = 0
		}
		if av != bv {
			if av == 0 {
				return 1
			}
			if bv == 0 {
				return -1
			}
			return cmp.Compare(av, bv)
		}
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := cmp.Compare(string(a.Kind), string(b.Kind)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// isPositiveDigits reports whether s consists solely of ASCII digits and parses
// to a strictly positive integer (> 0).
func isPositiveDigits(s string) (int, bool) {
	if !isASCIIDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func insertEndOfFlagsForNegativeTarget(args []string) []string {
	out := make([]string, 0, len(args)+1)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			return out
		}
		if a == "--data-dir" || a == "-data-dir" {
			out = append(out, a)
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		}
		if strings.HasPrefix(a, "--data-dir=") || strings.HasPrefix(a, "-data-dir=") {
			out = append(out, a)
			continue
		}
		if len(a) >= 2 && a[0] == '-' && isASCIIDigits(a[1:]) {
			out = append(out, "--")
			out = append(out, args[i:]...)
			return out
		}
		out = append(out, a)
	}
	return out
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// mergeEnv merges extra KEY=VALUE entries into base, replacing existing keys in
// place and appending new keys so no duplicate entries are produced.
func mergeEnv(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	idx := make(map[string]int, len(base)+len(extra))
	apply := func(entries []string) {
		for _, kv := range entries {
			k, _, ok := strings.Cut(kv, "=")
			if !ok {
				out = append(out, kv)
				continue
			}
			if prev, exists := idx[k]; exists {
				out[prev] = kv
				continue
			}
			idx[k] = len(out)
			out = append(out, kv)
		}
	}
	apply(base)
	apply(extra)
	return out
}
