# Architecture decision records

[Architecture](../architecture.md) · [Terminal guide](../tui.md) · [Contributing](../../CONTRIBUTING.md)

| ADR | Accepted decision |
| --- | --- |
| [0001](0001-local-execution.md) | Run Terraform locally for each backend |
| [0002](0002-isolated-workspaces.md) | Isolate workspaces and serialize access to each state |
| [0004](0004-remote-unlock.md) | Require manual recovery for remote locks |
| [0005](0005-saved-plan-review.md) | Bind approval to one saved plan and revision |
| [0006](0006-credentials-helpers.md) | Resolve hosted credentials from the acting terminal |
| [0007](0007-state-cache.md) | Validate inventory and encrypt cached state details |
| [0008](0008-run-history.md) | Schedule runs and protect command output across terminals |
| [0009](0009-concurrent-provider-init.md) | Run independent jobs in parallel and coordinate provider installs |
| [0017](0017-transitive-dependencies.md) | Trace module and provider use through child modules |
| [0018](0018-dependency-graphs.md) | Build dependency graphs for one target |
| [0019](0019-run-graphs.md) | Replay resource events for one run |
