# Terminal guide

[Product design](design.md) · [Execution and recovery](architecture.md)

The layout takes cues from [lazygit's panels](https://github.com/jesseduffield/lazygit/blob/master/docs/keybindings/Keybindings_en.md)
and [k9s commands and filters](https://k9scli.io/topics/commands/).
Keep the selected target visible while inspecting its activity. The following
wireframes describe the interactions.

## Runs

```text
 terrafin    /    infra    /    7f21                   2 running    1 clean
╭─ 1 Explorer ─────┬─ 2 Runs ──────────────────────────────────────────────╮
│ ▾ network        │    ID    TARGET           ACTION    STATUS     TIME   │
│   · default      │    41    network/default  plan      clean        3s   │
│   · dev          │  › 42    network/dev      plan      running      8s   │
│   · prod         │    43    network/prod     plan      running      8s   │
│ ▸ apps           ├─ 3 Log   #42   network/dev ───────────────────────────┤
│                  │    09:41:06   Planning with dev.tfvars                │
│                  │    09:41:09   aws_vpc.main  Reading                   │
│                  │    09:41:11   aws_vpc.main  Read complete             │
╰──────────────────┴───────────────────────────────────────────────────────╯
 : Views   / Filter   Enter Inspect   c Cancel   Tab Focus   ? Keys   q Detach
```

Runs includes the entire current session. A tree selection does not silently
filter the list. Follow IDs through updates. At 80×24 the explorer becomes a
drawer. Hide secondary columns before hiding workspace names or status.
Wrap complete paths in confirmations. Never require color or a patched font
to distinguish statuses.

| Command | Rows | Enter |
| --- | --- | --- |
| `:projects` | Paths, backend and readiness | Browse workspaces |
| `:workspaces` | Workspace, variables and activity | Inspect state |
| `:runs` | Group, target, action, status, changes and elapsed time | Inspect an attempt |
| `:sessions` | Recent roots, IDs, active work and last activity | Inspect history, or attach in the resume picker |

## Navigation

- `1`, `2` and `3` focus the explorer, list and preview. `Tab` and `Shift+Tab`
  rotate focus. Use arrows or `j/k` to move and `h/l` to collapse or expand.
  `?` lists keys for the focused area.
- Type `:wo`, press `Tab` to complete `:workspaces` and press `Enter`.
  Cycle other matches with `Tab` and `Shift+Tab`. No shell commands are accepted.
- `/` filters the active list or log by case-insensitive substring. `Enter` keeps
  the filter. Show the filter and count. Typing a command or filter never
  activates action keys.
- `Esc` steps back through a dialog, input, active filter and previous view.
  `q` detaches in navigation mode. Closing a terminal does not cancel runs.
- Scroll logs with arrows, `PgUp/PgDn` and `g/G`. Scrolling up pauses following.
  `G` resumes it. On Runs, `c` requests cancellation and `r` creates a new
  attempt for a failed or canceled target. Mutations require a new review.

## Target selection

The focused row is the default target. `Space` selects rows of one kind.
`Ctrl+A` selects visible rows of that kind. Changing filters or views clears
selection. A different panel's selection never authorizes an action.

| Key | Workspace | Project |
| --- | --- | --- |
| `p` | Plan | Plan all workspaces |
| `a` | Review and apply | Compare and approve plans individually |
| `d` | Review a destroy plan | Review destroy plans for the whole project |
| `r` | Refresh through a refresh-only plan | Review refresh-only plans for all |
| `P` | Prepare a destroy plan only | Prepare all destroy plans |
| `s` | Open State | Choose a workspace first |
| `i`, `u`, `f`, `v` | Use the parent project | Init, upgrade, fmt and validate |
| `Ctrl+R`, `Ctrl+W` | Rescan scope, reload workspaces | Same |
| `U` | Recover a stale remote lock | Unavailable |

Confirm changes to source files or the dependency lock file. Project actions
deduplicate parent directories. Reloading a list must never write state.

## Batch review

Project actions expand the latest complete list, regardless of filters.
Show all names and the count hidden by any filter. Freeze the confirmed list.
Fail a partial lookup rather than inventing targets. Later additions wait for
a new request.

```text
 Review apply    network    3 workspaces    2 selected
   [ ] default   #41   no changes                   skipped
   [x] dev       #42   +2  ~1  -0   dev.tfvars     reviewed
   [x] prod      #43   +1  ~0  -0   prod.tfvars    reviewed

 Enter Inspect    Space Include    Tab [ Apply 2 plans ]    Esc Back
```

1. Find valid saved plans for the requested mode, preparing missing ones as
   needed. Never substitute a targeted or destructive plan for a normal one.
2. Start with no approvals. Inspect changes and warnings before including a
   plan. Show deletion counts prominently. Exclude failed, expired and clean
   plans and explain any omissions.
3. Move focus to the confirmation button before submitting. Destruction needs
   a typed challenge. Canceling a dialog or disconnecting does not approve it.
4. Inspect the original plans and linked applies in Runs. Show partial failure
   and retry just affected targets. Cancellation leaves completed work intact.

## State

Use `s` for resource addresses and `Enter` for redacted details. Mark counts
as unknown until loaded. Reload after mutations and disable editing stale data.

| Context and key | Preview or confirmation | Effect |
| --- | --- | --- |
| State · `m` | Exact source and destination, dry run | Move a binding within this state |
| State · `D` | Matched instances, possibility of recreation | Forget a binding, leaving the object present |
| Workspaces · `X` | Type the name and recheck emptiness | Delete one empty workspace |
| Workspaces · `d` | Review actual deletions | Destroy managed objects, leaving the workspace |
| Workspaces · `U` | Identify lock, confirm writer stopped, explicitly unlock | Release one stale remote lock |

Reject deletion of `default`, the original CLI selection, fixed-name workspaces,
active targets and non-empty workspaces. Warn about server history loss and show
the full host, organization and workspace name. Keep a protected recovery copy
before moving or forgetting bindings. Raw state editing and forced uploads
are outside scope.

Use `p/P` on selected addresses for targeted plans and `a/d` for the corresponding
review. Show dependencies and recommend a full plan afterwards. `R` prepares
a replacement. Use [remote unlock](adr/0004-remote-unlock.md) only after verifying
the lock holder has stopped and state was saved.
