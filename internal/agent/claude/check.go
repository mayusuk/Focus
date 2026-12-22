package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

// The fixes Check shows. Each names one thing the developer can do.
const (
	fixInstall = "Install Claude Code: curl -fsSL https://claude.ai/install.sh | bash"
	fixLogin   = "Run `claude` once and log in"
	fixHooks   = "Run `focus hooks install` to add Focus's hooks"
)

// Check finds out whether Claude Code is installed (`claude --version`),
// whether it is logged in (`claude auth status --json`, Claude Code's own
// status command), which models Focus offers for it, and whether Focus's
// hooks are in its settings. Everything wrong is a Problem with a fix; Check
// returns an error only when ctx ends.
func (d *Driver) Check(ctx context.Context) (agent.AgentStatus, error) {
	run := d.runner()
	st := agent.AgentStatus{Models: d.models()}
	area := agent.AreaInstall
	problem := func(msg, fix string) {
		st.Problems = append(st.Problems, agent.Problem{Area: area, Message: msg, Fix: fix})
	}
	// warn is a problem where Focus couldn't tell, rather than found
	// something missing.
	warn := func(msg, fix string) {
		st.Problems = append(st.Problems, agent.Problem{Area: area, Message: msg, Fix: fix, Warning: true})
	}

	out, err := run(ctx, d.bin(), "--version")
	switch {
	case ctx.Err() != nil:
		return agent.AgentStatus{}, ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		problem("Claude Code is not installed (no `claude` on PATH)", fixInstall)
	case err != nil:
		st.Installed = true
		warn(fmt.Sprintf("`claude --version` failed: %s", errText(err)), "Reinstall or update Claude Code: `claude update`")
	default:
		st.Installed = true
		st.Version = parseVersion(out)
	}

	area = agent.AreaLogin
	if st.Installed {
		out, err := run(ctx, d.bin(), "auth", "status", "--json")
		if ctx.Err() != nil {
			return agent.AgentStatus{}, ctx.Err()
		}
		// It exits 1 when logged out, with the status still on stdout.
		var auth struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		switch {
		case json.Unmarshal(out, &auth) != nil || auth.LoggedIn == nil:
			msg := "Focus couldn't tell whether Claude Code is logged in"
			if err != nil {
				msg += ": `claude auth status` failed: " + errText(err)
			}
			warn(msg, "Update Claude Code with `claude update`, then run `claude auth status`")
		case *auth.LoggedIn:
			st.LoggedIn = true
		default:
			problem("Claude Code is not logged in", fixLogin)
		}
	}

	area = agent.AreaHooks
	patch := d.HookPatch(d.FocusBin)
	others := otherFocusBins(patch.Before, d.FocusBin)
	switch {
	case d.FocusBin == "":
		warn("Focus doesn't know its own path, so it can't check its hooks", "Run Focus from its installed path")
	case patch.Err != nil:
		problem(fmt.Sprintf("Focus can't read %s: %v", patch.File, patch.Err), "Fix the JSON in "+patch.File+", then run `focus hooks install`")
	case patch.Changed() && len(others) > 0:
		problem(fmt.Sprintf("Focus's hooks in %s run %s, not this focus (%s)", patch.File, strings.Join(others, " and "), d.FocusBin),
			"Run `focus hooks install` to point them at this focus")
	case patch.Changed():
		problem("Focus's hooks are not all in "+patch.File, fixHooks)
	default:
		st.HooksInstalled = true
	}
	return st, nil
}

// Installed reports whether Claude Code is on PATH (agent.InstallChecker).
func (d *Driver) Installed(ctx context.Context) bool {
	_, err := d.runner()(ctx, d.bin(), "--version")
	return !errors.Is(err, exec.ErrNotFound)
}

func (d *Driver) runner() Runner {
	if d.Run == nil {
		return ExecRunner
	}
	return d.Run
}

// models is the aliases, then the config's models (ModelsFrom's, when
// set), each once.
func (d *Driver) models() []string {
	configured := d.Models
	if d.ModelsFrom != nil {
		configured = d.ModelsFrom()
	}
	seen := map[string]bool{}
	var ms []string
	for _, m := range append(append([]string{}, Aliases...), configured...) {
		if m != "" && !seen[m] {
			seen[m] = true
			ms = append(ms, m)
		}
	}
	return ms
}

// parseVersion takes "2.1.353 (Claude Code)" to "2.1.353".
func parseVersion(out []byte) string {
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// errText is an error with the command's standard error, when it has one.
func errText(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if s := strings.TrimSpace(string(exit.Stderr)); s != "" {
			return fmt.Sprintf("%v: %s", err, s)
		}
	}
	return err.Error()
}
