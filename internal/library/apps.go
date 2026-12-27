// Package library installs apps from a small list that is part of MacHarbor.
// Each entry was tested on a Mac: a description and one Compose file.
package library

import (
	"bytes"
	"embed"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"text/template"
)

//go:embed compose/*.yaml
var composeFiles embed.FS

// App is an entry of the list.
type App struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	What     string   `json:"what"`             // one sentence
	Folder   string   `json:"folder,omitempty"` // question for a folder of the Mac that the app reads
	First    string   `json:"first"`            // what to do right after the install
	Steps    []string `json:"steps"`
	Size     int64    `json:"size"` // of the download, in bytes

	image    string // pinned to the version that was tested
	port     int    // the usual one, on the Mac
	internal string // the port in the container
}

func size(arm64, amd64 int64) int64 {
	if runtime.GOARCH == "amd64" {
		return amd64
	}
	return arm64
}

const firstVisitor = "Create your account now. The first visitor becomes the administrator."

var apps = []App{
	{
		ID: "jellyfin", Name: "Jellyfin", Category: "Films and music",
		What: "Watch your own films on the TV and phone.", Folder: "Folder with your films",
		First: firstVisitor,
		Steps: []string{
			"Choose your language and create your account.",
			"Click Add Media Library, choose Movies and add the folder /films.",
			"Install the Jellyfin app on your TV or phone and give it the address above.",
		},
		Size: size(420e6, 751e6), image: "jellyfin/jellyfin:12.4", port: 8096, internal: "8096",
	},
	{
		ID: "uptime-kuma", Name: "Uptime Kuma", Category: "Home network",
		What:  "Tells you when a website or device stops answering.",
		First: firstVisitor,
		Steps: []string{
			"Choose SQLite as the database. It needs no other setup.",
			"Create your account.",
			"Add the first thing to watch, for example your router.",
		},
		Size: size(183e6, 186e6), image: "louislam/uptime-kuma:2.5.13-slim", port: 3001, internal: "3001",
	},
	{
		ID: "freshrss", Name: "FreshRSS", Category: "Reading",
		What:  "Collects new articles from the sites you follow.",
		First: firstVisitor,
		Steps: []string{
			"Choose your language, then keep SQLite as the database.",
			"Create your account and log in.",
			"Add the address of a site you like to read.",
		},
		Size: size(88e6, 88e6), image: "freshrss/freshrss:1.31.1", port: 8080, internal: "80",
	},
}

// Apps returns the list.
func Apps() []App { return slices.Clone(apps) }

func find(id string) (App, bool) {
	i := slices.IndexFunc(apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, false
	}
	return apps[i], true
}

// repository is the image without its version.
func repository(image string) string {
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return strings.TrimPrefix(image, "docker.io/")
}

// quoted is s as a value of a Compose file: YAML reads JSON strings, and
// Compose replaces variables unless the dollar is doubled.
func quoted(s string) (string, error) {
	raw, err := json.Marshal(s)
	return strings.ReplaceAll(string(raw), "$", "$$"), err
}

func (a App) compose(port int, folder, tz, install string) ([]byte, error) {
	t, err := template.ParseFS(composeFiles, "compose/"+a.ID+".yaml")
	if err != nil {
		return nil, err
	}
	v := struct {
		Image, Folder, TZ, Install string
		Port                       int
	}{Port: port}
	for _, q := range []struct {
		to   *string
		from string
	}{{&v.Image, a.image}, {&v.Folder, folder}, {&v.TZ, tz}, {&v.Install, install}} {
		if *q.to, err = quoted(q.from); err != nil {
			return nil, err
		}
	}
	var b bytes.Buffer
	err = t.Execute(&b, v)
	return b.Bytes(), err
}
