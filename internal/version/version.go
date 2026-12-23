// Package version reports and compares the version of a roost build.
//
// A release build carries the version `mygo build -version` linked into it,
// which the release workflow takes from its input or from the pushed tag.
// Development builds carry the source-tree version in fallback.Version, which
// mirrors mygo.json. Both are reported the same way everywhere: the app menu,
// the settings header, the About page, the update logic and `roost --version`
// read this package, so they never disagree.
package version

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/version/fallback"
)

// Repo is the public GitHub repository releases are published from.
const Repo = "vst93/roost"

// Fallback is the source-tree version used by builds that carry no packaged
// version, such as `go build` during development. Keep it in step with
// mygo.json: it lives in internal/version/fallback so roostd can share it
// without importing mygo. `mygo build` links mygo.json's version into the
// binary and takes precedence here.
const Fallback = fallback.Version

// Current returns the packaged version when the build provides one, else the
// source fallback. The app menu, the settings header and the About page all
// read this so they never disagree with `roost --version`.
func Current() string {
	if v := mygo.App.Version(); v != "" {
		return Normalize(v)
	}
	return Fallback
}

// Normalize removes surrounding spaces and a leading "v", so tags such as
// v0.3.12 and manifest versions such as 0.3.12 compare and display alike.
func Normalize(v string) string {
	v = strings.TrimSpace(v)
	return strings.TrimPrefix(v, "v")
}

// IsPrerelease reports whether v is a pre-release version: one with a
// hyphenated suffix such as -preview.1, -beta.2 or -rc.1. Build metadata
// after "+" is ignored.
func IsPrerelease(v string) bool {
	v = Normalize(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	_, pre, ok := strings.Cut(v, "-")
	return ok && strings.TrimSpace(pre) != ""
}

// Channel returns "preview" for a pre-release version and "stable" otherwise.
func Channel(v string) string {
	if IsPrerelease(v) {
		return "preview"
	}
	return "stable"
}

// Tag returns the GitHub tag of v with the repository's "v" prefix.
func Tag(v string) string {
	return "v" + Normalize(v)
}

// Compare orders two versions as mygo's updater does: numbers numerically,
// a pre-release before its release, ignoring a leading "v" and "+..." build
// metadata. It returns -1, 0, or 1 when a is older than, the same as, or
// newer than b.
func Compare(a, b string) int {
	return mygo.CompareUpdateVersions(Normalize(a), Normalize(b))
}
