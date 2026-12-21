# ADR 0019 · Follow resource progress within one run

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#follow-a-run-graph)

An apply can outlive its plan file and checkout. Rebuilding from current
files could show unrelated code. Pin the run ID and replay
[Terraform resource events](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
in sequence, including after resume.

For changed plans, extract addresses, actions, changed top-level field names
and block references from [`terraform show -json`](https://developer.hashicorp.com/terraform/internals/json-format).
Omit values and raw JSON. Copy the summary in the transaction that queues
the apply. Fetch it separately from periodic snapshots. If the CLI read
fails, show events alone. [Replacement approval](0005-saved-plan-review.md#targeted-plans)
still requires JSON evidence for every requested address.

An untargeted live plan can show provisional blocks while the workspace and
source digest match. Drop them when planning ends. Track both replacement
steps and clear running indicators at completion. Block references can omit
dependencies and cannot predict timing. As with [dependency graphs](0018-dependency-graphs.md),
viewing progress grants no approval rights.
