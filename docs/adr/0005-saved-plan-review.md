# ADR 0005 · Approve individual saved plans once

2026-12-19 · Accepted · [Index](README.md)

A group can contain both routine updates and destructive changes. Blanket
approval hides those differences. Replanning during apply could also change
the reviewed effects. Bind each approval to the exact saved file and target.

1. Keep changed plans for one hour in their [private directories](0002-isolated-workspaces.md).
   Clean plans need no approval. Count forgotten bindings separately from
   destroyed objects. A plan with no resource actions can still change state.
2. Start [comparison](../tui.md#compare-and-apply) with nothing included.
   Require the approving connection to inspect the same run revision.
   Require a typed challenge for each destroy plan and any plan that
   deletes objects or forgets bindings.
3. Check the entire selection against the current source, environment,
   hosted credentials and saved files. For local state, verify the workspace,
   state path and content digest captured across planning. An absent state
   and an empty lock-created file are equivalent. Recheck identity and expiry
   under the scheduler lock. Consume the reviews and enqueue their linked
   applies in one transaction. A stale member rejects the whole request.
4. Before each apply, check the target, inputs, CLI version, deadline,
   saved file and local state digest again. A write invalidates competing
   reviews for that state. Terraform can still reject a stale plan. Each
   apply has its own outcome and the group has no automatic rollback.

## Targeted plans

[Picking addresses](../tui.md#target-individual-instances) from state or a
plan selects inputs to `terraform plan -target`. Editing a saved plan would
bypass Terraform's dependency choices. Reuse requires the same workspace,
operation and exact address set. Apply always uses the reviewed file, including
any additional changes. A change list alone never satisfies inspection.

A forced replacement (`-replace`) plans the full workspace. Show changes
outside the selected addresses for both operations and distinguish the
scope at approval. A move can cause Terraform to ignore a replacement
request. Verify both a create and a delete at every requested address
in the saved plan before offering replacement approval, including on reopen.

## Recovery after restart

Record the plan digest, CLI version and local state digest when applicable.
Bind them to the job, counts, deadline, environment and hosted credential
fingerprint.
Keep rendered plans and raw credentials out of the journal.

Restore only intact, unconsumed plans within their original deadline. On
first inspection, revalidate the checkout, inputs, credentials, CLI and
target before rendering the same file again. This costs an extra read
but lets a [daemon restart](0008-shared-runs.md) preserve plans without
transferring inspection rights. In-memory state previews expire on restart.
