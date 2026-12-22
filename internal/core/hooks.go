package core

import (
	"context"
	"fmt"
	"time"

	"github.com/mayusuk/focus/internal/agent"
)

// HookOffer is one agent's part of focus hooks install or remove: the change
// to its settings, which the developer sees and accepts or declines by itself
// (plan.md K12, R7; FR-044). The command and the TUI's first-run screen both
// work through offers, so they show and do the same.
type HookOffer struct {
	// Label is the agent's name as the developer knows it.
	Label string
	// NotInstalled says the agent's CLI isn't on this Mac, so there is
	// nothing to offer; Patch is empty then.
	NotInstalled bool
	Patch        agent.SettingsPatch
	// TrustStep is what the developer does in the agent once the hooks are
	// written; empty when there is nothing to do.
	TrustStep string
	// Remove says the change takes Focus's hooks out.
	Remove bool
}

// InstallOffers works out the change that adds Focus's hooks to each agent's
// settings, in the order of drivers. An agent that isn't installed gets none.
// timeout bounds each agent's check; DoctorTimeout when zero.
func InstallOffers(ctx context.Context, drivers []agent.AgentDriver, focusBin string, timeout time.Duration) []HookOffer {
	if timeout <= 0 {
		timeout = DoctorTimeout
	}
	var offers []HookOffer
	for _, d := range drivers {
		o := HookOffer{Label: AgentLabel(d.Name())}
		if installed(ctx, d, timeout) {
			o.Patch = d.HookPatch(focusBin)
			o.TrustStep = trustStep(d)
		} else {
			o.NotInstalled = true
		}
		offers = append(offers, o)
	}
	return offers
}

// RemoveOffers works out the change that takes Focus's hooks out of each
// agent's settings. It goes by the settings alone, so hooks left by an agent
// that has since been uninstalled go too.
func RemoveOffers(drivers []agent.AgentDriver, focusBin string) []HookOffer {
	var offers []HookOffer
	for _, d := range drivers {
		if r, ok := d.(agent.HookRemover); ok {
			offers = append(offers, HookOffer{Label: AgentLabel(d.Name()), Patch: r.RemoveHooksPatch(focusBin), Remove: true})
		}
	}
	return offers
}

func installed(ctx context.Context, d agent.AgentDriver, timeout time.Duration) bool {
	c, ok := d.(agent.InstallChecker)
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.Installed(ctx)
}

func trustStep(d agent.AgentDriver) string {
	if t, ok := d.(agent.HookTruster); ok {
		return t.HookTrustStep()
	}
	return ""
}

// Asks reports whether there is a change to ask the developer about. Without
// one, Note says why.
func (o HookOffer) Asks() bool { return !o.NotInstalled && o.Patch.Changed() }

// Note says why there is nothing to ask: the agent isn't installed, its
// settings can't be read (failed is true then), or they need no change.
func (o HookOffer) Note() (text string, failed bool) {
	switch {
	case o.NotInstalled:
		return fmt.Sprintf("%s isn't installed, so Focus skipped its hooks. Once it is, run focus hooks install to add them.", o.Label), false
	case o.Patch.Err != nil:
		return fmt.Sprintf("%v. Focus left %s as it is. Fix it, then run focus hooks %s again.", o.Patch.Err, o.Patch.File, o.verb()), true
	}
	return o.Patch.Summary, false
}

// Question asks for the change, for a yes or no.
func (o HookOffer) Question() string {
	if o.Remove {
		return fmt.Sprintf("Remove Focus's hooks from %s?", o.Label)
	}
	return fmt.Sprintf("Add Focus's hooks to %s?", o.Label)
}

// Declined is what Focus says when the developer declines the change (J0.3),
// with how to make it later.
func (o HookOffer) Declined() string {
	if o.Remove {
		return fmt.Sprintf("Focus's hooks stay in %s. Run focus hooks remove when you want them out.", o.Label)
	}
	return fmt.Sprintf("Focus's hooks were not added to %s. Without them, Blocked may show late or not at all for its sessions. "+
		"Run focus hooks install when you want them.", o.Label)
}

// Apply saves a backup beside the settings file, then writes the change, and
// returns what it did, a line each: the backup, the change, and the step left
// for the developer.
func (o HookOffer) Apply() ([]string, error) {
	file := o.Patch.File
	backup, err := o.Patch.Backup()
	if err != nil {
		return nil, fmt.Errorf("couldn't save a backup of %s, so Focus left it as it is: %w", file, err)
	}
	if err := o.Patch.Write(); err != nil {
		return nil, fmt.Errorf("couldn't write %s: %w", file, err)
	}
	var did []string
	if backup != "" {
		did = append(did, fmt.Sprintf("Saved the file as it was to %s.", backup))
	}
	if o.Remove {
		return append(did, fmt.Sprintf("Removed Focus's hooks from %s.", file)), nil
	}
	did = append(did, fmt.Sprintf("Added Focus's hooks to %s. focus hooks remove takes them out.", file))
	if o.TrustStep != "" {
		did = append(did, o.TrustStep)
	}
	return did, nil
}

func (o HookOffer) verb() string {
	if o.Remove {
		return "remove"
	}
	return "install"
}
