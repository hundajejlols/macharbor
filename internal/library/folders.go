package library

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const volumes = "/Volumes"

// Folder is a folder of the Mac that can be chosen.
type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FolderList is what a folder has inside. Path "" is the start: the home folder
// and the drives.
type FolderList struct {
	Path    string   `json:"path"`
	Parent  string   `json:"parent"`
	Folders []Folder `json:"folders"`
}

func folderError(text string) error { return &engine.ConflictError{Field: "folder", Detail: text} }

// patiently gives up when macOS holds the answer back: it may wait for a click
// on the Mac's screen, or for a drive that is asleep.
func patiently[T any](ctx context.Context, f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() { v, err := f(); ch <- result{v, err} }()
	var none T
	select {
	case r := <-ch:
		switch {
		case errors.Is(r.err, os.ErrNotExist):
			return none, folderError("This folder does not exist on the Mac.")
		case errors.Is(r.err, os.ErrPermission):
			return none, folderError("macOS does not let MacHarbor look into this folder.")
		case r.err != nil:
			return none, folderError("MacHarbor cannot read this folder.")
		}
		return r.v, nil
	case <-time.After(5 * time.Second):
		return none, folderError("This folder does not answer. Look at the Mac’s screen: macOS may ask for permission there.")
	case <-ctx.Done():
		return none, ctx.Err()
	}
}

// Folders lists the folders inside path, without hidden ones and links.
func Folders(ctx context.Context, path string) (FolderList, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return FolderList{}, err
	}
	if path == "" {
		l := FolderList{Folders: []Folder{{"Home folder", home}}}
		if drives, err := inside(ctx, volumes); err == nil {
			l.Folders = append(l.Folders, drives...)
		}
		return l, nil
	}
	if !filepath.IsAbs(path) {
		return FolderList{}, folderError("The path must start with /.")
	}
	l := FolderList{Path: filepath.Clean(path)}
	if l.Path != home && filepath.Dir(l.Path) != volumes && l.Path != "/" {
		l.Parent = filepath.Dir(l.Path)
	}
	l.Folders, err = inside(ctx, l.Path)
	return l, err
}

func inside(ctx context.Context, path string) ([]Folder, error) {
	es, err := patiently(ctx, func() ([]os.DirEntry, error) { return os.ReadDir(path) })
	if err != nil {
		return nil, err
	}
	out := []Folder{}
	for _, e := range es {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, Folder{e.Name(), filepath.Join(path, e.Name())})
		}
	}
	slices.SortFunc(out, func(a, b Folder) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// checkFolder returns the clean path of a folder that an app may read.
func checkFolder(ctx context.Context, path string) (string, error) {
	switch {
	case strings.TrimSpace(path) == "":
		return "", folderError("Choose a folder first. An empty one is fine.")
	case !filepath.IsAbs(path):
		return "", folderError("The path must start with /.")
	case filepath.Clean(path) == "/":
		return "", folderError("That is the whole Mac. Choose the folder with your files.")
	}
	st, err := patiently(ctx, func() (os.FileInfo, error) { return os.Stat(path) })
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", folderError("This is a file, not a folder.")
	}
	return filepath.Clean(path), nil
}
