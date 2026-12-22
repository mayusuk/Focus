package main

import (
	"bufio"
	"context"
	"fmt"
	"strings"

	"github.com/mayusuk/focus/internal/core"
)

const hooksUsage = "usage: focus hooks install [--yes] | focus hooks remove [--yes]"

// hooksCommand is focus hooks install and focus hooks remove: for each agent
// in turn, it shows the change to its settings, asks, saves a backup beside
// the file, and writes it through a temporary file and a rename (plan.md K12,
// R7; FR-044). --yes accepts every change, for scripts.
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
	offers, err := a.hookOffers()
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: %v\n", err)
		return exitError
	}
	return a.offerHooks(offers, yes)
}

// hookOffers are the changes focus hooks install offers, an agent each, for
// the command and for the TUI's offer to add the hooks (FR-044).
func (a *app) hookOffers() ([]core.HookOffer, error) {
	bin, err := a.focusBin()
	if err != nil {
		return nil, fmt.Errorf("can't tell where this focus binary is, which its hooks must run: %w", err)
	}
	return core.InstallOffers(context.Background(), inOrder(a.drivers(nil)), bin, 0), nil
}

func (a *app) hooksRemove(yes bool) int {
	// Any hook entry that runs a binary named focus is Focus's, so remove
	// works even when this binary's own path can't be found.
	bin, _ := a.focusBin()
	return a.offerHooks(core.RemoveOffers(inOrder(a.drivers(nil)), bin), yes)
}

// offerHooks goes through the offers in turn and makes the changes the
// developer accepts. One agent's failure, such as a settings file that is not
// valid JSON, which Focus never writes over, doesn't stop the next one's
// offer; the exit code tells of it.
func (a *app) offerHooks(offers []core.HookOffer, yes bool) int {
	code := exitOK
	// One reader for every answer: each may read ahead of its own line.
	in := bufio.NewReader(a.stdin)
	for i, o := range offers {
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		if !o.Asks() {
			text, failed := o.Note()
			if failed {
				fmt.Fprintf(a.stderr, "focus: %s\n", text)
				code = exitError
			} else {
				fmt.Fprintln(a.stdout, text)
			}
			continue
		}
		fmt.Fprintln(a.stdout, o.Patch.Summary)
		if !yes && !a.confirm(in, o.Question()) {
			fmt.Fprintln(a.stdout, o.Declined())
			continue
		}
		did, err := o.Apply()
		if err != nil {
			fmt.Fprintf(a.stderr, "focus: %v\n", err)
			code = exitError
			continue
		}
		for _, line := range did {
			fmt.Fprintln(a.stdout, line)
		}
	}
	return code
}

// confirm asks question with a [y/N] prompt and reads one line of in:
// only y or yes, in any case, is a yes. No answer, as at the end of input,
// is a no.
func (a *app) confirm(in *bufio.Reader, question string) bool {
	fmt.Fprintf(a.stdout, "%s [y/N] ", question)
	line, err := in.ReadString('\n')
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
