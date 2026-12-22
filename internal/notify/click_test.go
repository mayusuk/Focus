package notify

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The click command runs as terminal-notifier runs it: through sh, with an
// empty environment and in some other folder.
func TestClickCommandRunsFocusOpen(t *testing.T) {
	for _, tc := range []struct{ name, dir, session, args string }{
		{"plain", "plain", "s1", "[open][s1]"},
		{"spaces", "Application Support/My Focus", "a b", "[open][a b]"},
		{"quotes", `it's "$HOME" \ ` + "`id`", `x'; echo "$(id)" & #`, `[open][x'; echo "$(id)" & #]`},
		{"no session", "plain", "", "[open]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), tc.dir)
			data, bin := filepath.Join(root, "data"), filepath.Join(root, "bin")
			for _, d := range []string{data, bin} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			focus := filepath.Join(bin, "focus")
			writeStub(t, focus, `printf 'home=%s\n' "$FOCUS_HOME"
for a in "$@"; do printf '[%s]' "$a"; done
echo
echo oops >&2`)

			click, err := ClickCommand(data, focus, tc.session)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				cmd := exec.Command("/bin/sh", "-c", click)
				cmd.Env = []string{}
				cmd.Dir = t.TempDir()
				if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
					t.Fatalf("%s\nerr = %v, output %q, want none", click, err, out)
				}
			}

			got, err := os.ReadFile(filepath.Join(data, "notify.log"))
			if err != nil {
				t.Fatal(err)
			}
			once := "home=" + data + "\n" + tc.args + "\noops\n"
			if string(got) != once+once {
				t.Errorf("log = %q, want %q twice", got, once)
			}
		})
	}
}

func TestClickCommandRefusesRelativePaths(t *testing.T) {
	for _, tc := range [][2]string{{"data", "/bin/focus"}, {"/data", "focus"}, {"", "/bin/focus"}, {"/data", ""}} {
		if got, err := ClickCommand(tc[0], tc[1], "s1"); err == nil {
			t.Errorf("ClickCommand(%q, %q) = %q, want an error", tc[0], tc[1], got)
		}
	}
}
