package main

import (
	"errors"
	"testing"

	"github.com/hundajejlols/macharbor/internal/autostart"
)

func TestLoginStartKeepsAnotherCopy(t *testing.T) {
	oldRead, oldWrite := readAgent, writeAgent
	defer func() { readAgent, writeAgent = oldRead, oldWrite }()
	state, written := autostart.OtherCopy, 0
	readAgent = func([]string) (autostart.State, error) { return state, nil }
	writeAgent = func([]string) error { written++; return nil }
	if err := (loginStart{}).On(); !errors.Is(err, autostart.ErrOtherCopy) || written != 0 {
		t.Fatalf("%v, written %d times", err, written)
	}
	state = autostart.Off
	if err := (loginStart{}).On(); err != nil || written != 1 {
		t.Fatalf("%v, written %d times", err, written)
	}
	state = autostart.On // the file stays as it is
	if err := (loginStart{}).On(); err != nil || written != 1 {
		t.Fatalf("%v, written %d times", err, written)
	}
}
