package model

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// UpdateCheckInterval is how long a fetched latest version stays current
// before the next serve turn fetches the cask again.
const UpdateCheckInterval = 4 * time.Hour

// ErrNoCaskVersion reports a cask file without a version line.
var ErrNoCaskVersion = errors.New("cask has no version line")

var caskVersionRE = regexp.MustCompile(`(?m)^\s*version\s+"([^"]+)"`)

// UpdateTap is a Homebrew tap repository on GitHub, "<owner>/homebrew-<name>".
type UpdateTap string

// CaskURL is where the tap's sdd cask is read from.
func (t UpdateTap) CaskURL() string {
	return "https://raw.githubusercontent.com/" + string(t) + "/main/Casks/sdd.rb"
}

// BrewName is the tap's Homebrew shorthand, which drops the "homebrew-"
// prefix of the repository name: "networkteam/homebrew-tap" is "networkteam/tap".
func (t UpdateTap) BrewName() string {
	owner, repo, _ := strings.Cut(string(t), "/")
	return owner + "/" + strings.TrimPrefix(repo, "homebrew-")
}

// ParseCaskVersion returns the version a Homebrew cask declares.
func ParseCaskVersion(cask []byte) (string, error) {
	match := caskVersionRE.FindSubmatch(cask)
	if match == nil {
		return "", ErrNoCaskVersion
	}
	version := string(match[1])
	if IsDevVersion(version) {
		return "", fmt.Errorf("cask version %q is not semver", version)
	}
	return version, nil
}

// IsNewerVersion reports whether latest is a release strictly greater than
// running.
func IsNewerVersion(latest, running string) bool {
	if IsDevVersion(latest) || IsDevVersion(running) {
		return false
	}
	return semver.Compare(normalizeSemver(latest), normalizeSemver(running)) > 0
}

// IsCaskroomPath reports whether a resolved executable path lies under
// Homebrew's Caskroom.
func IsCaskroomPath(executable string) bool {
	return strings.Contains(filepath.ToSlash(executable), "/Caskroom/")
}

// UpdateCheckApplies reports whether a running binary checks its tap for a
// newer version: a release build of a known tap, installed as a cask.
func UpdateCheckApplies(running string, tap UpdateTap, executable string) bool {
	return tap != "" && !IsDevVersion(running) && IsCaskroomPath(executable)
}

// UpdateCheckDue reports whether a latest version fetched at checked is stale
// at now. A checked time after now, left by a skewed clock, is stale too.
func UpdateCheckDue(checked, now time.Time) bool {
	return checked.After(now) || now.Sub(checked) >= UpdateCheckInterval
}

// UpdateNotice is the line telling an agent that a newer release is
// available, empty when latest is not newer than running.
func UpdateNotice(latest, running string, tap UpdateTap) string {
	if !IsNewerVersion(latest, running) {
		return ""
	}
	return fmt.Sprintf("sdd %s is available; this is %s. Tell the user. Upgrade: brew upgrade --cask %s/sdd", latest, running, tap.BrewName())
}
