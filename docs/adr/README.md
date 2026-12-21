# Architecture decision records

[Architecture](../architecture.md) · [Terminal guide](../tui.md) · [Contributing](../../CONTRIBUTING.md)

These accepted decisions define how Terrafin runs and protects local work.

| ADR | Decision |
| --- | --- |
| [0001](0001-local-execution.md) | Run Terraform locally and resolve each backend's workspace identity |
| [0002](0002-isolated-workspaces.md) | Isolate workspace files and serialize jobs that share a state |
| [0004](0004-remote-unlock.md) | Recover one remote lock with explicit confirmation |
| [0005](0005-saved-plan-review.md) | Inspect and approve each saved plan once, including after restart |
| [0006](0006-credentials-helpers.md) | Resolve hosted credentials from the acting terminal |
| [0007](0007-state-cache.md) | Validate cached inventories and encrypt inspected resource details |
| [0008](0008-shared-runs.md) | Share runs, scheduling and history across terminals |
| [0009](0009-concurrent-provider-init.md) | Run independent plans and applies in parallel and coordinate provider cache writes |
| [0017](0017-transitive-dependencies.md) | Trace module and provider use through child modules |
| [0018](0018-dependency-graphs.md) | Explore dependency graphs for a selected target |
| [0019](0019-run-graphs.md) | Follow resource events within one run |
