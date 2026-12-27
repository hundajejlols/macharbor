// Package library installs apps from a small list that is part of MacHarbor.
// Each entry was tested on a Mac: a description and one Compose file.
package library

import (
	"bytes"
	"crypto/rand"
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
	Icon     string   `json:"icon"` // file in web/public/apps
	Category string   `json:"category"`
	What     string   `json:"what"`             // one sentence
	Folder   string   `json:"folder,omitempty"` // question for a folder of the Mac that the app reads
	License  *License `json:"license,omitempty"`
	First    string   `json:"first"` // what to do right after the install
	Steps    []string `json:"steps"`
	Notice   string   `json:"notice,omitempty"`
	Login    bool     `json:"login,omitempty"` // MacHarbor makes the password of the administrator
	Game     bool     `json:"game,omitempty"`  // players connect to it, there is no page to open
	Parts    []Part   `json:"parts"`           // the last one is the app itself

	port     int    // the usual one, on the Mac
	internal string // the port in the container
	password string // name of the variable that holds it
}

// Part is one container of an app.
type Part struct {
	Name string `json:"name"`
	Size int64  `json:"size"` // of the download, in bytes

	image string // pinned to the version that was tested
}

// License is what the user must accept himself.
type License struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (a App) image() string { return a.Parts[len(a.Parts)-1].image }

func (a App) size() (n int64) {
	for _, p := range a.Parts {
		n += p.Size
	}
	return n
}

func part(name, image string, arm64, amd64 int64) Part {
	if runtime.GOARCH == "amd64" {
		return Part{Name: name, Size: amd64, image: image}
	}
	return Part{Name: name, Size: arm64, image: image}
}

const (
	firstVisitor = "Create your account now. The first visitor becomes the administrator."
	firstLogin   = "Log in with the password that MacHarbor made for you, then change it."
)

var apps = []App{
	{
		ID: "jellyfin", Name: "Jellyfin", Icon: "jellyfin.svg", Category: "Films and music",
		What: "Watch your own films on the TV and phone.", Folder: "Folder with your films",
		First: firstVisitor,
		Steps: []string{
			"Choose your language and create your account.",
			"Click Add Media Library, choose Movies and add the folder /films.",
			"Install the Jellyfin app on your TV or phone and give it the address shown here.",
		},
		Parts: []Part{part("Jellyfin", "jellyfin/jellyfin:12.4", 420e6, 751e6)}, port: 8096, internal: "8096",
	},
	{
		ID: "navidrome", Name: "Navidrome", Icon: "navidrome.png", Category: "Films and music",
		What: "Listen to your own music from any device.", Folder: "Folder with your music",
		First: firstVisitor,
		Steps: []string{
			"Create your account. Your music appears by itself after a while.",
			"On a phone, install an app that works with Subsonic servers and give it the address shown here.",
		},
		Parts: []Part{part("Navidrome", "navidrome/navidrome:0.66.0", 94e6, 96e6)}, port: 4533, internal: "4533",
	},
	{
		ID: "audiobookshelf", Name: "Audiobookshelf", Icon: "audiobookshelf.png", Category: "Films and music",
		What: "Audiobooks and podcasts that remember where you stopped.", Folder: "Folder with your audiobooks",
		First: firstVisitor,
		Steps: []string{
			"Create your account and log in.",
			"Add a library for books with the folder /audiobooks.",
			"For podcasts, add a second library with the folder /podcasts.",
		},
		Parts: []Part{part("Audiobookshelf", "ghcr.io/advplyr/audiobookshelf:3.0.1", 150e6, 152e6)}, port: 13378, internal: "80",
	},
	{
		ID: "immich", Name: "Immich", Icon: "immich.svg", Category: "Photos and files",
		What:  "Saves the photos from your phone and helps you find them.",
		First: firstVisitor,
		Steps: []string{
			"Install the Immich app on your phone and give it the address shown here.",
			"Turn on backup in the app and choose the albums.",
		},
		Parts: []Part{
			part("Database", "ghcr.io/immich-app/postgres:19-vectorchord1.5.0", 169e6, 172e6),
			part("Cache", "valkey/valkey:9.2.2-alpine", 23e6, 22e6),
			part("Photo search (faces and objects)", "ghcr.io/immich-app/immich-machine-learning:v4.0.1", 239e6, 266e6),
			part("Immich", "ghcr.io/immich-app/immich-server:v4.0.1", 413e6, 724e6),
		},
		port: 2283, internal: "2283",
	},
	{
		ID: "nextcloud", Name: "Nextcloud", Icon: "nextcloud.svg", Category: "Photos and files",
		What:  "Your own online folder, with calendar and contacts.",
		First: firstLogin,
		Steps: []string{
			"To change the password, click your picture, then Personal settings, then Security.",
			"For the calendar and contacts, click your picture, then Apps, and add them.",
			"Install the Nextcloud app on your computer or phone and give it the address shown here.",
		},
		Parts: []Part{
			part("Database", "mariadb:12.3.4", 104e6, 106e6),
			part("Nextcloud", "nextcloud:35.0.4-apache", 508e6, 517e6),
		},
		port: 8081, internal: "80", Login: true, password: "NEXTCLOUD_ADMIN_PASSWORD",
	},
	{
		ID: "paperless", Name: "Paperless-ngx", Icon: "paperless.svg", Category: "Photos and files",
		What:  "Keeps your scanned letters, searchable by any word.",
		First: firstLogin,
		Steps: []string{
			"To change the password, click your name, then My Profile.",
			"Drop a scan or a PDF on the page. After a moment you can search its text.",
			"It expects letters in English. German, French, Italian and Spanish can be chosen under Configuration.",
		},
		Parts: []Part{
			part("Cache", "valkey/valkey:9.2.2-alpine", 23e6, 22e6),
			part("Paperless-ngx", "ghcr.io/paperless-ngx/paperless-ngx:3.6.3", 919e6, 964e6),
		},
		port: 8000, internal: "8000", Login: true, password: "PAPERLESS_ADMIN_PASSWORD",
	},
	{
		ID: "uptime-kuma", Name: "Uptime Kuma", Icon: "uptime-kuma.svg", Category: "Home network",
		What:  "Tells you when a website or device stops answering.",
		First: firstVisitor,
		Steps: []string{
			"Choose SQLite as the database. It needs no other setup.",
			"Create your account.",
			"Add the first thing to watch, for example your router.",
		},
		Parts: []Part{part("Uptime Kuma", "louislam/uptime-kuma:2.5.13-slim", 183e6, 186e6)}, port: 3001, internal: "3001",
	},
	{
		ID: "freshrss", Name: "FreshRSS", Icon: "freshrss.svg", Category: "Reading and games",
		What:  "Collects new articles from the sites you follow.",
		First: firstVisitor,
		Steps: []string{
			"Choose your language, then keep SQLite as the database.",
			"Create your account and log in.",
			"Add the address of a site you like to read.",
		},
		Parts: []Part{part("FreshRSS", "freshrss/freshrss:1.31.1", 88e6, 88e6)}, port: 8080, internal: "80",
	},
	{
		ID: "minecraft", Name: "Game server for Minecraft", Icon: "minecraft.svg", Category: "Reading and games",
		What:    "A world you and your friends play in together.",
		License: &License{Name: "Minecraft license (EULA)", URL: "https://www.minecraft.net/eula"},
		First:   "Players need the Java Edition of Minecraft in its newest version.",
		Steps: []string{
			"In the game, choose Multiplayer, then Add Server.",
			"Paste the address and join.",
		},
		Notice: "Not an official Minecraft product. Not approved by or associated with Mojang or Microsoft.",
		Parts:  []Part{part("Game server", "itzg/minecraft-server:2026.12.1-java25", 363e6, 367e6)},
		port:   25565, internal: "25565", Game: true,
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

// newPassword is easy to read and to type: four groups of four characters.
func newPassword() string {
	t := strings.ToLower(rand.Text()) // a-z and 2-7
	return t[:4] + "-" + t[4:8] + "-" + t[8:12] + "-" + t[12:16]
}

func (a App) compose(port int, folder, tz, install string) ([]byte, error) {
	t, err := template.ParseFS(composeFiles, "compose/"+a.ID+".yaml")
	if err != nil {
		return nil, err
	}
	v := struct {
		Folder, TZ, Install string
		Password, Secret    string // for the user; between the parts
		Images              []string
		Port                int
	}{Port: port, Images: make([]string, len(a.Parts))}
	type value struct {
		to   *string
		from string
	}
	values := []value{{&v.Folder, folder}, {&v.TZ, tz}, {&v.Install, install}, {&v.Password, newPassword()}, {&v.Secret, rand.Text()}}
	for i, p := range a.Parts {
		values = append(values, value{&v.Images[i], p.image})
	}
	for _, q := range values {
		if *q.to, err = quoted(q.from); err != nil {
			return nil, err
		}
	}
	var b bytes.Buffer
	err = t.Execute(&b, v)
	return b.Bytes(), err
}
