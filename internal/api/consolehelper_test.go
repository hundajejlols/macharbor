package api

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/term"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// TestMain turns the test binary into the console helper when
// MACHARBOR_CONSOLE_HELPER=1, so console tests need no external shell.
func TestMain(m *testing.M) {
	if os.Getenv("MACHARBOR_CONSOLE_HELPER") == "1" {
		os.Exit(consoleHelper())
	}
	os.Exit(m.Run())
}

// consoleHelper is a tiny line-driven "shell" run inside the PTY.
func consoleHelper() int {
	if os.Getenv("MACHARBOR_HELPER_MARKER") == "1" {
		fmt.Print(engine.PIDMarkerPrefix + strconv.Itoa(os.Getpid()) + engine.PIDMarkerSuffix)
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "size":
			cols, rows, err := term.GetSize(0)
			if err != nil {
				fmt.Println("SIZE error", err)
				continue
			}
			fmt.Printf("SIZE %d %d\n", cols, rows)
		case strings.HasPrefix(line, "env "):
			fmt.Println("ENV " + os.Getenv(strings.TrimPrefix(line, "env ")))
		case line == "partial":
			// The start of a marker and nothing more: exercises the deadline.
			fmt.Print(engine.PIDMarkerPrefix[:4])
		case strings.HasPrefix(line, "exit "):
			n, _ := strconv.Atoi(strings.TrimPrefix(line, "exit "))
			return n
		case strings.HasPrefix(line, "pidfile "):
			path := strings.TrimPrefix(line, "pidfile ")
			if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
				fmt.Println("PIDFILE error", err)
				continue
			}
			fmt.Println("PIDFILE ok")
		case strings.HasPrefix(line, "raw "):
			// Raw mode, then copy stdin to the file verbatim until the end.
			f, err := os.Create(strings.TrimPrefix(line, "raw "))
			if err != nil {
				fmt.Println("RAW error", err)
				continue
			}
			if _, err := term.MakeRaw(0); err != nil {
				fmt.Println("RAW error", err)
				continue
			}
			fmt.Print("RAW ok\r\n")
			_, _ = io.Copy(f, os.Stdin)
			_ = f.Close()
			return 0
		default:
			fmt.Println("ECHO " + line)
		}
	}
	return 0
}

// helperSpec returns a ConsoleSpec that runs the console helper. The channel
// receives the pid Cleanup was called with.
func helperSpec(t *testing.T, marker bool) (engine.ConsoleSpec, <-chan string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := "0"
	if marker {
		m = "1"
	}
	cleaned := make(chan string, 1)
	spec := engine.ConsoleSpec{
		Argv:      []string{"/usr/bin/env", "MACHARBOR_CONSOLE_HELPER=1", "MACHARBOR_HELPER_MARKER=" + m, exe},
		PIDMarker: marker,
		Cleanup: func(_ context.Context, pid string) error {
			select {
			case cleaned <- pid:
			default:
			}
			return nil
		},
	}
	return spec, cleaned
}
