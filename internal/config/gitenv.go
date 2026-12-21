package config

import (
	"os"
	"strings"
)

// GitEnv is the environment for every git Focus runs in a repository or
// worktree (the workspace package's and config's own): the process's own,
// without the variables that would point git at another repository, in the
// C locale so its messages can be read, never prompting for credentials,
// and without optional locks (D10). Focus reads worktrees an agent is working in, and a
// read such as git status otherwise refreshes the index on the side under
// index.lock, which fails a git add or commit the agent runs at that moment.
func GitEnv() []string {
	drop := map[string]bool{
		"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true,
		"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR": true, "GIT_NAMESPACE": true, "GIT_PREFIX": true,
		"LC_ALL": true, "LANGUAGE": true, "GIT_TERMINAL_PROMPT": true, "GIT_OPTIONAL_LOCKS": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	return append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
}
