package backup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// macOS asks the user before a program may read some folders, such as Documents
// or an external drive. Until somebody answers, the call that opens the folder
// hangs and cannot be interrupted, so everything here happens aside.
const (
	defaultFolderWait = 5 * time.Second // while the browser waits for an answer
	defaultStepWait   = 3 * time.Second // before a job tells that it waits
	defaultAskWait    = 2 * time.Minute // for the user to answer
)

// access looks at folders and files without hanging. Of several callers with
// the same path only the first one looks; every look that hangs keeps a thread.
type access struct {
	look  func(path string) error
	mu    sync.Mutex
	looks map[string]*oneLook
}

type oneLook struct {
	done chan struct{}
	err  error // valid when done is closed
}

var errNoAnswer = errors.New("macOS has not answered")

// try reports whether path can be read, or errNoAnswer after wait.
func (a *access) try(ctx context.Context, path string, wait time.Duration) error {
	a.mu.Lock()
	l := a.looks[path]
	if l == nil {
		l = &oneLook{done: make(chan struct{})}
		if a.looks == nil {
			a.looks = map[string]*oneLook{}
		}
		a.looks[path] = l
		go func() {
			l.err = a.look(path)
			a.mu.Lock()
			delete(a.looks, path)
			a.mu.Unlock()
			close(l.done)
		}()
	}
	a.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-l.done:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errNoAnswer
	}
}

// check is try with an error for the user. Other problems than a missing
// permission are left to the code that uses the path and knows what for.
func (a *access) check(ctx context.Context, path string, wait time.Duration) error {
	err := a.try(ctx, path, wait)
	switch {
	case errors.Is(err, errNoAnswer):
		return engine.Conflict("No answer from " + path + ". macOS may be asking on the Mac's screen whether MacHarbor may use it. Click Allow there, then try again.")
	case errors.Is(err, syscall.EPERM):
		return engine.Conflict("macOS does not let MacHarbor use " + path + ". Allow it on the Mac in System Settings, Privacy & Security, Files & Folders, then try again.")
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return nil
}

// look reads a little of path, or of the nearest folder above it that exists.
func look(path string) error {
	f, err := os.Open(path)
	for errors.Is(err, fs.ErrNotExist) && filepath.Dir(path) != path {
		path = filepath.Dir(path)
		f, err = os.Open(path)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.IsDir() {
		_, err = f.Readdirnames(1)
	} else {
		_, err = f.Read(make([]byte, 1))
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// mayUse waits for the user's permission to use path and says so meanwhile.
func (t *task) mayUse(ctx context.Context, path string) error {
	m := t.m
	if err := m.access.try(ctx, path, m.stepWait); errors.Is(err, errNoAnswer) {
		t.step("Waiting for your answer: macOS asks on the Mac's screen about " + path)
	}
	return m.access.check(ctx, path, m.askWait)
}
