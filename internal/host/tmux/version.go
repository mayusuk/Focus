package tmux

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Version is a tmux release, such as 3.5a.
type Version struct {
	Major, Minor int
	Patch        string // the letter after the number, as in 3.5a; often empty
}

// MinVersion is the oldest tmux Focus supports. The client-focus-* hooks and
// #{pane_dead_signal} need 3.3 (spikes/FINDINGS.md).
var MinVersion = Version{Major: 3, Minor: 3}

func (v Version) String() string { return fmt.Sprintf("%d.%d%s", v.Major, v.Minor, v.Patch) }

// AtLeast reports whether v is o or newer. Patch letters are ignored.
func (v Version) AtLeast(o Version) bool {
	if v.Major != o.Major {
		return v.Major > o.Major
	}
	return v.Minor >= o.Minor
}

// Supported reports whether Focus can run on v.
func (v Version) Supported() bool { return v.AtLeast(MinVersion) }

var versionPattern = regexp.MustCompile(`^tmux (?:next-)?(\d+)\.(\d+)([a-z]?)$`)

// ParseVersion reads the output of tmux -V: "tmux 3.5a", or "tmux next-3.6"
// for a build from the development branch.
func ParseVersion(out string) (Version, error) {
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(out))
	if m == nil {
		return Version{}, fmt.Errorf("can't read the tmux version from %q", strings.TrimSpace(out))
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return Version{}, err
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return Version{}, err
	}
	return Version{Major: major, Minor: minor, Patch: m[3]}, nil
}

// InstalledVersion runs tmux -V with the tmux on PATH. focus doctor checks
// the result with Supported.
func InstalledVersion() (Version, error) {
	out, err := exec.Command("tmux", "-V").Output()
	if err != nil {
		return Version{}, fmt.Errorf("tmux -V: %w", err)
	}
	return ParseVersion(string(out))
}
