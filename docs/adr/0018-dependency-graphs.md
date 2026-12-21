# ADR 0018 · Explore dependencies from the selected target

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#explore-graphs)

## Context

A resource can read a remote state object whose location varies with a
workspace input. Terraform can emit the same dependency diagram for two
workspaces that read different objects. A module declaration can also
produce zero instances or several independent copies. Operators need to
distinguish these relationships before deciding what to review.

## Decision

Open the viewer with `Ctrl+G` on the highlighted target. Preserve the caller's
pane, marks, filters and review choices. Inside the viewer, `Tab` and
`Shift+Tab` cycle through applicable graphs. `v` changes the presentation
between one hop and the complete node list. Keep `g` for movement, `/` for
literal filtering and shifted letters for sorting, following
[ADR 0011](0011-terminal-shortcuts.md). No graph command is registered.

Use four sources of evidence.

| Graph | Source | Node identity | Direction |
| --- | --- | --- | --- |
| Links | References in reachable configuration and optional prior state from the selected plan | Project and full workspace name, or a reference scoped to its reader | State source → consumer |
| Resources | [Terraform graph](https://developer.hashicorp.com/terraform/cli/commands/graph) in an isolated copy | Configuration block address with module path | Prerequisite → consumer |
| Modules | [Local and installed calls](0017-transitive-dependencies.md) | Declaring project and full call path | Parent → child |
| Plan | `terraform graph -plan=…` and the matching [JSON plan](https://developer.hashicorp.com/terraform/internals/json-format) | Changed instance address, including indexes | Prerequisite → dependent operation |

### Match workspaces conservatively

Index loaded targets and local previews. For local state compare canonical
paths. For S3 compare endpoint namespace, bucket and effective key, including
the named workspace prefix. For hosted targets require a resolved server
identity and match host, organization and full server name. Never match
by the shortened label alone. Preserve unresolved, ambiguous and external
references. Limit reverse lookup to the connected component in scope.

Resolve the provider for each `tfe_outputs` reader along its module call
path. Follow the [provider map](https://developer.hashicorp.com/terraform/language/meta-arguments/providers)
from the child's configuration name to the parent's provider or alias.
Keep calls to the same module separate. An unknown host leaves an
unresolved reference even if a default server has a workspace of that name.

A declaration shows a possible read through `terraform_remote_state` or
`tfe_outputs`. After displaying a saved plan, Links can also show built-in
remote state readers found in that plan's prior state. Keep both sources
of evidence. A past read cannot guarantee the next destination.

### Protect execution and review boundaries

The terminal requests one graph at a time. The daemon validates the target
in the caller's scope before and after the read. Switching tabs or closing
the viewer cancels outstanding graph work for that connection. Graph reads
share the probe limit and leave the run queue and journal alone.

Plain `terraform graph` can read a backend. Replace the backend only in
the staged copy for Resources and point both local state paths at private,
empty locations. Keep the workspace name, caller's Terraform selection
and supported variable file arguments. Initialization may contact module
and provider registries. Show a notice for unsupported variable file flags.

For Plan, validate the exact pending review and saved artifacts in the
daemon. Derive the plan path there. The CLI may use the original backend.
Project the operation graph through intermediate nodes to the next changed
instance. Include isolated changes. Send only graph metadata to the
terminal. Keep raw plan JSON, input values, outputs and backend arguments
out of the viewer and journal. Never call the review inspection operation,
extend a deadline or grant approval. Discard cached plan evidence when
the review becomes invalid.

## Alternatives

The [renderer experiments](../graph-options.html) found version and label
differences in Mermaid output. Some renderers dropped dotted names. DOT
worked on every tested CLI. Parse it in Go and use the existing terminal
renderer for selectable nodes, narrow screens and long addresses. This
keeps the runtime independent of a browser, Graphviz and Mermaid.

## Consequences

Diagrams show direct relationships within their stated scope. They cannot
predict a total execution order or schedule downstream applies. The list
provides access to disconnected nodes and the details pane preserves full
identifiers. Missing packages, unloaded remote projects and expressions
that require runtime evaluation can limit coverage. The operator can
refresh a graph or reopen it after loading more projects.
