//go:build !darwin

package main

import (
	"errors"
	"os"
)

// Focus targets macOS; the spike's terminal helpers are macOS only.
var errNotDarwin = errors.New("terminal helpers are only written for macOS")

func makeRaw(f *os.File) (func() error, error) { return nil, errNotDarwin }

func ttyName(f *os.File) (string, error) { return "", errNotDarwin }

func openPTY() (master, slave *os.File, err error) { return nil, nil, errNotDarwin }

func setWinsize(f *os.File, rows, cols uint16) error { return errNotDarwin }

func flushPTY(master *os.File) error { return errNotDarwin }
