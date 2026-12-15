package update

import (
	"regexp"
	"strconv"
	"strings"
)

// describeSuffix matches what `git describe --dirty` appends to a tag for a
// local build: v0.1.3-4-g1fa1505, v0.1.3-4-g1fa1505-dirty or v0.1.3-dirty.
// Such builds are not releases and are never offered updates.
var describeSuffix = regexp.MustCompile(`(-[0-9]+-g[0-9a-f]+(-dirty)?|-dirty)$`)

// isReleaseVersion reports whether v names a release (vX.Y.Z or
// vX.Y.Z-pre), not "dev" or a git describe build.
func isReleaseVersion(v string) bool {
	if describeSuffix.MatchString(v) {
		return false
	}
	_, ok := parseVersion(v)
	return ok
}

type version struct {
	core [3]int
	pre  []string // pre-release identifiers; empty for a release
}

// parseVersion parses "vMAJOR.MINOR.PATCH" with an optional "-pre-release"
// (no build metadata), following SemVer 2.0: numeric parts have no leading
// zeros.
func parseVersion(s string) (version, bool) {
	var v version
	rest, ok := strings.CutPrefix(s, "v")
	if !ok {
		return v, false
	}
	core, pre, hasPre := strings.Cut(rest, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, ok := numericID(p)
		if !ok {
			return v, false
		}
		v.core[i] = n
	}
	if hasPre {
		if pre == "" {
			return v, false
		}
		for _, id := range strings.Split(pre, ".") {
			if !validPreID(id) {
				return v, false
			}
			v.pre = append(v.pre, id)
		}
	}
	return v, true
}

func numericID(s string) (int, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func validPreID(s string) bool {
	if s == "" {
		return false
	}
	digits := true
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
			digits = false
		default:
			return false
		}
	}
	return !digits || s == "0" || s[0] != '0'
}

// compare returns -1, 0 or 1 under SemVer 2.0 precedence.
func compare(a, b version) int {
	for i := range a.core {
		if a.core[i] != b.core[i] {
			if a.core[i] < b.core[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := comparePreID(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

func comparePreID(a, b string) int {
	na, aNum := numericID(a)
	nb, bNum := numericID(b)
	switch {
	case aNum && bNum:
		switch {
		case na < nb:
			return -1
		case na > nb:
			return 1
		}
		return 0
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

// Newer reports whether latest is a stable release (vX.Y.Z) newer than the
// running version current. It is false for "dev", for git describe builds,
// for anything unparsable and for equal versions.
func Newer(current, latest string) bool {
	if !isReleaseVersion(current) {
		return false
	}
	cur, _ := parseVersion(current)
	lat, ok := parseVersion(latest)
	if !ok || len(lat.pre) != 0 {
		return false
	}
	return compare(cur, lat) < 0
}
