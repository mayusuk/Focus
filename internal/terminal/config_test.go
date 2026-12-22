package terminal

import (
	"testing"

	"github.com/mayusuk/focus/internal/config"
)

// The values Mac.Configured takes are config.toml's.
func TestConfigValuesMatch(t *testing.T) {
	if ConfigITerm2 != config.TerminalITerm2 || ConfigTerminal != config.TerminalApp {
		t.Errorf("terminal's values %q and %q differ from config's %q and %q",
			ConfigITerm2, ConfigTerminal, config.TerminalITerm2, config.TerminalApp)
	}
	if New(config.DefaultTerminal).Configured != ConfigITerm2 {
		t.Error("the default terminal is not iTerm2")
	}
}
