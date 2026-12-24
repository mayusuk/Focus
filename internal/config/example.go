package config

// ExampleProject is one [[project]] block, as the projects view shows it
// when there are no projects yet (FR-045, US12.3).
const ExampleProject = `[[project]]
name    = "my-app"
tracker = { kind = "github" }
repos   = [{ path = "~/code/my-app" }]`

// Example is config.toml as Focus first writes it, for the developer to
// fill in: every line is a comment, so it loads with no projects until a
// project's lines are uncommented. This package only reads; the TUI writes
// the file.
const Example = `# Focus's configuration. Each [[project]] is one project: its repos, where
# its tickets come from, and which agent works them. Remove the # in front of
# a block's lines to use it, change the names and paths, then save and quit.
#
# [defaults]
# agent  = "claude"   # or "codex"
# model  = "opus"     # for this agent only; leave out for its own default
# editor = "nvim"     # else $EDITOR, else nvim, or vim without it
#
# [[project]]
# name    = "my-app"
# tracker = { kind = "github" }              # add board = "owner/number" for board order
# repos   = [{ path = "~/code/my-app" }]     # base = "main" by default
`
