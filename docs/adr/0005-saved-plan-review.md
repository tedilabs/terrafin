# ADR 0005 · Approve individual saved plans once

2026-12-19 · Accepted · [Index](README.md)

A group can mix routine updates and destructive changes. Blanket approval
hides the difference, and replanning can change the effects. Bind approval
to each saved file and target for one use within one hour.

1. Keep changed plans in [private directories](0002-isolated-workspaces.md).
   [Comparison](../tui.md#compare-and-apply) starts empty. The approving
   connection must inspect the same revision. Require the exact
   `<project>/<workspace>` for each Destroy plan, including targeted
   destroys. The comparison flow shows deletion and state removal warnings
   before final approval. [Quick apply](../tui.md#quick-apply) binds one
   explicit keystroke to the highlighted Plan ID and revision. It skips
   the review UI even for deletions, but still calls inspection and rejects
   any revision mismatch or confirmation challenge.
2. Check the entire selection against source, environment, hosted credentials
   and saved files. Verify each local workspace, state path and content
   digest across planning and approval. Treat absent state and an empty
   lock-created file as equivalent.
3. Recheck identity and expiry under the scheduler lock. Consume the reviews
   and enqueue linked applies in one transaction. A stale member rejects
   the request.
4. Each worker rechecks the target, inputs, CLI version, deadline, file and
   local state digest. A write invalidates competing reviews. Terraform can
   still reject a stale plan. Applies succeed or fail independently without
   automatic rollback.

## Targeted plans

[Addresses from State or a pending plan](../tui.md#target-individual-instances)
become `-target` arguments, including both ends of a selected move.
Reuse requires the same workspace, operation and exact address set.
Editing the saved file would bypass Terraform's dependency choices.
Show additional changes and apply the complete reviewed plan.

`-replace` plans the whole workspace. A move can cause Terraform to ignore
a replacement request. Verify a create and delete at every requested
address before offering approval, including on reopen.

## Recovery after restart

Journal the plan digest, CLI version and applicable local state digest.
Bind them to the job, counts, deadline, environment and hosted credential
fingerprint. Keep rendered plans and raw credentials out of history.

After a [restart](0008-run-history.md), restore only intact, unconsumed plans
with their original deadlines. Revalidate the checkout, credentials, CLI
and target on first inspection. Rendering the same file again costs a read
and keeps inspection rights local to the connection. State previews expire.
