package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/devices"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

const (
	// maxDeviceAnswer bounds what a device may answer to one request.
	maxDeviceAnswer = 16 << 20

	codeRefused = "The code was not accepted. It may be mistyped or older than 10 minutes. Run sudo macharbor-agent pair for a new one."
)

// deviceRoutes serves the paired Linux devices. What goes on to a device is an
// explicit list. Nothing of the browser goes with it: no cookie, no login.
func (s *server) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		list, _ := s.opts.Devices.List()
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("POST /api/devices", s.handleDeviceAdd)
	const one = "/api/devices/{device}"
	mux.HandleFunc("PUT "+one, s.handleDeviceChange)
	mux.HandleFunc("DELETE "+one, s.handleDeviceRemove)
	mux.HandleFunc("POST "+one+"/retry", func(w http.ResponseWriter, r *http.Request) {
		if err := s.opts.Devices.Retry(r.PathValue("device")); err != nil {
			writeError(w, deviceError(err, "", ""))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// The list, fresh from the device.
	mux.HandleFunc("GET "+one+"/workloads", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		ctx, cancel := context.WithTimeout(r.Context(), s.opts.WorkloadsTimeout)
		defer cancel()
		if err := s.opts.Devices.Refresh(ctx, d.ID); err != nil {
			writeError(w, deviceError(err, d.Name, ""))
			return
		}
		d, _ = s.opts.Devices.Get(d.ID)
		writeJSON(w, http.StatusOK, d)
	}))
	mux.HandleFunc("GET "+one+"/metrics", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		q := r.URL.Query()
		s.deviceRead(w, r, d, "/api/metrics?"+url.Values{"target": {q.Get("target")}, "range": {q.Get("range")}}.Encode())
	}))

	mux.HandleFunc("GET "+one+"/projects/{name}", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceRead(w, r, d, "/api/projects/"+r.PathValue("name"))
	}))
	mux.HandleFunc("DELETE "+one+"/projects/{name}", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		name := r.PathValue("name")
		s.deviceDelete(w, r, d, kindCompose, name, "/api/projects/"+name, func(w engine.Workload) bool { return w.ComposeProject == name })
	}))
	mux.HandleFunc("POST "+one+"/projects/{name}/{action}", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceAction(w, r, d, kindCompose, r.PathValue("name"), "/api/projects/"+r.PathValue("name"))
	}))

	const box = one + "/workloads/" + orbstack.DockerName + "/" + string(engine.KindContainer) + "/{name}"
	id := func(r *http.Request) string {
		return orbstack.DockerName + "/" + string(engine.KindContainer) + "/" + r.PathValue("name")
	}
	mux.HandleFunc("GET "+box+"/logs", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		path := "/api/workloads/" + id(r) + "/logs"
		if tail := r.URL.Query().Get("tail"); tail != "" {
			path += "?tail=" + url.QueryEscape(tail)
		}
		s.deviceRead(w, r, d, path)
	}))
	mux.HandleFunc("GET "+box+"/details", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceRead(w, r, d, "/api/workloads/"+id(r)+"/details")
	}))
	mux.HandleFunc("GET "+box+"/console", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceConsole(w, r, d, id(r))
	}))
	mux.HandleFunc("DELETE "+box, s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceDelete(w, r, d, string(engine.KindContainer), nameOnDevice(d, id(r)), "/api/workloads/"+id(r), func(w engine.Workload) bool { return w.ID == id(r) })
	}))
	mux.HandleFunc("POST "+box+"/{action}", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceAction(w, r, d, string(engine.KindContainer), nameOnDevice(d, id(r)), "/api/workloads/"+id(r))
	}))

	mux.HandleFunc("POST "+one+"/containers", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceCreate(w, r, d, string(engine.KindContainer), "/api/containers")
	}))
	mux.HandleFunc("POST "+one+"/compose", s.onDevice(func(w http.ResponseWriter, r *http.Request, d devices.State) {
		s.deviceCreate(w, r, d, kindCompose, "/api/compose")
	}))
}

// safeName is a name or ID of Docker; it cannot change the path on the device.
var safeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// onDevice finds the device of a request.
func (s *server) onDevice(h func(http.ResponseWriter, *http.Request, devices.State)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, ok := s.opts.Devices.Get(r.PathValue("device"))
		if name := r.PathValue("name"); !ok || name != "" && !safeName.MatchString(name) {
			writeErrMsg(w, http.StatusNotFound, "Object not found")
			return
		}
		h(w, r, d)
	}
}

func nameOnDevice(d devices.State, id string) string {
	for _, w := range d.Workloads {
		if w.ID == id {
			return w.Name
		}
	}
	return id[strings.LastIndex(id, "/")+1:]
}

// deviceError is the answer for an error of package devices. name is the name
// of the device; address is what the user typed, if the request had one.
func deviceError(err error, name, address string) error {
	var ne devices.NameError
	switch {
	case errors.As(err, &ne):
		return answer{code: http.StatusBadRequest, msg: ne.Error(), field: "name"}
	case errors.Is(err, devices.ErrNotFound):
		return answer{code: http.StatusNotFound, msg: "Object not found"}
	case errors.Is(err, devices.ErrAddress):
		return answer{code: http.StatusBadRequest, msg: "Enter a name or an IP address, for example 192.0.2.24 or raspberrypi.local.", field: "address"}
	case errors.Is(err, devices.ErrCode):
		return answer{code: http.StatusBadRequest, msg: codeRefused, field: "code"}
	case errors.Is(err, devices.ErrRefused) && address != "":
		return answer{code: http.StatusBadGateway, msg: "Another device answers at " + address + ", or this one was paired again.", field: "address"}
	case errors.Is(err, devices.ErrRefused):
		return answer{code: http.StatusBadGateway, msg: name + " does not accept this Mac any more. Add it again with a new code."}
	case devices.Blocked(err):
		a := answer{code: http.StatusBadGateway, msg: "macOS does not let MacHarbor reach " + cmp.Or(address, name) + ". Choose Allow on the Mac’s own screen, or turn on macharbor in System Settings, Privacy & Security, Local Network. Then try again."}
		if address != "" {
			a.field = "address"
		}
		return a
	case errors.Is(err, devices.ErrNoAnswer) && address != "":
		return answer{code: http.StatusBadGateway, msg: "No answer from " + address + ". Check the address, and that the device is on and on the same network as this Mac.", field: "address"}
	case errors.Is(err, devices.ErrNoAnswer):
		return answer{code: http.StatusBadGateway, msg: name + " does not answer. Check that it has power and is on your network."}
	}
	return err
}

func (s *server) handleDeviceAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
		Code    string `json:"code"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opts.Devices == nil {
		writeError(w, engine.ErrUnsupported)
		return
	}
	d, err := s.opts.Devices.Add(r.Context(), body.Address, body.Code)
	if err != nil {
		slog.Info("device not added", "err", err)
		writeError(w, deviceError(err, "", strings.TrimSpace(body.Address)))
		return
	}
	slog.Info("device added", "device", d.ID, "user", current(r).session.Username)
	writeJSON(w, http.StatusCreated, d)
}

func (s *server) handleDeviceChange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if err := s.opts.Devices.Change(r.Context(), r.PathValue("device"), body.Name, body.Address); err != nil {
		writeError(w, deviceError(err, "", strings.TrimSpace(body.Address)))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDeviceRemove answers {"told": false} when the device still trusts this
// Mac, because it could not be reached.
func (s *server) handleDeviceRemove(w http.ResponseWriter, r *http.Request) {
	told, err := s.opts.Devices.Remove(r.Context(), r.PathValue("device"))
	if err != nil {
		writeError(w, deviceError(err, "", ""))
		return
	}
	slog.Info("device removed", "device", r.PathValue("device"), "user", current(r).session.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"told": told})
}

type deviceReply struct {
	code  int
	plain bool // text and not JSON
	body  []byte
}

func (a deviceReply) write(w http.ResponseWriter) {
	if a.code == http.StatusNoContent {
		w.WriteHeader(a.code)
		return
	}
	typ := "application/json"
	if a.plain {
		typ = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", typ)
	w.WriteHeader(a.code)
	_, _ = w.Write(a.body)
}

// askDevice sends a request on. An answer that is not a success is an error.
func (s *server) askDevice(ctx context.Context, d devices.State, method, path string, body []byte) (deviceReply, error) {
	var h http.Header
	if body != nil {
		h = http.Header{"Content-Type": {"application/json"}}
	}
	resp, err := s.opts.Devices.Do(ctx, d.ID, method, path, h, body)
	if err != nil {
		return deviceReply{}, deviceError(err, d.Name, "")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDeviceAnswer+1))
	if err != nil {
		return deviceReply{}, deviceError(devices.Explain(err), d.Name, "")
	}
	odd := answer{code: http.StatusBadGateway, msg: d.Name + " gave an answer that this panel does not understand."}
	if len(raw) > maxDeviceAnswer {
		return deviceReply{}, odd
	}
	plain := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain")
	switch {
	case slices.Contains([]int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, resp.StatusCode):
		if !plain && resp.StatusCode != http.StatusNoContent && !json.Valid(raw) {
			return deviceReply{}, odd
		}
		return deviceReply{code: resp.StatusCode, plain: plain, body: raw}, nil
	case resp.StatusCode < 400, resp.StatusCode == http.StatusUnauthorized: // 401 would end the session in the browser
		return deviceReply{}, odd
	}
	var e struct{ Error, Field string }
	if json.Unmarshal(raw, &e) != nil || e.Error == "" {
		return deviceReply{}, odd
	}
	return deviceReply{}, answer{code: resp.StatusCode, msg: e.Error, field: e.Field}
}

func (s *server) deviceRead(w http.ResponseWriter, r *http.Request, d devices.State, path string) {
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	reply, err := s.askDevice(ctx, d, http.MethodGet, path, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	reply.write(w)
}

// deviceExtra lets the device, which has the same limits, say itself that
// something took too long.
var deviceExtra = 10 * time.Second

// deviceTask does a change on a device as a task of the log.
func (s *server) deviceTask(ctx context.Context, w http.ResponseWriter, d devices.State, action, kind, name, method, path string, body []byte) bool {
	task := s.opts.Tasks.Begin(ctx, action, kind, name+" on "+d.Name)
	reply, err := s.askDevice(ctx, d, method, path, body)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = answer{code: http.StatusGatewayTimeout, msg: d.Name + " has not finished in time. It may still be working on it."}
		}
		var an answer
		if errors.As(err, &an) && (slices.Contains([]int{http.StatusBadRequest, http.StatusNotFound, http.StatusNotImplemented}, an.code) || action == "create" && an.code == http.StatusConflict && an.field != "") {
			task.Drop() // refused before anything was done, see RunTask
		} else {
			task.End(tasklog.StateFailed, taskError(ctx, err))
		}
		writeError(w, err)
		return false
	}
	task.End(tasklog.StateDone, "")
	reply.write(w)
	return true
}

func (s *server) deviceAction(w http.ResponseWriter, r *http.Request, d devices.State, kind, name, path string) {
	action := r.PathValue("action")
	if !slices.Contains([]string{"start", "stop", "restart"}, action) {
		writeErrMsg(w, http.StatusNotFound, "Action not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout+deviceExtra)
	defer cancel()
	s.deviceTask(ctx, w, d, action, kind, name, http.MethodPost, path+"/"+action, nil)
}

func (s *server) deviceDelete(w http.ResponseWriter, r *http.Request, d devices.State, kind, name, path string, gone func(engine.Workload) bool) {
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout+deviceExtra)
	defer cancel()
	if s.deviceTask(ctx, w, d, "delete", kind, name, http.MethodDelete, path, nil) {
		s.opts.Devices.Forget(d.ID, slices.DeleteFunc(slices.Clone(d.Workloads), func(w engine.Workload) bool { return !gone(w) }))
	}
}

func (s *server) deviceCreate(w http.ResponseWriter, r *http.Request, d devices.State, kind, path string) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var body struct{ Name, Project string }
	if err == nil {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.CreateTimeout+deviceExtra)
	defer cancel()
	s.deviceTask(ctx, w, d, "create", kind, body.Name+body.Project, http.MethodPost, path, raw)
}

// remoteConsole is the WebSocket of a console on a device.
type remoteConsole struct {
	ws  *websocket.Conn
	msg io.Reader // the message being read

	code   websocket.StatusCode // why the device ended it; valid after Read failed
	reason string
}

func (c *remoteConsole) Read(p []byte) (int, error) {
	for {
		if c.msg == nil {
			_, msg, err := c.ws.Reader(context.Background()) // until Close
			if err != nil {
				var ce websocket.CloseError
				if errors.As(err, &ce) {
					c.code, c.reason = ce.Code, ce.Reason
				}
				return 0, io.EOF
			}
			c.msg = msg
		}
		n, err := c.msg.Read(p)
		if err == io.EOF {
			c.msg, err = nil, nil
			if n == 0 {
				continue
			}
		}
		return n, err
	}
}

func (c *remoteConsole) Write(p []byte) (int, error) {
	if err := c.ws.Write(context.Background(), websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *remoteConsole) Close() error { return c.ws.Close(websocket.StatusNormalClosure, "") }

func (c *remoteConsole) Resize(cols, rows int) error {
	raw, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
	ctx, cancel := context.WithTimeout(context.Background(), consoleDialTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, raw)
}

// deviceConsole asks for the login here and then connects the browser with the
// console of the device.
func (s *server) deviceConsole(w http.ResponseWriter, r *http.Request, d devices.State, id string) {
	i := slices.IndexFunc(d.Workloads, func(w engine.Workload) bool { return w.ID == id })
	if i < 0 {
		writeErrMsg(w, http.StatusNotFound, "Object not found")
		return
	}
	if d.Workloads[i].State != engine.StateRunning {
		writeErrMsg(w, http.StatusConflict, "Object is not running")
		return
	}
	var remote *remoteConsole
	dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
		client, addr, err := s.opts.Devices.Dialer(d.ID)
		if err != nil {
			return nil, err
		}
		ws, resp, err := websocket.Dial(ctx, "wss://"+addr+"/api/workloads/"+id+"/console",
			&websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {"https://" + addr}}})
		if err != nil {
			if resp != nil && resp.StatusCode == http.StatusConflict {
				return nil, errors.New("it is not running")
			}
			return nil, deviceError(devices.Explain(err), d.Name, "")
		}
		ws.SetReadLimit(consoleReadLimit)
		remote = &remoteConsole{ws: ws}
		return remote, nil
	}
	s.serveConsole(w, r,
		func(context.Context) (consoleTarget, loginPlan) {
			return consoleTarget{promptName: d.Workloads[i].Name + " on " + d.Name, auditID: "@" + d.ID + "/" + id, hintLine: hostConsoleLoginLine},
				loginPlan{method: loginPanel, check: s.opts.Auth.Check}
		},
		func() (engine.ConsoleSpec, error) { return engine.ConsoleSpec{Dial: dial}, nil },
		func(context.Context, int) (websocket.StatusCode, string) {
			switch remote.code {
			case closeIdle, closeTooMany, closeStartFail, closeStopped, websocket.StatusNormalClosure:
				return remote.code, remote.reason
			}
			return websocket.StatusNormalClosure, "The connection to the device ended"
		},
	)
}
