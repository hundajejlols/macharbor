package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/config"
)

// adminCmd handles `macharbor admin ...`; in is the password source (stdin).
func adminCmd(args []string, in *os.File, errw io.Writer) int {
	if len(args) < 1 || args[0] != "set-password" {
		fmt.Fprintln(errw, "usage: macharbor admin set-password --user <name> [--data-dir <dir>]")
		return 2
	}
	cfg := config.Default()
	fs := flag.NewFlagSet("admin set-password", flag.ContinueOnError)
	fs.SetOutput(errw)
	user := fs.String("user", "", "administrator username")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "MacHarbor data directory")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *user == "" {
		fmt.Fprintln(errw, "missing required flag --user")
		return 2
	}
	pass, err := readPasswordTwice(in, errw)
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	store, err := auth.OpenStore(filepath.Join(cfg.DataDir, "admin.json"))
	if err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	if err := store.SetPassword(*user, pass); err != nil {
		fmt.Fprintln(errw, "Error:", err)
		return 1
	}
	fmt.Fprintln(errw, "Administrator password has been set.")
	fmt.Fprintln(errw, "Restart MacHarbor for the new password to take effect.")
	return 0
}

// readPasswordTwice reads the password twice: without echo from a terminal,
// or as two lines when stdin is not a terminal (scripts, tests).
func readPasswordTwice(in *os.File, errw io.Writer) (string, error) {
	var p1, p2 string
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprint(errw, "Password: ")
		b1, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(errw)
		if err != nil {
			return "", err
		}
		fmt.Fprint(errw, "Repeat password: ")
		b2, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(errw)
		if err != nil {
			return "", err
		}
		p1, p2 = string(b1), string(b2)
	} else {
		br := bufio.NewReader(in)
		var err error
		if p1, err = readLine(br); err != nil {
			return "", err
		}
		if p2, err = readLine(br); err != nil {
			return "", err
		}
	}
	if p1 != p2 {
		return "", errors.New("passwords do not match")
	}
	return p1, nil
}

func readLine(br *bufio.Reader) (string, error) {
	line, err := br.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("could not read the password")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
