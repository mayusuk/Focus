//go:build !darwin

package process

import "errors"

// System reads processes on macOS only, the one system version 1 runs on
// (FR-033).
type System struct{}

var _ Table = System{}

var errUnsupported = errors.New("process: reading processes needs macOS")

// Process implements Table.
func (System) Process(int) (Process, error) { return Process{}, errUnsupported }

// TTYName implements Table.
func (System) TTYName(uint64) (string, error) { return "", errUnsupported }
