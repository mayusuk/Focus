//go:build !integration

package tmux

// integration is false without -tags integration: the tests that drive real
// tmux on pseudo-terminals skip, and say so.
const integration = false
