# Architecture decision records

[Product design](../design.md) · [Architecture](../architecture.md) · [Verification](../verification.md)

| ADR | Decision | Status |
| --- | --- | --- |
| [0001](0001-local-execution.md) | Run Terraform locally with local, S3 or HCP Terraform and TFE state | Accepted |
| [0002](0002-isolated-workspaces.md) | Isolate working directories and coordinate by physical state | Accepted |
| [0003](0003-session-daemon.md) | Let a local daemon own sessions, scheduling and history | Partly superseded by [0008](0008-shared-runs.md) |
| [0004](0004-remote-unlock.md) | Treat remote unlock as an explicit recovery operation | Accepted |
| [0005](0005-saved-plan-review.md) | Approve individual saved plans once | Accepted |
| [0006](0006-credentials-helpers.md) | Resolve hosted credentials with the terminal's Terraform helper | Accepted |
| [0007](0007-state-cache.md) | Cache workspace inventories and encrypt resource details with an OS-managed key | Accepted |
| [0008](0008-shared-runs.md) | Share runs across terminals and archive completed work after 12 hours by default | Accepted |
| [0009](0009-concurrent-provider-init.md) | Initialize independent workspaces in parallel and coordinate shared cache writes | Accepted |
| [0010](0010-module-inventory.md) | Group direct module declarations and list every workspace of the declaring projects | Partly superseded by [0017](0017-transitive-dependencies.md) |
| [0011](0011-terminal-shortcuts.md) | Reserve movement for navigation and use explicit commands for state recovery | Partly superseded by [0015](0015-explorer-actions.md) |
| [0012](0012-daemon-upgrades.md) | Offer to restart older daemons when the shared queue is idle | Partly superseded by [0013](0013-recover-saved-plans.md) |
| [0013](0013-recover-saved-plans.md) | Hand off intact saved plans without transferring approval rights | Accepted |
| [0014](0014-forced-restarts.md) | Show shutdown blockers and require explicit confirmation to force a daemon restart | Accepted |
| [0015](0015-explorer-actions.md) | Target the highlighted explorer node independently of list selections | Accepted |
| [0016](0016-provider-inventory.md) | Group provider requirements and compare per-project lock selections | Partly superseded by [0017](0017-transitive-dependencies.md) |
| [0017](0017-transitive-dependencies.md) | Trace modules and providers through local and installed child modules | Accepted |
| [0018](0018-dependency-graphs.md) | Explore four target-specific graphs with a read-only keyboard viewer | Accepted |
| [0019](0019-run-graphs.md) | Replay plan and apply progress from resource events and reviewed changes | Accepted |

Accepted records define agreed constraints. Proposed records describe choices
to validate during development. Implementation status belongs in the release
notes and verification guide. Mark superseded decisions and link to their
replacements without reusing numbers.
