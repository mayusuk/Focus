//go:build !integration

package main

// integration is false without -tags integration: the tests that need real
// tmux skip (integrationOnly).
const integration = false
