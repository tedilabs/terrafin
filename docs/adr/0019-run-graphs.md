# ADR 0019 · Follow resource progress within one run

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#follow-a-run-graph)

## Context

The timeline shows how workspaces overlap. Operators also need to see
which instances are running, finished or still waiting inside one apply.
An apply can outlive the terminal, its saved plan and the checkout.

## Decision

Keep the [dependency viewer](0018-dependency-graphs.md) on `Ctrl+G`.
Open the run graph with `v` in Runs. Pin the run ID and replay
[Terraform resource events](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
in sequence. Track create and delete completions separately for replacements.
A terminal run cannot have a resource still marked running.

For changed plans, read the [JSON plan](https://developer.hashicorp.com/terraform/internals/json-format)
once locally. Keep instance addresses, action order, top-level field names
and block references. Never persist values or raw JSON in graph history.
Copy the summary to the approved apply in the same transaction and expire
each copy with its run. Event-only history remains usable if the summary
is unavailable. Viewing a graph cannot grant review or approval.

## Alternatives and consequences

Recomputing an old graph from the working tree can show unrelated code.
A live, untargeted plan may display an isolated configuration preview
when the workspace and pinned source digest match. Provisional blocks
disappear when planning ends. Block references can be incomplete and
carry no guarantee about timing or individual instance dependencies.
Reading a changed plan adds a local `terraform show -json` call. The
summary stays out of periodic snapshots.
