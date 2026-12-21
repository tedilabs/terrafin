# ADR 0018 · Explore dependencies from the selected target

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#explore-graphs)

A declaration can yield zero or many instances. Two workspaces can share
the same configuration and read different states. Keep four views of the
highlighted target separate from [run progress](0019-run-graphs.md).

| Graph | Evidence | Direction |
| --- | --- | --- |
| Links | Reachable `terraform_remote_state` and `tfe_outputs` declarations, plus available prior-state evidence from a saved plan | State source → consumer |
| Resources | [`terraform graph`](https://developer.hashicorp.com/terraform/cli/commands/graph) in an isolated copy | Required configuration block → dependent block |
| Modules | [Local and installed calls](0017-transitive-dependencies.md) | Parent → child call |
| Plan | `terraform graph -plan=…` and the matching JSON plan | Prerequisite → dependent changed instance |

For Links, match canonical local paths, S3 endpoint and object identities,
or hosted server, organization and full workspace names. Resolve provider
aliases along each module path. Leave uncertain references unresolved.
Limit the graph to connections in the loaded scope and local previews.
An observed read describes prior state and may change on the next run.

For Resources, override the backend only in the private copy. Use empty
local state paths, keep the workspace and pass its variable file when the
CLI supports it. Initialization can contact registries. Plan uses the
verified pending file and may access its original backend. Follow edges
through intermediate nodes to the next changed instance.

Validate scope and review identity before and after each read. Parse DOT
locally so the terminal needs no external renderer. Send graph metadata
without raw plan JSON or values. Graphs neither schedule jobs nor grant
inspection rights. They cannot predict a total execution order.
