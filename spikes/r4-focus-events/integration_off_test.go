//go:build !integration

package main

// integration is false without -tags integration: the tests that need real
// tmux and pseudo-terminals skip (integrationOnly).
const integration = false
