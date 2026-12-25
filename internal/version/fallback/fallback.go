// Package fallback holds the source-tree version of roost in one place.
//
// It is the version a build carries when no release version was injected:
// `go build` during development, and the default of the headless `roostd`
// binary before scripts/package-server.sh links the real one. Keep it equal
// to the "version" field of mygo.json; internal/version's tests fail when
// they drift apart, because the app, the installer and the release tag must
// all report the same version.
//
// The package deliberately imports nothing, so cmd/roostd can use it without
// pulling mygo into the headless server.
package fallback

// Version is the last released roost version without its leading "v".
const Version = "0.3.17"
