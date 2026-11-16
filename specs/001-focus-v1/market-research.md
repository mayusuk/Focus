# Market research

Nov 4, 2026 · @Mayur

## Verdict

No product covers Focus's version 1 today, so build Focus as a thin layer over tools you already use. None of the 11 products below brings your tracker's backlog into a local, keyboard-driven terminal view of both Claude and Codex sessions.

The closest is GitHub Agent HQ, which has the backlog and both agents but works from GitHub, VS Code and mobile rather than your terminal. Agent Orchestrator and Paradev run many agents locally with a PR flow, but they are GUI apps with no backlog. The terminal managers, agent-deck and Agent of Empires, cover sessions only.

The market is also churning: Meta bought Conductor on November 4, 2026, and Vibe Kanban is sunsetting. That argues for owning a small layer over the agent CLIs rather than building on any one manager.

## Coverage

Rows are the closest products; columns are Focus's version 1 needs. Facts come from each product's own page or a dated review, as of November 2026.

| Product | Backlog from your tracker | Agents | Status and steering | Diff or PR | Interface | Platforms | Cost and license |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [Claude Code agent view](https://code.claude.com/docs/en/agent-view.md) | No | Claude only | Working, needs input, done; peek, reply, attach | PR number coloured by status; no diff view | Terminal | macOS, Linux, Windows | Part of Claude Code |
| [Codex app](https://www.latent.space/p/ainews-openai-codex-app-death-of) | No | Codex only | Parallel tasks in worktrees | Reviewable diffs | Desktop app | macOS, Windows ([review](https://nimbalyst.com/blog/best-session-managers-for-claude-code-and-codex/)) | App closed; CLI Apache-2.0 |
| [GitHub Agent HQ](https://github.blog/news-insights/company-news/welcome-home-agents/) | Yes: GitHub Issues, plus Jira and Linear integrations | Claude, Codex, Copilot | Mission control across GitHub, VS Code and mobile | Yes, PRs | Web, VS Code, mobile | Hosted on GitHub | Copilot Pro+ or Enterprise ([plans](https://creati.ai/ai-news/2026-02-04/github-agent-hq-claude-codex-ai-integration/)) |
| [Conductor](https://techcrunch.com/2026/11/04/meta-acquires-ai-coding-startup-conductor/) | No | Claude Code, Codex, Cursor | Workspaces with status | Diff and PR flow | Mac app | macOS only | Bought by Meta Nov 4, 2026; cloud shuts Nov 20 |
| [Paradev, formerly Superset](https://paradev.com/compare/manage-multiple-coding-agent-sessions) | Not stated | 20+ built in, plus any CLI | Workspaces with terminals | Changes pane; PR pane with checks | Desktop app, CLI, iPad | macOS; Linux experimental | Free tier and paid seats; MIT |
| [Agent Orchestrator](https://github.com/AgentWrapper/agent-orchestrator) | Partial: GitHub PRs and CI, no backlog | 30+, incl. Claude Code and Codex | Lanes: Working, Needs you, In review, Ready to merge; chat, approve, open the agent's TUI | PR checks and reviews; CI failures go back to the agent | Desktop app, phone | macOS, Windows, Linux | Free, Apache-2.0 |
| [Zed](https://zed.dev/blog/terminal-threads) | No | Claude Code via ACP; any CLI in a terminal thread | Threads sidebar for parallel agents | Editor review for ACP agents | GUI editor | macOS, Windows, Linux | Free, open source |
| [Warp](https://aicatchup.com/tools/warp-agentic-development-environment) | No | 16 CLI agents, incl. Claude Code and Codex | In progress, blocked, done, error per tab; steer from a phone | Inline review comments sent to the agent | GUI terminal | macOS, Linux, Windows | Free; paid $20–200/mo; client AGPL |
| [agent-deck](https://github.com/asheshgoplani/agent-deck) | No | 12+, incl. Claude Code and Codex | Running, waiting, idle, error; attach, send, queue a message | No | TUI on tmux, `j` `k` keys | macOS, Linux; Windows via WSL | Free, MIT |
| [Agent of Empires](https://github.com/agent-of-empires/agent-of-empires) | No | 8, incl. Claude Code and Codex | Status detection and notifications; tmux attach | Diff viewer | TUI and web, on tmux | macOS, Linux; Windows via WSL2 | Free, MIT |
| [Vibe Kanban](https://github.com/BloopAI/vibe-kanban) | Its own kanban, no external tracker | 10, incl. Claude Code and Codex | A workspace per task | Diffs with inline comments; creates PRs | Web app | Not stated | Apache-2.0; sunsetting |

No row combines a backlog from your own tracker, a terminal interface with keyboard control, and both Claude and Codex. That gap is Focus.

## Build, integrate or borrow

Focus should own only the glue: the project view, the attention rules, and the link from ticket to session to PR. Everything underneath already exists.

### Plug in

| Need | Plug in | Why |
| --- | --- | --- |
| Agents | Claude Code CLI, Codex CLI | You keep your own subscriptions; Focus drives them (D4) |
| Claude session state, optional | `claude agents --json` | Free status, summaries and PR links for Claude sessions (D1) |
| Session host | tmux, hidden, on macOS and Linux | Proven by agent-deck and Agent of Empires; Windows needs another host (D6) |
| Isolation | `git worktree` | Every tool in the table uses one per task |
| Backlog | `gh` and the GitHub API now, Jira's API later | Fits the connector design (D5) |
| PRs and checks | `gh pr view`, `gh pr diff`, `gh pr checks` | Same unified diff as the worktree (D2) |
| Editor | Neovim | Opens at file and line now; embedded later (D3) |
| More agents, later | ACP adapters | Zed and Neovim plugins already host agents this way |

### Borrow the idea

| Idea | Seen in |
| --- | --- |
| Lanes named Working, Needs you, In review, Ready to merge | Agent Orchestrator |
| CI failures and review comments sent back to the agent that wrote the PR | Agent Orchestrator |
| Peek and reply without attaching; PR number coloured by status | Claude Code agent view |
| One status row per agent: in progress, blocked, done, error | Warp |
| Inline review comments that land in the agent's session | Warp, Vibe Kanban |
| Send a message now, or queue one for after the current turn | agent-deck |
| A phone view for checking in away from the desk | Agent of Empires, Agent Orchestrator |
| Assign a ticket to an agent straight from the tracker | GitHub Agent HQ |

## Who could close the gap

Four products could shrink what Focus needs to build. Check them again before each version starts.

| Product | What would change the plan |
| --- | --- |
| Claude Code agent view | If it lists Codex or other agents, or reads a tracker, Focus's session layer shrinks to one driver over it |
| GitHub Agent HQ | If it gets a terminal client or runs agents on your own machine, it covers backlog plus Claude and Codex in one place |
| Agent Orchestrator | The closest open-source match on the PR lifecycle; read its code before writing Focus's reactions and lanes |
| Paradev | Moving fast on any-agent workspaces; still GUI-first, with no backlog stated |

## Sources

- [Manage multiple agents with agent view](https://code.claude.com/docs/en/agent-view.md), Claude Code docs
- [Introducing Agent HQ](https://github.blog/news-insights/company-news/welcome-home-agents/), GitHub blog, Oct 28, 2025
- [GitHub Agent HQ adds Claude and Codex](https://creati.ai/ai-news/2026-02-04/github-agent-hq-claude-codex-ai-integration/), Creati.ai, Feb 2026
- [Meta acquires AI coding startup Conductor](https://techcrunch.com/2026/11/04/meta-acquires-ai-coding-startup-conductor/), TechCrunch, Nov 4, 2026
- [How to manage multiple Claude Code and Codex sessions](https://paradev.com/compare/manage-multiple-coding-agent-sessions), Paradev, Nov 4, 2026 (a vendor page)
- [Claude Code and Codex session managers](https://nimbalyst.com/blog/best-session-managers-for-claude-code-and-codex/), Nimbalyst, Aug 16, 2026 (a vendor page)
- [OpenAI Codex app](https://www.latent.space/p/ainews-openai-codex-app-death-of), Latent Space, Feb 2026
- [Agent Orchestrator](https://github.com/AgentWrapper/agent-orchestrator), GitHub
- [Terminal threads are live in Zed](https://zed.dev/blog/terminal-threads), Zed blog, May 20, 2026
- [Warp's universal agent support](https://aicatchup.com/tools/warp-agentic-development-environment), AI Catchup
- [agent-deck](https://github.com/asheshgoplani/agent-deck), GitHub
- [Agent of Empires](https://github.com/agent-of-empires/agent-of-empires), GitHub
- [Vibe Kanban](https://github.com/BloopAI/vibe-kanban), GitHub
