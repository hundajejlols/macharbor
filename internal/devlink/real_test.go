package devlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRealDevice pairs with a real service and uses a container on it, e.g.
//
//	MACHARBOR_DEVICE=192.0.2.24 MACHARBOR_CODE=... go test ./internal/devlink -run RealDevice -v
func TestRealDevice(t *testing.T) {
	host, code := os.Getenv("MACHARBOR_DEVICE"), os.Getenv("MACHARBOR_CODE")
	if host == "" || code == "" {
		t.Skip("needs MACHARBOR_DEVICE and MACHARBOR_CODE")
	}
	addr, err := Address(host)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	panel := identity(t)
	device, err := Pair(ctx, addr, panel, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Pair(ctx, addr, identity(t), code); !errors.Is(err, ErrCode) {
		t.Error("the code worked twice:", err)
	}
	c := Client(panel, device)
	do := func(method, path, body string, want int) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, "https://"+addr+path, bytes.NewReader([]byte(body)))
		start := time.Now()
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(method, path, err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		t.Logf("%s %s: %d in %s", method, path, resp.StatusCode, time.Since(start).Round(time.Millisecond))
		if resp.StatusCode != want {
			t.Errorf("%s %s: %d %s", method, path, resp.StatusCode, out)
		}
		return string(out)
	}
	t.Log(do("GET", "/api/device", "", 200))
	var made struct{ ID string }
	if err := json.Unmarshal([]byte(do("POST", "/api/containers", `{"name":"mhbtest-real","image":"nginx:alpine","ports":["8081:80"]}`, 201)), &made); err != nil {
		t.Fatal(err)
	}
	box := "/api/workloads/" + made.ID
	if out := do("POST", "/api/containers", `{"name":"mhbtest-real2","image":"nginx:alpine","ports":["8081:80"]}`, 409); !strings.Contains(out, "on this device") {
		t.Error(out)
	}
	if out := do("GET", "/api/workloads", "", 200); !strings.Contains(out, "mhbtest-real") || !strings.Contains(out, `"hasStats":true`) {
		t.Error(out)
	}
	do("GET", box+"/logs?tail=3", "", 200)
	do("GET", box+"/details", "", 200)
	do("POST", box+"/stop", "", 204)
	do("POST", box+"/start", "", 204)
	do("DELETE", box, "", 204)
	do("GET", "/api/settings", "", 404)
	do("DELETE", PairPath, "", 204)
	if code, _, err := call(c, "GET", addr, "/api/device"); err == nil && code == 200 {
		t.Error("still answers after the end of the pairing")
	}
}
