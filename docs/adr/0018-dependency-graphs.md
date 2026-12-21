# ADR 0018 · Explore dependencies from the selected target

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#explore-graphs)

Identical declarations can produce different instances and read different
states. Keep four views of the highlighted target separate from
[run progress](0019-run-graphs.md).

| Graph | Evidence and limits |
| --- | --- |
| Links | Resolve reachable `terraform_remote_state` and `tfe_outputs` calls in the loaded scope and local previews. A pending plan can supply observations from prior state |
| Resources | Run [`terraform graph`](https://developer.hashicorp.com/terraform/cli/commands/graph) against an empty local backend in a private copy. Keep the workspace and pass its variable file when supported. Init may contact registries |
| Modules | Follow [local and installed calls](0017-transitive-dependencies.md), including modules without resources |
| Plan | Combine `terraform graph -plan=…` with the verified pending plan's JSON. Follow intermediate nodes to the next changed instance. Reading the plan can contact the original backend |

Match state links by canonical local path, S3 endpoint and object, or hosted
server, organization and full workspace name. Resolve provider aliases along
each path. Leave uncertain references unresolved.

Validate scope and review identity before and after each read. Parse DOT
locally and return metadata without raw JSON or values. Graphs cannot
predict execution order or grant inspection rights.
