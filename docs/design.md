# Product design

[Terminal guide](tui.md) · [Architecture](architecture.md) · [Decisions](adr/README.md) · [Verification](verification.md)

Terrafin is a Go terminal application for operators who run the same Terraform
code in several workspaces. Its central unit of review is the change to one
workspace. Its unit of scheduling is the state that change would write.

## The first workflow

A repository called `infra` has projects `apps` and `network`. The latter
has workspaces `default`, `dev` and `prod`.

1. From `infra/apps`, run `terrafin -a` and expand `network` in the tree.
2. Press `p` on the project. Check all three names and variable files, then
   start the plans. The terminal's existing Terraform selection stays untouched.
3. Use `:runs` to compare results. The default workspace has no changes.
   The other two have different changes.
4. Open review with `a`. Inspect and approve the two plans you want.
   Independent applies run concurrently. There is no apply for `default`.
5. Quit with `q`. Later run `terrafin --resume` from any directory, choose
   the session and inspect both logs. If one failed, fix the problem and
   replan that workspace alone.

## Startup and project discovery

| Invocation | Search scope | Initial view |
| --- | --- | --- |
| `terrafin` | Current directory only | Workspaces |
| `terrafin -a` or `terrafin --all` | Recursively from the Git worktree root, or the current directory outside Git | Projects |
| `terrafin --resume` | Existing sessions, without scanning the caller's path | Sessions, then the saved view |

Reject `--all --resume`. Canceling the picker or finding no sessions never
creates a session. Use `git rev-parse --show-toplevel` for linked worktrees
and submodules. If Git itself is unavailable, show the fallback path.

- In single-project mode keep the current directory visible even if there
  is no valid configuration. Explain why execution is unavailable.
- In all-project mode include the root and keep descending after matches.
  A directory with a direct `.tf` or `.tf.json` file is a candidate.
  Ignore editor scratch files, `.git`, `.terraform` and `terraform.tfstate.d`.
  Do not follow directory symlinks.
- Mark explicit backends and `cloud` configurations as projects. A directory
  without either may be a reusable module or a local root. Keep it visible
  and require an explicit choice before running it. Never hide a directory
  just because its name is `modules` or `examples`.
- Deduplicate canonical paths, display sorted relative paths and report
  unreadable directories, syntax problems and missing initialization in place.
  An empty result shows the search root and a reload hint.
- Scanning files must never run provider code or scripts from a repository.
  Opening a project loads its workspaces. A failed lookup is an error, never
  a fabricated `default` workspace.

## Sessions, groups and runs

| Record | Meaning |
| --- | --- |
| Session | One invocation's scope, projects, run history and last view |
| Workspace | A named selection within a Terraform root module |
| Group | The targets confirmed together, with a separate result for each |
| Run | One attempt on one target, with an ID, status, times, log and any parent plan or retry |

A plan and its apply are distinct runs. Project actions such as formatting
run once per project. A retry preserves the old run and creates a new one.

New terminals create independent sessions even in the same directory.
Changing views keeps the same session ID. Closing the terminal detaches the
UI while submitted work continues. Review pauses until a user approves.
Resuming restores the original paths, view and logs. A missing directory
leaves history available without substituting a different working directory.

## Execution boundaries

Terraform and providers run on this computer for every supported backend.

| State location | Precondition |
| --- | --- |
| Local file | Resolved original state path |
| [S3](https://developer.hashicorp.com/terraform/language/backend/s3) | Known object key and backend locking |
| [HCP Terraform or Terraform Enterprise](https://developer.hashicorp.com/terraform/cloud-docs/workspaces/settings) | Verified Local execution mode, with either `cloud` or the `remote` backend |

Show both names when they differ, for example `prod → network-prod`.
Supply Local-mode credentials and inputs locally. Remote, Agent, inaccessible
and unknown modes cannot run. Explain excluded targets before confirming a
batch. Never change the server's execution mode.

- The same plan, apply, refresh and destroy keys work on one workspace,
  a selection or an entire project. Expand the full list for project commands,
  including any rows hidden by a filter.
- Serialize jobs that use the same state across sessions. Keep Terraform's
  native locking enabled. [Manual unlock](adr/0004-remote-unlock.md) is a
  single-target recovery operation with its own confirmation.
- Review saved plans for normal, refresh-only and destroy changes. Invalidate
  stale approvals. A failed or canceled run does not undo completed changes.
- Support address inspection, moves, removal from state and deletion of empty
  workspaces. Keep these separate from [destroying infrastructure](tui.md#state).

## Configuration

**Explicit flags override environment variables, which override YAML and
then built-in defaults.** Merge per key. Startup intent (`--all` and
`--resume`) belongs to the invocation.

Example `~/.config/terrafin/config.yaml`

```yaml
max-parallel: 4
lock-timeout: 30s
log-retention-days: 30
```

| YAML | Environment | Flag | Default |
| --- | --- | --- | --- |
| `max-parallel` | `TERRAFIN_MAX_PARALLEL` | `--max-parallel` | 4 simultaneous runs per session |
| `lock-timeout` | `TERRAFIN_LOCK_TIMEOUT` | `--lock-timeout` | 30s for a backend lock |
| `log-retention-days` | `TERRAFIN_LOG_RETENTION_DAYS` | `--log-retention-days` | 30 days since session activity |

For example, `TERRAFIN_MAX_PARALLEL=2 terrafin -a --max-parallel 3` runs
up to three jobs. Terraform's per-process `-parallelism` is independent.
A missing file uses defaults. Reject unknown or duplicate keys, non-positive
limits and malformed durations. Report the source and key without printing secrets.
Resume uses the saved settings and rejects conflicting execution flags.

## What carries over from pug

[pug v0.6.5](https://github.com/leg100/pug/blob/v0.6.5/README.md) supports
multi-selection and parallel tasks. Terrafin makes the project row an entry
point for comparing **all** its workspaces.

| Area | Scope |
| --- | --- |
| Explorer | Project tree, workspace reload, counts, filtering and selection |
| Commands | Init, upgrade, fmt, validate, workspace `.tfvars`, plans and applies |
| State | Inspect, move, forget, target and [plan a replacement](https://developer.hashicorp.com/terraform/cli/commands/taint) |
| Runs | Groups, logs, follow, cancel and retry |
| Navigation | Panel focus, contextual help and keyboard-first control |
| Later decisions | Arbitrary execution, editor integration, custom panel sizes, OpenTofu, Terragrunt and Infracost |
