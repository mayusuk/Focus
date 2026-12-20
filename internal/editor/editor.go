// Package editor opens a file in the developer's editor (plan.md, Technical
// context, Editor; plan decision 11). Phase 1 opens only config.toml; the
// diff view's "open at this line" is Phase 4's (US7).
package editor

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Default is the editor used when neither the config nor $EDITOR names one.
const Default = "nvim"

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
	return Default
}

// Editor is an editor command, such as "nvim" or "code --wait". The command
// is split at spaces, with no shell quoting, as most tools that read
// $EDITOR do.
type Editor struct {
	Command string
}

// New returns the Editor for command; an empty command is Default.
func New(command string) Editor { return Editor{Command: command} }

// vimLike are the editors that take +<line> to open at a line and -R to open
// read-only.
var vimLike = map[string]bool{"vi": true, "vim": true, "nvim": true}

// Argv is the command line that opens file: the editor's own words, then,
// for vim and Neovim, -R when readOnly and +<line> when line is positive,
// and the file. Other editors get the file alone, since their flags differ.
func (e Editor) Argv(file string, line int, readOnly bool) []string {
	argv := strings.Fields(e.Command)
	if len(argv) == 0 {
		argv = []string{Default}
	}
	if vimLike[filepath.Base(argv[0])] {
		if readOnly {
			argv = append(argv, "-R")
		}
		if line > 0 {
			argv = append(argv, "+"+strconv.Itoa(line))
		}
		// The file can't be taken for an option.
		argv = append(argv, "--")
	}
	return append(argv, file)
}

// Cmd is the editor's process for file, not yet started. It implements
// Bubble Tea's ExecCommand, so the TUI runs it with tea.Exec, suspended
// while the editor has the terminal.
func (e Editor) Cmd(file string, line int, readOnly bool) *exec.Cmd {
	argv := e.Argv(file, line, readOnly)
	return exec.Command(argv[0], argv[1:]...)
}

// Open runs the editor on file in this terminal and waits for it to exit
// (plan.md, Interfaces: Editor).
func (e Editor) Open(file string, line int, readOnly bool) error {
	return e.run(file, line, readOnly, os.Stdin, os.Stdout, os.Stderr)
}

func (e Editor) run(file string, line int, readOnly bool, in io.Reader, out, errOut io.Writer) error {
	c := e.Cmd(file, line, readOnly)
	c.Stdin, c.Stdout, c.Stderr = in, out, errOut
	return c.Run()
}
