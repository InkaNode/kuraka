// Package addons defines the upstream versions tested with Kuraka's addons.
package addons

import (
	"regexp"
	"strconv"
	"strings"
)

var Supported = map[string]string{"stalwart": "1.3", "webui": "2.3", "libredesk": "2.10"}

// WebUIFor is the oldest web interface MAJOR.MINOR a Stalwart MAJOR.MINOR
// needs, from Stalwart's upgrade notes.
var WebUIFor = map[string]string{"1.3": "2.3"}

// WebUINeeded returns the web interface MAJOR.MINOR that must be applied before
// Stalwart moves to tag, or "" when webui already is that or newer. An unknown
// webui (never applied by Kuraka) does not block.
func WebUINeeded(tag, webui string) string {
	sm, sn, ok := majorMinor(tag)
	if !ok || webui == "" {
		return ""
	}
	need, ok := WebUIFor[strconv.FormatUint(sm, 10)+"."+strconv.FormatUint(sn, 10)]
	if !ok {
		return ""
	}
	nm, nn, _ := majorMinor("v" + need + ".0")
	wm, wn, ok := majorMinor(webui)
	if ok && (wm > nm || wm == nm && wn >= nn) {
		return ""
	}
	return need
}

func majorMinor(tag string) (uint64, uint64, bool) {
	parts := tagVersion.FindStringSubmatch(tag)
	if parts == nil {
		return 0, 0, false
	}
	major, err1 := strconv.ParseUint(parts[1], 10, 64)
	minor, err2 := strconv.ParseUint(parts[2], 10, 64)
	return major, minor, err1 == nil && err2 == nil
}

var tagVersion = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// Allows compares major and minor numerically; patches and prereleases do not
// change compatibility. Unknown components have no compatibility restriction.
func Allows(component, tag string) bool {
	supported, ok := Supported[component]
	if !ok {
		return true
	}
	parts := tagVersion.FindStringSubmatch(tag)
	if parts == nil {
		return false
	}
	var numbers [3]uint64
	for i := range numbers {
		n, err := strconv.ParseUint(parts[i+1], 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = n
	}
	major, minor, ok := strings.Cut(supported, ".")
	if !ok {
		return false
	}
	maxMajor, majorErr := strconv.ParseUint(major, 10, 64)
	maxMinor, minorErr := strconv.ParseUint(minor, 10, 64)
	return majorErr == nil && minorErr == nil &&
		(numbers[0] < maxMajor || numbers[0] == maxMajor && numbers[1] <= maxMinor)
}
