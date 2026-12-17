package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeRelease serves one release the way GitHub does: /<tag>/<file>.
type fakeRelease struct {
	srv   *httptest.Server
	pub   ed25519.PublicKey
	priv  ed25519.PrivateKey
	mu    sync.Mutex
	files map[string][]byte // by "<tag>/<name>"; a missing one is a 404
	code  map[string]int    // answer this status instead
	cut   map[string]bool   // break the connection halfway through
	hold  chan struct{}     // when set, binaries wait until it is closed
	asked []string
}

// newFakeRelease serves files under tag, with a matching SHA256SUMS signed by
// a key made for this test.
func newFakeRelease(t *testing.T, tag string, files map[string]string) *fakeRelease {
	t.Helper()
	r := &fakeRelease{files: map[string][]byte{}, code: map[string]int{}, cut: map[string]bool{}}
	r.pub, r.priv = newKey(t)
	var sums bytes.Buffer
	for name, content := range files {
		r.files[tag+"/"+name] = []byte(content)
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(content)), name)
	}
	r.files[tag+"/SHA256SUMS"] = sums.Bytes()
	r.files[tag+"/SHA256SUMS.sig"] = []byte(sign(r.priv, sums.Bytes()) + "\n")
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRelease) serve(w http.ResponseWriter, req *http.Request) {
	key := strings.TrimPrefix(req.URL.Path, "/")
	r.mu.Lock()
	r.asked = append(r.asked, key)
	body, ok := r.files[key]
	code, cut, hold := r.code[key], r.cut[key], r.hold
	r.mu.Unlock()
	if hold != nil && !strings.Contains(key, "SHA256SUMS") {
		select {
		case <-hold:
		case <-req.Context().Done():
		}
	}
	switch {
	case code != 0:
		w.WriteHeader(code)
	case !ok:
		w.WriteHeader(http.StatusNotFound)
	case cut:
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body[:len(body)/2])
		panic(http.ErrAbortHandler)
	default:
		_, _ = w.Write(body)
	}
}

func (r *fakeRelease) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

const (
	oldTag = "v0.2.0"
	newTag = "v0.2.1"
)

// script is a stand-in for a MacHarbor binary of version v.
func script(v string) string { return "#!/bin/sh\necho 'macharbor " + v + "'\n" }

// newInstaller returns an installer for a binary of version oldTag in its own
// folder.
func newInstaller(t *testing.T, r *fakeRelease) *Installer {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "macharbor")
	writeExe(t, exe, script(oldTag))
	return &Installer{Exe: exe, Current: oldTag, Arch: "arm64", Base: r.srv.URL + "/", Key: r.pub}
}

func writeExe(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// wantFiles checks that the folder of in.Exe holds exactly names.
func wantFiles(t *testing.T, in *Installer, names ...string) {
	t.Helper()
	ents, err := os.ReadDir(filepath.Dir(in.Exe))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	slices.Sort(names)
	if !slices.Equal(got, names) {
		t.Fatalf("files = %q, want %q", got, names)
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("%s = %q, want %q", filepath.Base(path), b, want)
	}
}

func TestChecksumFor(t *testing.T) {
	hex := strings.Repeat("ab", 32)
	const name = "macharbor-darwin-arm64"
	for _, tc := range []struct {
		what, sums string
		ok         bool
	}{
		{"found", strings.Repeat("cd", 32) + "  other\n" + hex + "  " + name + "\n", true},
		{"no final newline", hex + "  " + name, true},
		{"missing", hex + "  other\n", false},
		{"empty", "", false},
		{"listed twice", hex + "  " + name + "\n" + hex + "  " + name + "\n", false},
		{"short hash", hex[:63] + "  " + name + "\n", false},
		{"not hex", strings.Repeat("zz", 32) + "  " + name + "\n", false},
		{"longer name", hex + "  " + name + ".sig\n", false},
	} {
		sum, err := checksumFor([]byte(tc.sums), name)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok %v", tc.what, err, tc.ok)
		}
		if tc.ok && fmt.Sprintf("%x", sum) != hex {
			t.Errorf("%s: sum = %x", tc.what, sum)
		}
	}
}

func TestDownloadVerified(t *testing.T) {
	r := newFakeRelease(t, newTag, map[string]string{
		"macharbor-darwin-arm64": "arm build",
		"macharbor-darwin-amd64": "intel build",
	})
	for arch, want := range map[string]string{"arm64": "arm build", "amd64": "intel build"} {
		in := newInstaller(t, r)
		in.Arch = arch
		path, err := in.download(context.Background(), newTag)
		if err != nil {
			t.Fatal(err)
		}
		wantContent(t, path, want)
		if filepath.Dir(path) != filepath.Dir(in.Exe) {
			t.Fatalf("downloaded to %s, want the folder of %s", path, in.Exe)
		}
		if fi, _ := os.Stat(path); fi.Mode() != 0o755 {
			t.Fatalf("mode = %v, want 0755", fi.Mode())
		}
		if !slices.Contains(r.requests(), newTag+"/macharbor-darwin-"+arch) {
			t.Fatalf("requests = %q", r.requests())
		}
	}
}

func TestDownloadChecksSignatureBeforeBinary(t *testing.T) {
	r := newFakeRelease(t, newTag, map[string]string{"macharbor-darwin-arm64": "x"})
	in := newInstaller(t, r)
	in.Key, _ = newKey(t)
	if _, err := in.download(context.Background(), newTag); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v, want ErrBadSignature", err)
	}
	if slices.Contains(r.requests(), newTag+"/macharbor-darwin-arm64") {
		t.Fatal("the binary was downloaded before the signature was checked")
	}
	wantFiles(t, in, "macharbor")
}

func TestDownloadUnsigned(t *testing.T) {
	r := newFakeRelease(t, newTag, map[string]string{"macharbor-darwin-arm64": "x"})
	delete(r.files, newTag+"/SHA256SUMS.sig")
	in := newInstaller(t, r)
	if _, err := in.download(context.Background(), newTag); !errors.Is(err, ErrNotSigned) {
		t.Fatalf("err = %v, want ErrNotSigned", err)
	}
	wantFiles(t, in, "macharbor")
}

func TestDownloadFailuresLeaveNothing(t *testing.T) {
	const bin = newTag + "/macharbor-darwin-arm64"
	for _, tc := range []struct {
		what string
		mod  func(t *testing.T, r *fakeRelease) context.Context
	}{
		{"changed byte", func(t *testing.T, r *fakeRelease) context.Context {
			r.files[bin] = []byte("new binarX")
			return context.Background()
		}},
		{"connection cut", func(t *testing.T, r *fakeRelease) context.Context {
			r.cut[bin] = true
			return context.Background()
		}},
		{"server error", func(t *testing.T, r *fakeRelease) context.Context {
			r.code[bin] = http.StatusInternalServerError
			return context.Background()
		}},
		{"too large", func(t *testing.T, r *fakeRelease) context.Context {
			old := maxBinary
			maxBinary = int64(len("new binary")) - 1
			t.Cleanup(func() { maxBinary = old })
			return context.Background()
		}},
		{"cancelled", func(t *testing.T, r *fakeRelease) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			r := newFakeRelease(t, newTag, map[string]string{"macharbor-darwin-arm64": "new binary"})
			in := newInstaller(t, r)
			if path, err := in.download(tc.mod(t, r), newTag); err == nil {
				t.Fatalf("download = %s, want an error", path)
			}
			wantFiles(t, in, "macharbor")
		})
	}
}

func TestDownloadRejectsBadTag(t *testing.T) {
	r := newFakeRelease(t, newTag, nil)
	in := newInstaller(t, r)
	for _, tag := range []string{"", "v0.2", "v0.2.0/../x", "v0.2.1-rc.1"} {
		if _, err := in.download(context.Background(), tag); err == nil {
			t.Errorf("download(%q) succeeded", tag)
		}
	}
	if got := r.requests(); len(got) != 0 {
		t.Fatalf("requests = %q, want none", got)
	}
}

func TestInstallerDefaults(t *testing.T) {
	in := Installer{}
	in.defaults()
	if !in.Key.Equal(ReleaseKey) {
		t.Error("the default key is not the release key")
	}
	if in.Base != "https://github.com/hundajejlols/macharbor/releases/download/" {
		t.Errorf("Base = %q", in.Base)
	}
	if in.Arch == "" || in.Client == nil {
		t.Errorf("Arch = %q, Client = %v", in.Arch, in.Client)
	}
}

func TestFetchLatest(t *testing.T) {
	g := newFakeGitHub(t, http.StatusOK, releaseJSON("v0.1.5", "notes", pageURL, false))
	rel, err := FetchLatest(context.Background(), nil, g.srv.URL, "v0.1.4")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Release{Tag: "v0.1.5", Notes: "notes", URL: pageURL}); rel != want {
		t.Fatalf("FetchLatest = %+v, want %+v", rel, want)
	}
}
