package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// allScripts is every AppleScript in the package, and whether it names
// iTerm2, whose scripts compile only where iTerm2 is installed.
var allScripts = []struct {
	name  string
	lines []string
	iterm bool
}{
	{"raiseITermScript", raiseITermScript, true},
	{"raiseTerminalScript", raiseTerminalScript, false},
	{"openITermScript", openITermScript, true},
	{"openTerminalScript", openTerminalScript, false},
	{"frontITermScript", frontITermScript, true},
	{"frontTerminalScript", frontTerminalScript, false},
	{"countITermScript", countITermScript, true},
	{"countTerminalScript", countTerminalScript, false},
}

// TestScriptsCompile compiles every script with osacompile, as CI does on
// macOS. Compiling sends no Apple events, so it needs no permission.
func TestScriptsCompile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("osacompile is macOS's")
	}
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip("osacompile is not on PATH")
	}
	iterm := (&Mac{}).ITermInstalled()
	dir := t.TempDir()
	for _, s := range allScripts {
		t.Run(s.name, func(t *testing.T) {
			if s.iterm && !iterm {
				t.Skip("iTerm2 is not installed, so its scripts can't compile here; they compile where it is")
			}
			src := filepath.Join(dir, s.name+".applescript")
			if err := os.WriteFile(src, []byte(strings.Join(s.lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("osacompile", "-o", filepath.Join(dir, s.name+".scpt"), src).CombinedOutput()
			if err != nil {
				t.Fatalf("osacompile: %v\n%s", err, out)
			}
		})
	}
}

// Each script names only its own terminal, so the no-iTerm2 path never
// needs iTerm2's dictionary.
func TestScriptsNameOneTerminal(t *testing.T) {
	for _, s := range allScripts {
		text := strings.Join(s.lines, "\n")
		if got := strings.Contains(text, BundleITerm2); got != s.iterm {
			t.Errorf("%s names iTerm2: %v, want %v", s.name, got, s.iterm)
		}
		if s.iterm && strings.Contains(text, BundleTerminal) {
			t.Errorf("%s names both terminals", s.name)
		}
	}
}
