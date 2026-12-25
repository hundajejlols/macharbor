package qemu

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// fakeQMP is a QMP server. reply returns the raw lines for one request; nil
// means the server stays silent.
func fakeQMP(t *testing.T, reply func(cmd string) []string) (sock string, requests <-chan map[string]any) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mhb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock = filepath.Join(dir, "q")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan map[string]any, 16)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintln(conn, `{"QMP": {"version": {}, "capabilities": []}}`)
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			var req map[string]any
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				return
			}
			ch <- req
			for _, l := range reply(req["execute"].(string)) {
				fmt.Fprintln(conn, l)
			}
		}
	}()
	return sock, ch
}

func ok(string) []string {
	return []string{`{"event": "RTC_CHANGE", "data": {}}`, `{"return": {}}`}
}

func dialTest(t *testing.T, sock string) *QMPClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := DialQMP(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestQMPCommandsSendExactRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(context.Context, *QMPClient) error
		want string
	}{
		{"password", func(ctx context.Context, c *QMPClient) error { return c.SetVNCPassword(ctx, "pw") },
			`{"execute":"set_password","arguments":{"protocol":"vnc","password":"pw"}}`},
		{"powerdown", func(ctx context.Context, c *QMPClient) error { return c.SystemPowerdown(ctx) }, `{"execute":"system_powerdown"}`},
		{"reset", func(ctx context.Context, c *QMPClient) error { return c.SystemReset(ctx) }, `{"execute":"system_reset"}`},
		{"quit", func(ctx context.Context, c *QMPClient) error { return c.Quit(ctx) }, `{"execute":"quit"}`},
		{"eject", func(ctx context.Context, c *QMPClient) error { return c.EjectCDROM(ctx, "cd0") },
			`{"execute":"eject","arguments":{"id":"cd0","force":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock, reqs := fakeQMP(t, ok)
			c := dialTest(t, sock)
			if got := (<-reqs)["execute"]; got != "qmp_capabilities" {
				t.Fatalf("first command = %v", got)
			}
			if err := tc.call(context.Background(), c); err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := <-reqs; !reflect.DeepEqual(got, want) {
				t.Fatalf("request = %v, want %v", got, want)
			}
		})
	}
}

func TestQMPQueryStatusMapsStates(t *testing.T) {
	for status, want := range map[string]engine.State{
		"running": engine.StateRunning, "paused": engine.StatePaused,
		"prelaunch": engine.StateStarting, "shutdown": engine.StateStopped,
		"internal-error": engine.StateUnknown,
	} {
		sock, _ := fakeQMP(t, func(cmd string) []string {
			if cmd == "query-status" {
				return []string{`{"event":"RESUME"}`, `{"return":{"status":"` + status + `"}}`}
			}
			return ok(cmd)
		})
		got, err := dialTest(t, sock).QueryStatus(context.Background())
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", status, got, err, want)
		}
	}
}

func TestQMPErrorReply(t *testing.T) {
	sock, _ := fakeQMP(t, func(cmd string) []string {
		if cmd == "eject" {
			return []string{`{"error":{"class":"GenericError","desc":"Device is locked"}}`}
		}
		return ok(cmd)
	})
	err := dialTest(t, sock).EjectCDROM(context.Background(), "cd0")
	if err == nil || !strings.Contains(err.Error(), "Device is locked") {
		t.Fatalf("err = %v", err)
	}
}

func TestQMPSilentServerHonorsContext(t *testing.T) {
	for name, stop := range map[string]func(context.Context) (context.Context, context.CancelFunc){
		"deadline": func(c context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(c, 50*time.Millisecond)
		},
		"cancel": func(c context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(c)
			time.AfterFunc(50*time.Millisecond, cancel)
			return ctx, cancel
		},
	} {
		t.Run(name, func(t *testing.T) {
			sock, _ := fakeQMP(t, func(cmd string) []string {
				if cmd == "query-status" {
					return nil
				}
				return ok(cmd)
			})
			c := dialTest(t, sock)
			ctx, cancel := stop(context.Background())
			defer cancel()
			start := time.Now()
			_, err := c.QueryStatus(ctx)
			if err == nil || err != ctx.Err() {
				t.Fatalf("err = %v, want %v", err, ctx.Err())
			}
			if time.Since(start) > 2*time.Second {
				t.Fatal("did not stop in time")
			}
		})
	}
}
