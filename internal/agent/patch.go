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

	return writeAtomic(p.File, p.After, p.mode())
}

// BackupSuffix ends the name of the copy Backup saves beside the settings
// file: settings.json.focus-backup.
const BackupSuffix = ".focus-backup"

// BackupFile is where Backup saves the file.
func (p SettingsPatch) BackupFile() string { return p.File + BackupSuffix }

// Backup saves the file as the patch read it (Before) beside it, in
// BackupFile, through a temporary file and a rename, replacing any earlier
// backup. It returns the backup's path, or "" when there is nothing to save:
// the file did not exist, or the patch changes nothing.
func (p SettingsPatch) Backup() (string, error) {
	if p.Err != nil {
		return "", p.Err
	}
	if p.Before == nil || !p.Changed() {
		return "", nil
	}
	if err := writeAtomic(p.BackupFile(), p.Before, p.mode()); err != nil {
		return "", err
	}
	return p.BackupFile(), nil
}

// mode is the settings file's own permissions, or 0644 for a new file.
func (p SettingsPatch) mode() fs.FileMode {
	if info, err := os.Stat(p.File); err == nil {
		return info.Mode().Perm()
	}
	return 0o644
}

// writeAtomic writes b to file through a temporary file in its directory
// and a rename, so the file is never half written.
func writeAtomic(file string, b []byte, mode fs.FileMode) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(file)+".focus-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(b); err != nil {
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
	return os.Rename(tmp.Name(), file)
}
