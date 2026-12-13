package execx

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestOSRunnerExitError(t *testing.T) {
	_, err := OSRunner{}.Run(context.Background(), "sh", "-c", "echo oops >&2; exit 3")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 || ee.Stderr != "oops\n" {
		t.Fatalf("err = %#v", err)
	}
}

func TestOSRunnerNotFound(t *testing.T) {
	_, err := OSRunner{}.Run(context.Background(), "definitely-not-a-binary-xyz")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestOSRunnerRunCombinedCapturesStderr(t *testing.T) {
	out, err := OSRunner{}.RunCombined(context.Background(), "sh", "-c", "echo out; echo err 1>&2")
	if err != nil || !strings.Contains(string(out), "out") || !strings.Contains(string(out), "err") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestOSRunnerRunCombinedErrors(t *testing.T) {
	_, err := OSRunner{}.RunCombined(context.Background(), "sh", "-c", "echo oops 1>&2; exit 2")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 2 || ee.Stderr != "oops" {
		t.Fatalf("err = %#v", err)
	}
	_, err = OSRunner{}.RunCombined(context.Background(), "definitely-not-a-binary-xyz")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunInputPassesStdin(t *testing.T) {
	out, err := OSRunner{}.RunInput(context.Background(), []byte("hello\n"), "cat")
	if err != nil || string(out) != "hello\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	_, err = OSRunner{}.RunInput(context.Background(), nil, "sh", "-c", "exit 4")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 4 {
		t.Fatalf("err = %v", err)
	}
}

func TestFakeRunInputRecordsInput(t *testing.T) {
	f := NewFake()
	f.Set("tool a", []byte("ok"), nil)
	out, err := f.RunInput(context.Background(), []byte("in"), "tool", "a")
	if err != nil || string(out) != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if string(f.Inputs["tool a"]) != "in" || len(f.Calls) != 1 || f.Calls[0] != "tool a" {
		t.Errorf("inputs=%v calls=%v", f.Inputs, f.Calls)
	}
}
