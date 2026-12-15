package main

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// version can be set by a release build: -ldflags "-X main.version=0.1.1". Left empty, the
// release comes from the module version Go records for `go install ...@v0.1.1`, so the git
// tag is the one place a release number is written.
var version string

// releaseVersion is the release number without its "v", or "dev" for a build from source.
func releaseVersion() string {
	if version != "" {
		return strings.TrimPrefix(version, "v")
	}
	if bi, ok := debug.ReadBuildInfo(); ok && isRelease(bi.Main.Version) {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return "dev"
}

var (
	semverRe = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	pseudoRe = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)
)

// isRelease reports whether a module version Go recorded is a release tag. From Go 1.24, `go
// build` in a git checkout records a pseudo-version (v0.0.0-20261215104000-385bccc5c1a2, with
// +dirty for uncommitted changes) instead of "(devel)"; that is a source build, not a release.
func isRelease(v string) bool {
	return semverRe.MatchString(v) && !pseudoRe.MatchString(v)
}

// buildRevision is the short commit a source build came from, with "+dirty" for uncommitted
// changes; "" when Go recorded none (as for `go install ...@version`).
func buildRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, dirty := "", ""
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) >= 7 {
				rev = s.Value[:7]
			}
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+dirty"
			}
		}
	}
	if rev == "" {
		return ""
	}
	return rev + dirty
}

// versionLine is what `sleuth version` prints: "sleuth 0.1.1", or "sleuth dev (a1b2c3d)".
func versionLine() string {
	line := "sleuth " + releaseVersion()
	if rev := buildRevision(); rev != "" {
		line += " (" + rev + ")"
	}
	return line
}

// toolVersion identifies this build in a snapshot's provenance: the commit when known, since
// two dev builds share a release number, else the release.
func toolVersion() string {
	if rev := buildRevision(); rev != "" {
		return "sleuth " + rev
	}
	return "sleuth " + releaseVersion()
}
