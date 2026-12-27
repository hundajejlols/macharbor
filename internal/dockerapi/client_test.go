package dockerapi

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// serve runs h on a unix socket and returns a client for it.
func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	// A short path: unix socket paths are limited to about 100 bytes.
	dir, err := os.MkdirTemp("/tmp", "mhb")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(func() { srv.Close(); os.RemoveAll(dir) })
	return New(sock)
}

func TestContainersListsStoppedOnesToo(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/containers/json" || r.URL.Query().Get("all") != "1" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		io.WriteString(w, `[{"Id":"abc","Names":["/web"],"State":"exited","Labels":{"a":"b"},"Mounts":[{"Type":"volume","Name":"v","Source":"/x","Destination":"/data"}]}]`)
	})
	got, err := c.Containers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Container{{ID: "abc", Name: "web", State: "exited", Labels: map[string]string{"a": "b"},
		Mounts: []Mount{{Type: "volume", Name: "v", Source: "/x", Destination: "/data"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestErrorCarriesTheEngineMessage(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, `{"message":"No such container: x"}`)
	})
	_, err := c.Inspect(context.Background(), "x")
	if !IsNotFound(err) || !strings.Contains(err.Error(), "No such container: x") {
		t.Errorf("err = %v", err)
	}
}

func TestStopOfAStoppedContainerIsNotAnError(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/containers/abc/stop" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		w.WriteHeader(http.StatusNotModified)
	})
	if err := c.Stop(context.Background(), "abc"); err != nil {
		t.Error(err)
	}
}

func TestRemoveKeepsVolumes(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/containers/abc" || r.URL.Query().Get("force") != "1" || r.URL.Query().Has("v") {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		w.WriteHeader(204)
	})
	if err := c.Remove(context.Background(), "abc"); err != nil {
		t.Error(err)
	}
}

func TestRemoveWithVolumes(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); r.Method != "DELETE" || q.Get("force") != "1" || q.Get("v") != "1" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		w.WriteHeader(204)
	})
	if err := c.RemoveWithVolumes(context.Background(), "abc"); err != nil {
		t.Error(err)
	}
}

func TestCreateSendsTheBodyAndReturnsTheID(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/containers/create" || r.URL.Query().Get("name") != "web" || body["Image"] != "nginx" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %v", r.Method, r.URL, body)
		}
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"new"}`)
	})
	id, err := c.Create(context.Background(), "web", map[string]any{"Image": "nginx"})
	if err != nil || id != "new" {
		t.Errorf("%q %v", id, err)
	}
}

func TestChangesReturnsAddedAndModifiedPaths(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"Path":"/etc","Kind":0},{"Path":"/etc/new","Kind":1},{"Path":"/etc/gone","Kind":2}]`)
	})
	got, err := c.Changes(context.Background(), "abc")
	if err != nil || !reflect.DeepEqual(got, []string{"/etc", "/etc/new"}) {
		t.Errorf("%v %v", got, err)
	}
}

func TestChangesOfAnUntouchedContainer(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "null") })
	if got, err := c.Changes(context.Background(), "abc"); err != nil || len(got) != 0 {
		t.Errorf("%v %v", got, err)
	}
}

func TestArchiveBothWays(t *testing.T) {
	var put string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/abc/archive" || r.URL.Query().Get("path") != "/mhb/0/." {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		if r.Method == "PUT" {
			if r.URL.Query().Get("copyUIDGID") != "1" {
				t.Error("owners would be lost")
			}
			b, _ := io.ReadAll(r.Body)
			put = string(b)
			return
		}
		io.WriteString(w, "tar")
	})
	rc, err := c.Archive(context.Background(), "abc", "/mhb/0/.")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "tar" {
		t.Errorf("%q", b)
	}
	if err := c.PutArchive(context.Background(), "abc", "/mhb/0/.", strings.NewReader("in")); err != nil || put != "in" {
		t.Errorf("%q %v", put, err)
	}
}

func TestVolumeSizes(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/system/df" || r.URL.Query().Get("type") != "volume" {
			t.Errorf("%s", r.URL)
		}
		io.WriteString(w, `{"Volumes":[{"Name":"a","UsageData":{"Size":5}},{"Name":"b","UsageData":{"Size":-1}},{"Name":"c"}]}`)
	})
	got, err := c.VolumeSizes(context.Background())
	if err != nil || !reflect.DeepEqual(got, map[string]int64{"a": 5}) {
		t.Errorf("%v %v", got, err)
	}
}

func TestVolumeRoundTrip(t *testing.T) {
	var body map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /volumes/v":
			io.WriteString(w, `{"Name":"v","Driver":"local","Labels":{"l":"1"},"Options":null}`)
		case "POST /volumes/create":
			json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(201)
			io.WriteString(w, `{}`)
		case "DELETE /volumes/v":
			w.WriteHeader(204)
		default:
			t.Errorf("%s %s", r.Method, r.URL)
		}
	})
	ctx := context.Background()
	v, err := c.Volume(ctx, "v")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateVolume(ctx, v); err != nil {
		t.Fatal(err)
	}
	if body["Name"] != "v" || body["Driver"] != "local" || body["Labels"].(map[string]any)["l"] != "1" {
		t.Errorf("%v", body)
	}
	if err := c.RemoveVolume(ctx, "v"); err != nil {
		t.Error(err)
	}
}

func TestNetworkRoundTrip(t *testing.T) {
	var body map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /networks/n":
			io.WriteString(w, `{"Name":"n","Id":"1","Driver":"bridge","Internal":true,"IPAM":{"Driver":"default","Config":[{"Subnet":"192.0.2.0/24"}]},"Labels":{"l":"1"}}`)
		case "POST /networks/create":
			json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(201)
			io.WriteString(w, `{}`)
		default:
			t.Errorf("%s %s", r.Method, r.URL)
		}
	})
	ctx := context.Background()
	n, err := c.Network(ctx, "n")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateNetwork(ctx, n); err != nil {
		t.Fatal(err)
	}
	if body["Name"] != "n" || body["Internal"] != true || body["IPAM"] == nil || body["Id"] != nil {
		t.Errorf("%v", body)
	}
}

func TestPullReportsAnErrorInsideTheStream(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/create" || r.URL.Query().Get("fromImage") != "x@sha256:1" {
			t.Errorf("%s", r.URL)
		}
		io.WriteString(w, `{"status":"Pulling"}`+"\n"+`{"error":"manifest unknown"}`+"\n")
	})
	if err := c.PullImage(context.Background(), "x@sha256:1"); err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Errorf("err = %v", err)
	}
}

func TestPullOfATag(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("fromImage") != "host:5000/app" || q.Get("tag") != "1" {
			t.Errorf("%s", r.URL)
		}
	})
	if err := c.PullImage(context.Background(), "host:5000/app:1"); err != nil {
		t.Error(err)
	}
}

func TestPullWithoutATagMeansLatest(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("fromImage") != "host:5000/app" || q.Get("tag") != "latest" {
			t.Errorf("%s", r.URL)
		}
	})
	if err := c.PullImage(context.Background(), "host:5000/app"); err != nil {
		t.Error(err)
	}
}

func TestPullableAsksTheRegistry(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/distribution/app@sha256:1/json" {
			io.WriteString(w, `{}`)
			return
		}
		w.WriteHeader(403)
	})
	if !c.Pullable(context.Background(), "app@sha256:1") || c.Pullable(context.Background(), "local@sha256:2") {
		t.Error("wrong answer")
	}
}

func TestSaveLoadAndTag(t *testing.T) {
	var loaded string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images/get":
			if r.URL.Query().Get("names") != "app:1" {
				t.Errorf("%s", r.URL)
			}
			io.WriteString(w, "img")
		case "/images/load":
			b, _ := io.ReadAll(r.Body)
			loaded = string(b)
			io.WriteString(w, `{"stream":"Loaded"}`)
		case "/images/sha256:1/tag":
			if q := r.URL.Query(); q.Get("repo") != "app" || q.Get("tag") != "1" {
				t.Errorf("%s", r.URL)
			}
			w.WriteHeader(201)
		default:
			t.Errorf("%s", r.URL)
		}
	})
	ctx := context.Background()
	rc, err := c.SaveImage(ctx, "app:1")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if err := c.LoadImage(ctx, rc); err != nil || loaded != "img" {
		t.Errorf("%q %v", loaded, err)
	}
	if err := c.TagImage(ctx, "sha256:1", "app:1"); err != nil {
		t.Error(err)
	}
}

func TestEngineNotRunning(t *testing.T) {
	_, err := New("/tmp/mhb-no-such.sock").Containers(context.Background())
	if err == nil || !strings.Contains(err.Error(), "OrbStack is not running") {
		t.Errorf("err = %v", err)
	}
}

func TestPullTellsHowMuchIsThere(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		for _, line := range []string{
			`{"status":"Pulling from app","id":"1"}`,
			`{"status":"Already exists","id":"aa"}`,
			`{"status":"Downloading","id":"bb","progressDetail":{"current":10,"total":100}}`,
			`{"status":"Downloading","id":"cc","progressDetail":{"current":5,"total":50}}`,
			`{"status":"Download complete","id":"bb","progressDetail":{}}`,
			`{"status":"Extracting","id":"bb","progressDetail":{"current":3,"total":100}}`,
			`{"status":"Pull complete","id":"cc","progressDetail":{}}`,
			`{"status":"Status: Downloaded"}`,
		} {
			io.WriteString(w, line+"\n")
		}
	})
	var got [][2]int64
	err := c.PullImageProgress(context.Background(), "app:1", func(done, total int64) { got = append(got, [2]int64{done, total}) })
	want := [][2]int64{{10, 100}, {15, 150}, {105, 150}, {150, 150}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %v", got, err)
	}
}

func TestRemoveImage(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/images/host/app:1" || r.URL.Query().Has("force") {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		io.WriteString(w, `[]`)
	})
	if err := c.RemoveImage(context.Background(), "host/app:1"); err != nil {
		t.Error(err)
	}
}
