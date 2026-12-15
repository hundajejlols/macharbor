package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// LatestReleaseURL is the GitHub API endpoint for the latest stable release.
const LatestReleaseURL = "https://api.github.com/repos/hundajejlols/macharbor/releases/latest"

// ReleasePagePrefix is the only prefix accepted for a release page link.
const ReleasePagePrefix = "https://github.com/hundajejlols/macharbor/releases/"

const (
	smallTimeout = 15 * time.Second // API answers, checksums, signatures
	maxResponse  = 1 << 20
	maxNotes     = 20000
)

// Release is a published MacHarbor release. Notes come from GitHub unsigned:
// treat them as untrusted text.
type Release struct {
	Tag   string // vX.Y.Z
	Notes string
	URL   string // release page, or "" when GitHub named an unexpected one
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Body       string `json:"body"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// FetchLatest asks GitHub for the latest stable release. An empty endpoint
// means LatestReleaseURL, a nil client one with a 15 s timeout; current is the
// running version, sent in the User-Agent. The endpoint never returns drafts
// or pre-releases, so a draft, a pre-release, or a missing or non-vX.Y.Z tag
// means a bad answer and is an error.
func FetchLatest(ctx context.Context, client *http.Client, endpoint, current string) (Release, error) {
	if endpoint == "" {
		endpoint = LatestReleaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: smallTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MacHarbor/"+current)
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&rel); err != nil {
		return Release{}, fmt.Errorf("reading the release: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		return Release{}, fmt.Errorf("the latest release %q is a draft or a pre-release", rel.TagName)
	}
	if !isStableTag(rel.TagName) {
		return Release{}, fmt.Errorf("the latest release has no stable version tag (%q)", rel.TagName)
	}
	out := Release{Tag: rel.TagName, Notes: truncateNotes(rel.Body)}
	if strings.HasPrefix(rel.HTMLURL, ReleasePagePrefix) {
		out.URL = rel.HTMLURL
	}
	return out, nil
}

// isStableTag reports whether tag is exactly vX.Y.Z.
func isStableTag(tag string) bool {
	v, ok := parseVersion(tag)
	return ok && len(v.pre) == 0
}

// truncateNotes cuts notes longer than maxNotes bytes at a UTF-8 boundary
// and marks the cut.
func truncateNotes(s string) string {
	if len(s) <= maxNotes {
		return s
	}
	cut := maxNotes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…"
}
