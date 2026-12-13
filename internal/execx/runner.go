// Package execx runs external commands behind a mockable interface.
package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

// Runner executes a command and returns its stdout.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (stdout []byte, err error)
	// RunCombined returns stdout and stderr interleaved in one buffer.
	RunCombined(ctx context.Context, name string, args ...string) (output []byte, err error)
	// RunInput is Run with stdin fed from the given bytes (never put secrets in args).
	RunInput(ctx context.Context, stdin []byte, name string, args ...string) (stdout []byte, err error)
}

// ExitError is returned when a command exits with a non-zero status.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		return fmt.Sprintf("exit status %d", e.Code)
	}
	return fmt.Sprintf("exit status %d: %s", e.Code, msg)
}

// OSRunner runs real processes.
type OSRunner struct{}

func (o OSRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return o.RunInput(ctx, nil, name, args...)
}

// RunInput runs a command with stdin fed from the given bytes.
func (OSRunner) RunInput(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return stdout.Bytes(), &ExitError{Code: ee.ExitCode(), Stderr: stderr.String()}
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// RunCombined runs a command capturing stdout and stderr into one buffer.
// On a non-zero exit, ExitError.Stderr holds the trimmed combined output.
func (OSRunner) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return buf.Bytes(), &ExitError{Code: ee.ExitCode(), Stderr: strings.TrimSpace(buf.String())}
		}
		return buf.Bytes(), err
	}
	return buf.Bytes(), nil
}

// Result is a canned response for FakeRunner.
type Result struct {
	Stdout []byte
	Err    error
}

// FakeRunner is a test double keyed by "name arg1 arg2".
type FakeRunner struct {
	mu        sync.Mutex
	Responses map[string]Result
	Calls     []string
	Inputs    map[string][]byte // stdin given to RunInput, by call key
}

// NewFake returns an empty FakeRunner.
func NewFake() *FakeRunner { return &FakeRunner{Responses: map[string]Result{}} }

// Set registers a response for a command line.
func (f *FakeRunner) Set(key string, stdout []byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Responses == nil {
		f.Responses = map[string]Result{}
	}
	f.Responses[key] = Result{Stdout: stdout, Err: err}
}

func (f *FakeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, key)
	r, ok := f.Responses[key]
	if !ok {
		return nil, fmt.Errorf("fakerunner: unexpected command %q", key)
	}
	return r.Stdout, r.Err
}

// RunInput behaves like Run and records the stdin in Inputs.
func (f *FakeRunner) RunInput(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	if f.Inputs == nil {
		f.Inputs = map[string][]byte{}
	}
	f.Inputs[key] = append([]byte(nil), stdin...)
	f.mu.Unlock()
	return f.Run(ctx, name, args...)
}

// RunCombined behaves like Run (the fake does not distinguish streams).
func (f *FakeRunner) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return f.Run(ctx, name, args...)
}
