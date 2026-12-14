// Package version holds the build's Semantic Version (vMAJOR.MINOR.PATCH).
// The value is read from the root VERSION file and injected via -ldflags.
package version

// Version is the active build version. Override at link time with:
// -ldflags "-X dedub/core/internal/version.Version=vX.Y.Z"
var Version = "v0.10.0"
