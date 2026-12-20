//go:build !unix

package tui

import (
	"errors"
	"os"
)

// Version 1 runs on macOS (FR-033); other systems are kept buildable.
var errNoLock = errors.New("the single-instance lock needs flock, which this system lacks")

func tryLock(*os.File) (bool, error) { return false, errNoLock }

func unlock(*os.File) error { return nil }
