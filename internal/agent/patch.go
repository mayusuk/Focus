package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// SettingsPatch is a change to an agent's settings file, worked out but not
// yet written, so the developer sees the exact change before Focus makes it
// (plan.md K12, R7).
type SettingsPatch struct {
	// File is the settings file the patch changes.
	File string
	// Before is the file as it was read, nil when it does not exist.
	Before []byte
	// After is the file as the patch would leave it. It equals Before when
	// there is nothing to change.
	After []byte
	// Summary says in plain words what the patch changes.
	Summary string
	// Err is why no patch could be worked out, such as a settings file that
	// is not valid JSON. Focus never writes over a file it could not read.
	Err error
}

// Changed reports whether writing the patch would change the file.
func (p SettingsPatch) Changed() bool {
	return p.Err == nil && !bytes.Equal(p.Before, p.After)
}

// ErrSettingsChanged means the settings file changed after the patch was
// worked out, so writing it would lose the newer edit.
var ErrSettingsChanged = errors.New("the settings file changed since Focus read it; work out the change again")

// Write applies the patch: it writes After to File, through a temporary file
// and a rename, so the file is never half written. It refuses when the file
// no longer matches Before. A patch with no change writes nothing.
func (p SettingsPatch) Write() error {
	if p.Err != nil {
		return p.Err
	}
	if !p.Changed() {
		return nil
	}
	now, err := os.ReadFile(p.File)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if p.Before != nil {
			return fmt.Errorf("%s: %w", p.File, ErrSettingsChanged)
		}
	case err != nil:
		return err
	case p.Before == nil || !bytes.Equal(now, p.Before):
		return fmt.Errorf("%s: %w", p.File, ErrSettingsChanged)
	}

	mode := fs.FileMode(0o644)
	if info, err := os.Stat(p.File); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(p.File)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(p.File)+".focus-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(p.After); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p.File)
}
