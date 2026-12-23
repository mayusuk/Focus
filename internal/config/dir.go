// Package config loads what the developer edits: config.toml, keymap.toml and
// the workflow files, and resolves the data directory they live in (plan.md,
// Configuration and Data and state). It only reads; nothing here writes to
// the data directory or inside a repository.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Host is where sessions run: this machine in version 1 (FR-034). Later
// SessionHosts for other machines and cloud agents name their own.
const Host = "this Mac"

// HomeEnv names the variable that replaces the data directory, for tests and
// for trying Focus without touching real state (plan decision 7).
const HomeEnv = "FOCUS_HOME"

// Dir returns the data directory: $FOCUS_HOME when it is set, otherwise
// ~/Library/Application Support/Focus on macOS and $XDG_CONFIG_HOME/focus
// (~/.config/focus) on Linux. It does not create the directory.
func Dir() (string, error) {
	if home := os.Getenv(HomeEnv); home != "" {
		p, err := expandHome(home)
		if err != nil {
			return "", err
		}
		return filepath.Abs(p)
	}
	return defaultDir()
}

// defaultDir is the data directory when $FOCUS_HOME is unset.
func defaultDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	name := "focus"
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		name = "Focus"
	}
	return filepath.Join(base, name), nil
}

// Paths gives the locations of the files and folders in a data directory.
type Paths struct {
	Dir string
}

// DefaultPaths returns the Paths of the data directory Dir resolves.
func DefaultPaths() (Paths, error) {
	dir, err := Dir()
	return Paths{Dir: dir}, err
}

// Config is the path of config.toml.
func (p Paths) Config() string { return filepath.Join(p.Dir, "config.toml") }

// Keymap is the path of keymap.toml.
func (p Paths) Keymap() string { return filepath.Join(p.Dir, "keymap.toml") }

// Workflows is the folder that holds the workflow files.
func (p Paths) Workflows() string { return filepath.Join(p.Dir, "workflows") }

// Workflow is the path of the workflow file with the given name.
func (p Paths) Workflow(name string) string { return filepath.Join(p.Workflows(), name+".md") }

// DB is the path of the SQLite database.
func (p Paths) DB() string { return filepath.Join(p.Dir, "focus.db") }

// Worktrees is the folder that holds one git worktree per session.
func (p Paths) Worktrees() string { return filepath.Join(p.Dir, "worktrees") }

// Lock is the path of the lock file that keeps a second Focus from
// opening (FR-033). It holds the running Focus's pid.
func (p Paths) Lock() string { return filepath.Join(p.Dir, "focus.lock") }

// Log is the path of Focus's log file.
func (p Paths) Log() string { return filepath.Join(p.Dir, "focus.log") }

// NotifyLog is the path of the log that notification clicks write to.
func (p Paths) NotifyLog() string { return filepath.Join(p.Dir, "notify.log") }

// NotifyGroup is the group Focus's notifications are posted in, so that a
// newer one replaces the last: "focus", or a name of its own for any data
// directory but the default, so that tests and real use never replace each
// other's. It goes by the directory and not by whether $FOCUS_HOME is set,
// since a notification's click opens Focus with it set to the default.
func (p Paths) NotifyGroup() string {
	if def, err := defaultDir(); err == nil && filepath.Clean(p.Dir) == def {
		return "focus"
	}
	sum := sha256.Sum256([]byte(filepath.Clean(p.Dir)))
	return "focus-" + hex.EncodeToString(sum[:6])
}

// expandHome replaces a leading ~ or ~/ with the user's home directory.
// "~user" forms are left alone; they are rare and need a user lookup.
func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if home == "" {
		return "", errors.New("the home directory is not known")
	}
	return filepath.Join(home, p[1:]), nil
}
