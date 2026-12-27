// Package dockerapi is a small client for the Docker Engine API on a unix
// socket. The docker CLI cannot hand a container's exact settings back to
// `create`, and copying data through it would need a process per folder.
package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Client talks to one engine.
type Client struct {
	http *http.Client
}

// New returns a client for the engine listening on the unix socket.
func New(socket string) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, "unix", socket)
			if err != nil && ctx.Err() == nil {
				return nil, errNotRunning
			}
			return conn, err
		},
	}}}
}

var errNotRunning = errors.New("OrbStack is not running")

// Error is an error answer of the engine.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return "docker: " + e.Message }

// IsNotFound reports whether the engine does not know the object.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// Mount is one mount of a container.
type Mount struct {
	Type        string // volume, bind, tmpfs, …
	Name        string // volume name
	Source      string
	Destination string
}

// Container is one row of the container list.
type Container struct {
	ID     string
	Name   string
	State  string
	Labels map[string]string
	Mounts []Mount
}

// Volume holds what is needed to create a volume again.
type Volume struct {
	Name    string
	Driver  string            `json:",omitempty"`
	Labels  map[string]string `json:",omitempty"`
	Options map[string]string `json:",omitempty"`
}

// Network holds what is needed to create a network again.
type Network struct {
	Name       string
	Driver     string            `json:",omitempty"`
	Internal   bool              `json:",omitempty"`
	Attachable bool              `json:",omitempty"`
	EnableIPv6 bool              `json:",omitempty"`
	IPAM       json.RawMessage   `json:",omitempty"`
	Options    map[string]string `json:",omitempty"`
	Labels     map[string]string `json:",omitempty"`
}

// Image identifies a local image.
type Image struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Size        int64
}

// do sends a request and returns the open body of a successful answer.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, ctype string, body io.Reader) (io.ReadCloser, error) {
	u := url.URL{Scheme: "http", Host: "docker", Path: path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error // its text repeats the URL
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, err
	}
	if res.StatusCode < 300 || res.StatusCode == http.StatusNotModified {
		return res.Body, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Message == "" {
		m.Message = fmt.Sprintf("status %d", res.StatusCode)
	}
	return nil, &Error{Status: res.StatusCode, Message: m.Message}
}

// call sends an optional JSON body and decodes the answer into out when set.
func (c *Client) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	ctype := ""
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ctype = bytes.NewReader(raw), "application/json"
	}
	rc, err := c.do(ctx, method, path, q, ctype, body)
	if err != nil {
		return err
	}
	defer rc.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, rc)
		return err
	}
	return json.NewDecoder(rc).Decode(out)
}

// Containers lists all containers, also the stopped ones.
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	var rows []struct {
		ID     string `json:"Id"`
		Names  []string
		State  string
		Labels map[string]string
		Mounts []Mount
	}
	if err := c.call(ctx, "GET", "/containers/json", url.Values{"all": {"1"}}, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(rows))
	for _, r := range rows {
		name := ""
		if len(r.Names) > 0 {
			name = strings.TrimPrefix(r.Names[0], "/")
		}
		out = append(out, Container{ID: r.ID, Name: name, State: r.State, Labels: r.Labels, Mounts: r.Mounts})
	}
	return out, nil
}

// Inspect returns the full description of a container, with its size.
func (c *Client) Inspect(ctx context.Context, id string) ([]byte, error) {
	rc, err := c.do(ctx, "GET", "/containers/"+id+"/json", url.Values{"size": {"1"}}, "", nil)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// Create creates a container without starting it.
func (c *Client) Create(ctx context.Context, name string, body any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, "POST", "/containers/create", url.Values{"name": {name}}, body, &out)
	return out.ID, err
}

func (c *Client) Start(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/containers/"+id+"/start", nil, nil, nil)
}

// Stop waits until the container has stopped.
func (c *Client) Stop(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/containers/"+id+"/stop", nil, nil, nil)
}

// Remove deletes a container; its volumes stay.
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.call(ctx, "DELETE", "/containers/"+id, url.Values{"force": {"1"}}, nil, nil)
}

// RemoveWithVolumes also deletes the nameless volumes that Docker made for the
// container because its image declares them. Named ones stay.
func (c *Client) RemoveWithVolumes(ctx context.Context, id string) error {
	return c.call(ctx, "DELETE", "/containers/"+id, url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
}

// Changes returns the paths added or modified compared with the image.
func (c *Client) Changes(ctx context.Context, id string) ([]string, error) {
	var rows []struct {
		Path string
		Kind int
	}
	if err := c.call(ctx, "GET", "/containers/"+id+"/changes", nil, nil, &rows); err != nil {
		return nil, err
	}
	const deleted = 2
	var out []string
	for _, r := range rows {
		if r.Kind != deleted {
			out = append(out, r.Path)
		}
	}
	return out, nil
}

// Export streams the container's own filesystem, without its mounts, as a tar.
func (c *Client) Export(ctx context.Context, id string) (io.ReadCloser, error) {
	return c.do(ctx, "GET", "/containers/"+id+"/export", nil, "", nil)
}

// Archive streams path of a container as a tar.
func (c *Client) Archive(ctx context.Context, id, path string) (io.ReadCloser, error) {
	return c.do(ctx, "GET", "/containers/"+id+"/archive", url.Values{"path": {path}}, "", nil)
}

// PutArchive extracts a tar into the folder path of a container, with the
// owners recorded in the tar.
func (c *Client) PutArchive(ctx context.Context, id, path string, tar io.Reader) error {
	rc, err := c.do(ctx, "PUT", "/containers/"+id+"/archive", url.Values{"path": {path}, "copyUIDGID": {"1"}}, "application/x-tar", tar)
	if err != nil {
		return err
	}
	return rc.Close()
}

// VolumeSizes returns the size in bytes of every volume whose size is known.
func (c *Client) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	var df struct {
		Volumes []struct {
			Name      string
			UsageData *struct{ Size int64 }
		}
	}
	if err := c.call(ctx, "GET", "/system/df", url.Values{"type": {"volume"}}, nil, &df); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, v := range df.Volumes {
		if v.UsageData != nil && v.UsageData.Size >= 0 {
			out[v.Name] = v.UsageData.Size
		}
	}
	return out, nil
}

func (c *Client) Volume(ctx context.Context, name string) (Volume, error) {
	var v Volume
	err := c.call(ctx, "GET", "/volumes/"+name, nil, nil, &v)
	return v, err
}

func (c *Client) CreateVolume(ctx context.Context, v Volume) error {
	return c.call(ctx, "POST", "/volumes/create", nil, map[string]any{
		"Name": v.Name, "Driver": v.Driver, "Labels": v.Labels, "DriverOpts": v.Options,
	}, nil)
}

func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.call(ctx, "DELETE", "/volumes/"+name, nil, nil, nil)
}

func (c *Client) Network(ctx context.Context, name string) (Network, error) {
	var n Network
	err := c.call(ctx, "GET", "/networks/"+name, nil, nil, &n)
	return n, err
}

func (c *Client) CreateNetwork(ctx context.Context, n Network) error {
	return c.call(ctx, "POST", "/networks/create", nil, n, nil)
}

func (c *Client) RemoveNetwork(ctx context.Context, name string) error {
	return c.call(ctx, "DELETE", "/networks/"+name, nil, nil, nil)
}

func (c *Client) Image(ctx context.Context, ref string) (Image, error) {
	var i Image
	err := c.call(ctx, "GET", "/images/"+ref+"/json", nil, nil, &i)
	return i, err
}

// SaveImage streams an image, as `docker save` does.
func (c *Client) SaveImage(ctx context.Context, ref string) (io.ReadCloser, error) {
	return c.do(ctx, "GET", "/images/get", url.Values{"names": {ref}}, "", nil)
}

// LoadImage reads what SaveImage wrote.
func (c *Client) LoadImage(ctx context.Context, tar io.Reader) error {
	rc, err := c.do(ctx, "POST", "/images/load", url.Values{"quiet": {"1"}}, "application/x-tar", tar)
	if err != nil {
		return err
	}
	return streamError(rc)
}

// PullImage downloads name:tag or name@digest.
func (c *Client) PullImage(ctx context.Context, ref string) error {
	return c.PullImageProgress(ctx, ref, nil)
}

// PullImageProgress is PullImage that tells how many bytes are there. The total
// grows while the engine learns the sizes of the layers; layers that this Mac
// has already do not count.
func (c *Client) PullImageProgress(ctx context.Context, ref string, progress func(done, total int64)) error {
	q := url.Values{"fromImage": {ref}}
	if !strings.Contains(ref, "@") {
		// Without a tag the engine would download every tag.
		repo, tag := splitTag(ref)
		q = url.Values{"fromImage": {repo}, "tag": {tag}}
	}
	rc, err := c.do(ctx, "POST", "/images/create", q, "", nil)
	if err != nil {
		return err
	}
	type layer struct{ done, total int64 }
	layers := map[string]layer{}
	return readStream(rc, func(m streamMessage) {
		l := layers[m.ID]
		switch m.Status {
		case "Downloading":
			l = layer{m.Detail.Current, max(m.Detail.Total, m.Detail.Current)}
		case "Download complete", "Pull complete":
			l.done = l.total
		default:
			return
		}
		if progress == nil || l == layers[m.ID] {
			return
		}
		layers[m.ID] = l
		var sum layer
		for _, l := range layers {
			sum.done, sum.total = sum.done+l.done, sum.total+l.total
		}
		progress(sum.done, sum.total)
	})
}

// RemoveImage deletes an image that no container uses.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.call(ctx, "DELETE", "/images/"+ref, nil, nil, nil)
}

// TagImage gives the image src the name ref.
func (c *Client) TagImage(ctx context.Context, src, ref string) error {
	repo, tag := splitTag(ref)
	return c.call(ctx, "POST", "/images/"+src+"/tag", url.Values{"repo": {repo}, "tag": {tag}}, nil, nil)
}

// Pullable reports whether the registry still serves ref (name@digest).
func (c *Client) Pullable(ctx context.Context, ref string) bool {
	return c.call(ctx, "GET", "/distribution/"+ref+"/json", nil, nil, nil) == nil
}

// splitTag splits name[:tag]; a colon before a slash belongs to a port.
func splitTag(ref string) (repo, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

type streamMessage struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error"`
	Detail struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
}

// streamError reads a progress stream to its end.
func streamError(rc io.ReadCloser) error { return readStream(rc, func(streamMessage) {}) }

// readStream passes on the messages of a progress stream; errors that happen
// after the answer has started are messages inside it.
func readStream(rc io.ReadCloser, on func(streamMessage)) error {
	defer rc.Close()
	dec := json.NewDecoder(rc)
	for {
		var m streamMessage
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return &Error{Status: http.StatusOK, Message: m.Error}
		}
		on(m)
	}
}
