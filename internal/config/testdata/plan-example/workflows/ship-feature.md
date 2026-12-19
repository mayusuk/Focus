---
finish       = "pr"    # pr (default), push or done
auto_start   = false   # true: take my next ticket while Focus is open
max_sessions = 1       # most sessions this workflow may start at once
---
<!-- workflows/ship-feature.md: Focus fills in the ticket, the agent does the rest -->
Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

{{ticket.body}}

{{ticket.comments}}

{{note}}

When done, commit, push the branch and open a draft PR whose body says "Fixes #{{ticket.number}}".
