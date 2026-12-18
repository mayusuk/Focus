// Command focus is a stub of the Focus binary. It only reports its version;
// Phase 1 replaces it with the TUI and its subcommands (plan.md, Source layout).
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run handles the command-line arguments and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(stdout, "focus %s\n", version)
		return 0
	}
	fmt.Fprintln(stderr, "focus: not built yet; only --version is available")
	return 2
}
