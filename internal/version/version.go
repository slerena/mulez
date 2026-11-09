// Package version contains the build version injected by the build script.
package version

// Version is set with -ldflags -X mulez/internal/version.Version=...
// during a build. The third component is a monotonically increasing build
// counter, not a SemVer patch level.
var Version = "dev"
