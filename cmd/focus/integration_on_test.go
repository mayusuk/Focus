//go:build integration

package main

// integration is true when the tests are built with -tags integration, which
// runs the tests that drive real tmux (integrationOnly).
const integration = true
