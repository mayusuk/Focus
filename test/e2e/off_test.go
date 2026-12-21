//go:build !integration

package e2e

import "testing"

// TestPhase1Suite stands for the end-to-end suite, which drives the real
// focus TUI and real tmux on pseudo-terminals and so builds only with
// -tags integration. Without it, only the suite's own helpers are tested.
func TestPhase1Suite(t *testing.T) {
	t.Skip("the Phase 1 end-to-end tests need -tags integration, tmux and pseudo-terminals: go test -tags integration ./test/e2e/")
}
