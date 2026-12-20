//go:build integration

package tmux

// integration is true when the tests are built with -tags integration, which
// runs the tests that drive real tmux on pseudo-terminals.
const integration = true
