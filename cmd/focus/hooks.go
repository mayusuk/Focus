package main

import (
	"bufio"
	"fmt"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/core"
)

const hooksUsage = "usage: focus hooks install [--yes] | focus hooks remove [--yes]"

// DeclineWarning is what focus hooks install says when the developer
// declines (J0.3); the TUI says the same.
const DeclineWarning = core.HooksDeclined

// hooksCommand is focus hooks install and focus hooks remove: each shows the
// change to Claude Code's settings, asks, saves a backup beside the file,
// and writes it through a temporary file and a rename (plan.md K12, R7;
// FR-044). --yes skips the question, for scripts.
func (a *app) hooksCommand(args []string) int {
	if len(args) == 0 || len(args) > 2 {
		fmt.Fprintln(a.stderr, hooksUsage)
		return exitUsage
	}
	yes := false
	if len(args) == 2 {
		if args[1] != "--yes" && args[1] != "-y" {
			fmt.Fprintln(a.stderr, hooksUsage)
			return exitUsage
		}
		yes = true
	}
	switch args[0] {
	case "install":
		return a.hooksInstall(yes)
	case "remove":
		return a.hooksRemove(yes)
	}
	fmt.Fprintln(a.stderr, hooksUsage)
	return exitUsage
}

func (a *app) hooksInstall(yes bool) int {
	bin, err := a.focusBin()
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: %v\n", noBinError(err))
		return exitError
	}
	p := a.claudeDriver(bin, nil).HookPatch(bin)
	if p.Err != nil {
		return a.patchFailed(p, "install")
	}
	fmt.Fprintln(a.stdout, p.Summary)
	if !p.Changed() {
		return exitOK
	}
	if !yes && !a.confirm("Add Focus's hooks?") {
		fmt.Fprintln(a.stdout, DeclineWarning)
		return exitOK
	}
	if code := a.apply(p); code != exitOK {
		return code
	}
	fmt.Fprintf(a.stdout, "Added Focus's hooks to %s. focus hooks remove takes them out.\n", p.File)
	return exitOK
}

// noBinError says Focus can't add hooks without its own path.
func noBinError(err error) error {
	return fmt.Errorf("can't tell where this focus binary is, which its hooks must run: %w", err)
}

// hooksPatch is the change focus hooks install shows, for the TUI's offer
// to add the hooks (FR-044).
func (a *app) hooksPatch() agent.SettingsPatch {
	bin, err := a.focusBin()
	if err != nil {
		return agent.SettingsPatch{Err: noBinError(err)}
	}
	return a.claudeDriver(bin, nil).HookPatch(bin)
}

func (a *app) hooksRemove(yes bool) int {
	// Any hook entry that runs a binary named focus is Focus's, so remove
	// works even when this binary's own path can't be found.
	bin, _ := a.focusBin()
	p := a.claudeDriver(bin, nil).RemoveHooksPatch(bin)
	if p.Err != nil {
		return a.patchFailed(p, "remove")
	}
	fmt.Fprintln(a.stdout, p.Summary)
	if !p.Changed() {
		return exitOK
	}
	if !yes && !a.confirm("Remove Focus's hooks?") {
		fmt.Fprintln(a.stdout, "Nothing was changed.")
		return exitOK
	}
	if code := a.apply(p); code != exitOK {
		return code
	}
	fmt.Fprintf(a.stdout, "Removed Focus's hooks from %s.\n", p.File)
	return exitOK
}

// patchFailed says why no change could be worked out, such as a settings
// file that is not valid JSON, which Focus never writes over.
func (a *app) patchFailed(p agent.SettingsPatch, verb string) int {
	fmt.Fprintf(a.stderr, "focus: %v\nFocus left %s as it is. Fix it, then run focus hooks %s again.\n", p.Err, p.File, verb)
	return exitError
}

// apply saves the backup, then writes the patch.
func (a *app) apply(p agent.SettingsPatch) int {
	backup, err := p.Backup()
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: couldn't save a backup of %s, so Focus left it as it is: %v\n", p.File, err)
		return exitError
	}
	if err := p.Write(); err != nil {
		fmt.Fprintf(a.stderr, "focus: couldn't write %s: %v\n", p.File, err)
		return exitError
	}
	if backup != "" {
		fmt.Fprintf(a.stdout, "Saved the file as it was to %s.\n", backup)
	}
	return exitOK
}

// confirm asks question with a [y/N] prompt and reads one line of stdin:
// only y or yes, in any case, is a yes. No answer, as at the end of input,
// is a no.
func (a *app) confirm(question string) bool {
	fmt.Fprintf(a.stdout, "%s [y/N] ", question)
	line, err := bufio.NewReader(a.stdin).ReadString('\n')
	if err != nil {
		// No newline came, as at the end of input, so end the prompt's line.
		fmt.Fprintln(a.stdout)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
