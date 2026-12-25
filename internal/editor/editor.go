// Package editor opens a file in the developer's editor: config.toml, and a
// file of a session's worktree at a line, read-only while the session is
// Working (plan.md, Technical context, Editor; US7, FR-024).
package editor

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// defaults are the editors used when neither the config nor $EDITOR names
// one, the first that is installed: Neovim, or the ones macOS comes with.
var defaults = []string{"nvim", "vim", "vi"}

// Default is the first of defaults on PATH, and Neovim when none is, so that
// the error names it.
func Default() string {
	for _, name := range defaults {
		if _, err := exec.LookPath(name); err == nil {
			return name
		}
	}
	return defaults[0]
}

// Resolve picks the editor command: the config's editor, then $EDITOR, then
// Default. getenv reads the environment; os.Getenv when nil.
func Resolve(configured string, getenv func(string) string) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if e := getenv("EDITOR"); strings.TrimSpace(e) != "" {
		return e
	}
	return Default()
}

// Editor is an editor command, such as "nvim" or "code --wait". The command
// is split at spaces, with no shell quoting, as most tools that read
// $EDITOR do.
type Editor struct {
	Command string
}

// New returns the Editor for command; an empty command is Default.
func New(command string) Editor { return Editor{Command: command} }

// traits are what Focus knows of one editor's command line.
type traits struct {
	// at is the arguments that open file at line, the file's last.
	at func(file string, line int) []string
	// readOnly is the flag that opens a file read-only; empty when the
	// editor has none that Focus knows of.
	readOnly string
	// wait is the flags that make the command wait until the file is
	// closed. Focus adds the first when the developer's command has none of
	// them: without it the command returns at once, and Focus would come
	// back before the edit.
	wait []string
	// noWait is the flags that stop a command from waiting, which Focus
	// leaves out.
	noWait []string
	// endFlags is set when "--" ends the editor's flags.
	endFlags bool
}

// plusLine is "+12 file".
func plusLine(file string, line int) []string { return []string{"+" + strconv.Itoa(line), file} }

// colonLine is "file:12".
func colonLine(file string, line int) []string { return []string{file + ":" + strconv.Itoa(line)} }

// gotoLine is "--goto file:12".
func gotoLine(file string, line int) []string {
	return append([]string{"--goto"}, colonLine(file, line)...)
}

var (
	vimTraits  = traits{at: plusLine, readOnly: "-R", endFlags: true}
	codeTraits = traits{at: gotoLine, wait: []string{"--wait", "-w"}}
	guiTraits  = traits{at: colonLine, wait: []string{"--wait", "-w"}}
)

// known is every editor Focus knows, by its command's name (Phase 4's plan
// decision 2). Any other gets the file alone.
var known = map[string]traits{
	"vi":          vimTraits,
	"vim":         vimTraits,
	"nvim":        vimTraits,
	"nano":        {at: plusLine, readOnly: "-v"},
	"kak":         {at: plusLine, readOnly: "-ro"},
	"emacs":       {at: plusLine},
	"emacsclient": {at: plusLine, noWait: []string{"-n", "--no-wait"}},
	"micro":       {at: plusLine},
	"hx":          {at: plusLine},
	"code":        codeTraits,
	"cursor":      codeTraits,
	"zed":         guiTraits,
	"subl":        guiTraits,
}

// words is the developer's command split into its words, and what Focus
// knows of its editor, the zero traits when nothing.
func (e Editor) words() ([]string, traits) {
	argv := strings.Fields(e.Command)
	if len(argv) == 0 {
		argv = []string{Default()}
	}
	return argv, known[filepath.Base(argv[0])]
}

// Argv is the command line that opens file: the developer's own words, then
// the editor's flags for waiting, for read-only and for the line, each where
// Focus knows them, and the file. A line below 1 is no line. An editor Focus
// doesn't know gets the file alone. Pass file as an absolute path: only some
// editors have a "--" to keep a name that starts with "-" from being taken
// for a flag. An editor with no known read-only flag opens the file writable
// even when readOnly is set; Launch gives it a copy instead.
func (e Editor) Argv(file string, line int, readOnly bool) []string {
	argv, t := e.words()
	argv = slices.DeleteFunc(argv, func(w string) bool { return slices.Contains(t.noWait, w) })
	waits := slices.ContainsFunc(argv, func(w string) bool { return slices.Contains(t.wait, w) })
	if len(t.wait) > 0 && !waits {
		argv = append(argv, t.wait[0])
	}
	if readOnly && t.readOnly != "" {
		argv = append(argv, t.readOnly)
	}
	where := []string{file}
	if t.at != nil && line > 0 {
		where = t.at(file, line)
	}
	last := len(where) - 1
	argv = append(argv, where[:last]...)
	if t.endFlags {
		argv = append(argv, "--")
	}
	return append(argv, where[last])
}

// Cmd is the editor's process for file, not yet started. It implements
// Bubble Tea's ExecCommand, so the TUI runs it with tea.Exec, suspended
// while the editor has the terminal.
func (e Editor) Cmd(file string, line int, readOnly bool) *exec.Cmd {
	argv := e.Argv(file, line, readOnly)
	return exec.Command(argv[0], argv[1:]...)
}

// Launch is an editor's process for one file, not yet started.
type Launch struct {
	Cmd *exec.Cmd
	// Copy is set when Cmd opens a read-only copy of the file.
	Copy bool
	// dir is the copy's folder.
	dir string
}

// Launch prepares the editor to open file. When it must be read-only and
// Focus knows no flag for that, the editor gets a copy with no write
// permission, under the file's own name in a temporary folder. Call Close
// once the editor has exited.
func (e Editor) Launch(file string, line int, readOnly bool) (*Launch, error) {
	if _, t := e.words(); !readOnly || t.readOnly != "" {
		return &Launch{Cmd: e.Cmd(file, line, readOnly)}, nil
	}
	dir, err := os.MkdirTemp("", "focus-read-only-")
	if err != nil {
		return nil, err
	}
	l := &Launch{Copy: true, dir: dir}
	dst := filepath.Join(dir, filepath.Base(file))
	err = copyReadOnly(file, dst)
	if err == nil {
		// An editor that saves by replacing the file can't do that either.
		err = os.Chmod(dir, 0o500)
	}
	if err != nil {
		l.Close() //nolint:errcheck // the first error is the one to report
		return nil, err
	}
	l.Cmd = e.Cmd(dst, line, readOnly)
	return l, nil
}

// Close deletes the copy, if there is one.
func (l *Launch) Close() error {
	if l.dir == "" {
		return nil
	}
	if err := os.Chmod(l.dir, 0o700); err != nil {
		return err
	}
	return os.RemoveAll(l.dir)
}

// copyReadOnly copies src to dst, a new file that nobody may write.
func copyReadOnly(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Open runs the editor on file in this terminal and waits for it to exit
// (plan.md, Interfaces: Editor).
func (e Editor) Open(file string, line int, readOnly bool) error {
	return e.run(file, line, readOnly, os.Stdin, os.Stdout, os.Stderr)
}

func (e Editor) run(file string, line int, readOnly bool, in io.Reader, out, errOut io.Writer) error {
	l, err := e.Launch(file, line, readOnly)
	if err != nil {
		return err
	}
	defer l.Close() //nolint:errcheck // a copy left behind harms nothing
	l.Cmd.Stdin, l.Cmd.Stdout, l.Cmd.Stderr = in, out, errOut
	return l.Cmd.Run()
}
