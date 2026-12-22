package codex

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

// The fixes Check shows. Each names one thing the developer can do.
const (
	fixInstall = "Install Codex 0.124 or later: npm install -g @openai/codex"
	fixUpgrade = "Upgrade Codex to 0.124 or later: npm install -g @openai/codex@latest, or brew upgrade codex if Homebrew installed it"
	fixEvents  = "Upgrade Codex to 0.164 or later: npm install -g @openai/codex@latest, or brew upgrade codex if Homebrew installed it"
	fixLogin   = "Run `codex login`"
	fixHooks   = "Run `focus hooks install` to add Focus's hooks"
)

// Check finds out whether Codex is installed and new enough (`codex
// --version`, refusing anything before MinVersion, and warning before
// AllEventsVersion of the states Focus can't see), whether it is logged in
// (`codex login status`, Codex's own status command), which models Focus
// offers for it, and whether Focus's hooks are in its hooks file. Everything
// wrong is a Problem with a fix; Check returns an error only when ctx ends.
//
// Whether the developer has trusted Focus's hooks in Codex's /hooks can't
// be read from outside Codex, so HooksInstalled says only that they are in
// the file.
func (d *Driver) Check(ctx context.Context) (agent.AgentStatus, error) {
	run := d.runner()
	st := agent.AgentStatus{Models: d.models()}
	area := agent.AreaInstall
	problem := func(msg, fix string) {
		st.Problems = append(st.Problems, agent.Problem{Area: area, Message: msg, Fix: fix})
	}
	// warn is a problem that may not stop Codex: Focus couldn't tell, or
	// Codex runs but Focus can't see all it does.
	warn := func(msg, fix string) {
		st.Problems = append(st.Problems, agent.Problem{Area: area, Message: msg, Fix: fix, Warning: true})
	}

	out, err := run(ctx, d.bin(), "--version")
	switch {
	case ctx.Err() != nil:
		return agent.AgentStatus{}, ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		problem("Codex is not installed (no `codex` on PATH)", fixInstall)
	case err != nil:
		st.Installed = true
		warn(fmt.Sprintf("`codex --version` failed: %s", errText(err)), fixUpgrade)
	default:
		st.Installed = true
		st.Version = parseVersion(out)
		switch older, ok := olderThan(st.Version, MinVersion); {
		case !ok:
			warn(fmt.Sprintf("Focus couldn't read Codex's version from %q", strings.TrimSpace(string(out))), fixUpgrade)
		case older:
			problem(fmt.Sprintf("Codex %s is older than 0.124, the first with the hooks Focus needs", st.Version), fixUpgrade)
		default:
			if msg := missingEvents(st.Version); msg != "" {
				warn(msg, fixEvents)
			}
		}
	}

	area = agent.AreaLogin
	if st.Installed {
		_, err := run(ctx, d.bin(), "login", "status")
		if ctx.Err() != nil {
			return agent.AgentStatus{}, ctx.Err()
		}
		// It exits 0 when logged in, and 1 with "Not logged in" on stderr
		// when not; any other failure leaves Focus unsure.
		switch {
		case err == nil:
			st.LoggedIn = true
		case strings.Contains(stderr(err), "Not logged in"):
			problem("Codex is not logged in", fixLogin)
		default:
			warn("Focus couldn't tell whether Codex is logged in: `codex login status` failed: "+errText(err),
				"Run `codex login status`, and `codex login` if it says so")
		}
	}

	area = agent.AreaHooks
	patch := d.HookPatch(d.FocusBin)
	others := hooks.OtherFocusBins(patch.Before, d.FocusBin)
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

// missingEvents says what Focus can't see in a Codex of the version, one
// that Focus runs, because its hooks lack some of HookEvents, or "" when it
// has them all. Without Interrupt or PostModelRequest no hook tells Focus
// that the turn stopped, so the session stays Working.
func missingEvents(version string) string {
	if older, _ := olderThan(version, AllEventsVersion); !older {
		return ""
	}
	unseen := "a usage limit or an expired login"
	if older, _ := olderThan(version, interruptVersion); older {
		unseen = "an interrupted turn, " + unseen
	}
	return fmt.Sprintf("Codex %s has no hook for %s, so Focus shows the session as Working after one", version, unseen)
}

// Installed reports whether Codex is on PATH (agent.InstallChecker).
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

// models is the catalog's models, then the config's (ModelsFrom's, when
// set), each once.
func (d *Driver) models() []string {
	configured := d.Models
	if d.ModelsFrom != nil {
		configured = d.ModelsFrom()
	}
	seen := map[string]bool{}
	var ms []string
	for _, m := range append(append([]string{}, Models...), configured...) {
		if m != "" && !seen[m] {
			seen[m] = true
			ms = append(ms, m)
		}
	}
	return ms
}

// versionRE is a dotted version, with any pre-release or build suffix.
var versionRE = regexp.MustCompile(`\b\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?\b`)

// parseVersion takes "codex-cli 0.179.0" to "0.179.0": the first dotted
// version in the output, or "" when there is none.
func parseVersion(out []byte) string {
	return versionRE.FindString(string(out))
}

// olderThan reports whether version is older than min, comparing major,
// minor and patch as numbers, and false for ok when version isn't one.
// A pre-release counts as its release, so 0.124.0-alpha.1 is 0.124.0.
func olderThan(version, min string) (older, ok bool) {
	v, ok := versionParts(version)
	if !ok {
		return false, false
	}
	m, _ := versionParts(min)
	for i := range v {
		if v[i] != m[i] {
			return v[i] < m[i], true
		}
	}
	return false, true
}

func versionParts(s string) ([3]int, bool) {
	var parts [3]int
	core, _, _ := strings.Cut(s, "-")
	core, _, _ = strings.Cut(core, "+")
	fields := strings.Split(core, ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// stderr is a failed command's standard error, or "".
func stderr(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(exit.Stderr)
	}
	return ""
}

// errText is an error with the command's standard error, when it has one.
func errText(err error) string {
	if s := strings.TrimSpace(stderr(err)); s != "" {
		return fmt.Sprintf("%v: %s", err, s)
	}
	return err.Error()
}
