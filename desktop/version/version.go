package version

import "strings"

// Version metadata defaults to the repository baseline release and can be
// overridden at build time via -ldflags.
var (
	Version   = "0.2.0" // x-release-please-version
	Commit    = "unknown"
	BuildTime = "unknown"
)

// Display formats Version with a leading "v" prefix.
func Display() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		return "v0.0.0-dev"
	}
	return "v" + strings.TrimPrefix(v, "v")
}
