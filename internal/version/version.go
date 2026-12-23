// Package version reports the version of the running roost build.
package version

import "github.com/egoist/mygo"

// Fallback is the source-tree version used by builds that carry no packaged
// version, such as `go build` during development. Keep it in step with
// mygo.json: `mygo build` links that version into the binary and takes
// precedence here.
const Fallback = "0.3.1"

// Current returns the packaged version when the build provides one, else the
// source fallback. The app menu, the settings header and the About page all
// read this so they never disagree with `roost --version`.
func Current() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return Fallback
}
