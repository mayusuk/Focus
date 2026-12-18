//go:build !darwin

package main

import (
	"errors"
	"os"
)

// Focus targets macOS; the spike's pty helper is macOS only.
var errNoPTY = errors.New("pty helper is only written for macOS")

func openPTY() (master, slave *os.File, err error) { return nil, nil, errNoPTY }

func setWinsize(f *os.File, rows, cols uint16) error { return errNoPTY }
