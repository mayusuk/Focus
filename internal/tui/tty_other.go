//go:build !unix

package tui

import (
	"errors"
	"os"
)

// TTYName needs unix device numbers, which this system lacks.
func TTYName(*os.File) (string, error) {
	return "", errors.New("terminal names need a unix system")
}
