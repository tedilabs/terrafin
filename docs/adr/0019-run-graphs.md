# ADR 0019 · Follow resource progress within one run

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#follow-a-run-graph)

An apply can outlive its plan file and checkout. Rebuilding a historical
graph from current files could display unrelated code. Pin the run ID and
replay [Terraform resource events](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
in sequence, including after resume.

For changed plans, read the [JSON plan](https://developer.hashicorp.com/terraform/internals/json-format)
with `terraform show -json`. Retain instance addresses, actions, changed
top-level field names and block references. Keep values and raw JSON out
of history. Copy the summary when enqueuing the approved apply in the same
transaction. Fetch it separately from periodic snapshots. If the additional
CLI read fails, retain event-only progress.

A running untargeted plan may show a provisional configuration when the
workspace and source digest match. Remove that preview once planning ends.
Track creation and deletion separately for replacements. An ended run
cannot leave a resource marked running. Block references can be incomplete
and do not guarantee timing or dependencies between instances.

Keep [dependency exploration](0018-dependency-graphs.md) separate. Neither
viewer counts as inspecting a plan for approval.
