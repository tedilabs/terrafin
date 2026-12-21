package daemon

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Build describes the executable independently of the wire protocol.
type Build struct {
	Version    string
	CommitTime int64
}

func (b Build) OlderThan(current Build) bool {
	if b.Version == current.Version || current.Version == "" {
		return false
	}
	if b.Version == "" {
		// The original protocol 2 daemon sent an empty Hello response.
		return true
	}
	// Git hashes have no ordering. Only compare development builds with
	// known source dates, never the time somebody copied the executable.
	if strings.HasPrefix(b.Version, "dev-") && strings.HasPrefix(current.Version, "dev-") {
		return b.CommitTime > 0 && b.CommitTime < current.CommitTime
	}
	old := "v" + strings.TrimPrefix(b.Version, "v")
	next := "v" + strings.TrimPrefix(current.Version, "v")
	return semver.IsValid(old) && semver.IsValid(next) && semver.Compare(old, next) < 0
}
