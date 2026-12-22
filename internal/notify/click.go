package notify

import (
	"fmt"
	"path/filepath"

	"github.com/mayusuk/focus/internal/agent/hookfile"
	"github.com/mayusuk/focus/internal/config"
)

// ClickCommand is the onClick that runs `focus open <session>`, or plain
// `focus open` when session is empty. dataDir is Focus's data directory and
// focusBin its binary.
//
// terminal-notifier runs it from launchd, with no useful PATH, working
// directory or TMPDIR (spikes/FINDINGS.md, change 7). So both paths must be
// absolute, the data directory is passed on as FOCUS_HOME, and the output,
// which nobody would see, goes to the data directory's notify.log.
func ClickCommand(dataDir, focusBin, session string) (string, error) {
	for _, path := range []string{dataDir, focusBin} {
		if !filepath.IsAbs(path) {
			return "", fmt.Errorf("a notification's click command needs absolute paths, not %q", path)
		}
	}
	q := hookfile.ShellQuote
	cmd := "env " + q(config.HomeEnv+"="+dataDir) + " " + q(focusBin) + " open"
	if session != "" {
		cmd += " " + q(session)
	}
	return cmd + " >> " + q(config.Paths{Dir: dataDir}.NotifyLog()) + " 2>&1", nil
}
