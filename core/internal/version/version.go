// Package version holds the build's Semantic Version (vMAJOR.MINOR.PATCH)
// and optional build-time provenance stamped via -ldflags.
package version

import "runtime"

// These variables are overridden at link time via -ldflags. When built without
// provenance flags, GitCommit/BuildTime remain empty so benchmark runners detect
// unverified build provenance explicitly.
var (
	Version     = "v0.10.0"
	GitCommit   = ""
	GitBranch   = ""
	GitDirty    = ""
	BuildTime   = ""
	BuildConfig = ""
)

// BuildInfo describes the compiled binary's embedded provenance.
type BuildInfo struct {
	Version     string `json:"version"`
	GitCommit   string `json:"gitCommit,omitempty"`
	GitBranch   string `json:"gitBranch,omitempty"`
	GitDirty    string `json:"gitDirty,omitempty"`
	BuildTime   string `json:"buildTime,omitempty"`
	BuildConfig string `json:"buildConfig,omitempty"`
	GoVersion   string `json:"goVersion"`
}

// Info returns the embedded build provenance for this binary.
func Info() BuildInfo {
	return BuildInfo{
		Version:     Version,
		GitCommit:   GitCommit,
		GitBranch:   GitBranch,
		GitDirty:    GitDirty,
		BuildTime:   BuildTime,
		BuildConfig: BuildConfig,
		GoVersion:   runtime.Version(),
	}
}
