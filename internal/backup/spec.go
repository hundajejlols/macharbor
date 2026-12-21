package backup

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

// renames maps the names in a backup to those of the restored object. Names
// that are not listed stay.
type renames struct {
	copied     bool              // next to the original, not in place of it
	project    string            // new Compose project, for a copied one
	composeDir string            // folder of its Compose file; "" when it has none
	containers map[string]string // names
	data       map[string]string // volumes and paths
	networks   map[string]string
	ids        map[string]string // container IDs, filled while they are created
}

func (r renames) to(m map[string]string, name string) string {
	if n, ok := m[name]; ok {
		return n
	}
	return name
}

type object = map[string]any

func sub(o object, key string) object {
	v, _ := o[key].(object)
	return v
}

// createBody turns the saved description of a container into the request that
// creates it again.
func createBody(c container, r renames, image string) (object, error) {
	var full object
	dec := json.NewDecoder(bytes.NewReader(c.raw))
	dec.UseNumber() // memory limits do not fit a float
	if err := dec.Decode(&full); err != nil {
		return nil, err
	}
	body, host := sub(full, "Config"), sub(full, "HostConfig")
	if body == nil || host == nil {
		return nil, errBadSettings
	}
	body["Image"] = image
	body["HostConfig"] = host
	delete(body, "MacAddress") // the engine picks a free one

	// Unless the user chose a hostname it is the old container's ID.
	if h, _ := body["Hostname"].(string); h == "" || strings.HasPrefix(c.ID, h) {
		delete(body, "Hostname")
	}
	renameLabels(sub(body, "Labels"), r)
	renameMounts(c, host, r)

	mode, _ := host["NetworkMode"].(string)
	ownNetwork := true
	for _, k := range []string{"NetworkMode", "PidMode", "IpcMode"} {
		v, _ := host[k].(string)
		if id, ok := strings.CutPrefix(v, "container:"); ok {
			host[k] = "container:" + r.to(r.ids, id)
			if k == "NetworkMode" {
				ownNetwork = false
				delete(body, "Hostname")
				delete(body, "Domainname")
				delete(body, "ExposedPorts")
			}
		}
	}
	if ownNetwork {
		host["NetworkMode"] = r.to(r.networks, mode)
		body["NetworkingConfig"] = object{"EndpointsConfig": endpoints(c, full, mode, r)}
	}
	if r.copied {
		// It uses the ports of the original, so it must not start by itself
		// after a reboot and take them first.
		host["RestartPolicy"] = object{"Name": "no"}
		delete(host, "Links")
	}
	return body, nil
}

func renameLabels(l object, r renames) {
	delete(l, "com.docker.compose.replace")
	if !r.copied || l[composeProject] == nil {
		return
	}
	l[composeProject] = r.project
	if r.composeDir == "" {
		delete(l, composeFiles)
		delete(l, composeDir)
		return
	}
	l[composeFiles] = filepath.Join(r.composeDir, "compose.yaml")
	l[composeDir] = r.composeDir
}

// renameMounts points the mounts at the restored volumes and folders and names
// the volumes that the engine had created by itself.
func renameMounts(c container, host object, r renames) {
	from := map[string]string{} // place in the container -> volume or path
	for _, m := range c.Mounts {
		src := m.Source
		if m.Type == "volume" {
			src = m.Name
		}
		from[filepath.Clean(m.Destination)] = src
	}
	named := map[string]bool{}
	target := func(dst, old string) string {
		dst = filepath.Clean(dst)
		named[dst] = true
		if src, ok := from[dst]; ok {
			if n, ok := r.data[src]; ok {
				return n
			}
			return src
		}
		return old
	}
	binds := []any{}
	list, _ := host["Binds"].([]any)
	for _, b := range list {
		s, _ := b.(string)
		src, rest, ok := strings.Cut(s, ":")
		if !ok { // only a path in the container: a volume without a name
			continue
		}
		dst, opts, hasOpts := strings.Cut(rest, ":")
		s = target(dst, src) + ":" + dst
		if hasOpts {
			s += ":" + opts
		}
		binds = append(binds, s)
	}
	mounts, _ := host["Mounts"].([]any)
	for _, x := range mounts {
		m, ok := x.(object)
		if !ok || (m["Type"] != "volume" && m["Type"] != "bind") {
			continue
		}
		dst, _ := m["Target"].(string)
		old, _ := m["Source"].(string)
		m["Source"] = target(dst, old)
	}
	for _, m := range c.Mounts {
		dst := filepath.Clean(m.Destination)
		if named[dst] || (m.Type != "volume" && m.Type != "bind") {
			continue
		}
		s := target(dst, "") + ":" + m.Destination
		if !m.RW {
			s += ":ro"
		}
		binds = append(binds, s)
	}
	host["Binds"] = binds
	delete(host, "VolumesFrom") // its mounts were just listed one by one
}

// endpoints describes the networks to join, without the addresses the engine
// had given out.
func endpoints(c container, full object, mode string, r renames) object {
	out := object{}
	nets := sub(sub(full, "NetworkSettings"), "Networks")
	for name, v := range nets {
		if builtinNetwork(name) {
			continue
		}
		old, _ := v.(object)
		ep := object{}
		for _, k := range []string{"Links", "DriverOpts", "GwPriority"} {
			if old[k] != nil {
				ep[k] = old[k]
			}
		}
		if old["IPAMConfig"] != nil && !r.copied {
			ep["IPAMConfig"] = old["IPAMConfig"]
		}
		if as, ok := old["Aliases"].([]any); ok {
			ep["Aliases"] = slices.DeleteFunc(slices.Clone(as), func(a any) bool {
				s, _ := a.(string)
				return s == "" || strings.HasPrefix(c.ID, s) || (r.copied && s == c.name())
			})
		}
		out[r.to(r.networks, name)] = ep
	}
	return out
}
