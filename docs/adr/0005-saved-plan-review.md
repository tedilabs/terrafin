# ADR 0005 · Approve individual saved plans once

2026-12-19 · Accepted · [Index](README.md)

> [ADR 0008](0008-shared-runs.md) proposes replacing the controller requirement with inspection by the approving connection.

## Context

A project can have four valid plans, each with a different risk. An operator
may want to apply two now and leave the rest for another terminal. A change
to an output can yield zero resource counts. A [removed block](https://developer.hashicorp.com/terraform/language/block/removed)
can drop a binding while keeping the remote object alive. A count of zero
deletions alone cannot establish that a plan is safe.

## Decision

1. Give each workspace a distinct plan run. Read Terraform's
   [machine-readable UI](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
   and detailed exit status. Reject incomplete, malformed or incompatible
   plan output. Count `remove` events separately as `forget`.
2. Keep changed plans for up to one hour in private working directories.
   Present `terraform show` for the exact saved file. Clean runs have
   nothing to approve. Start each comparison with no plans included.
3. Require inspection by the controlling connection before inclusion.
   Require a typed confirmation for each destroy plan or any plan with
   deletions or forgotten bindings. Show a final list of just the included
   plans, with the full state locations and combined counts.
4. Validate the whole approval request before queueing. Link each new
   apply to its parent plan. Consume the review once. Check expiry again
   when the job starts, along with target identity, source, environment,
   Terraform version and saved plan digest. A write invalidates competing
   reviews and cached state for the same target across sessions.
5. Keep binding edits, empty workspace deletion and [manual unlock](0004-remote-unlock.md)
   separate from plan groups. Each requires an individual preview. A state
   mutation preview lasts ten minutes, or one minute for unlock.

## Alternatives and consequences

Applying a project with one blanket approval obscures which workspaces the
operator inspected. Replanning inside apply could change the reviewed
effects. Per-plan checks add an inspection step for every target and occupy
disk while waiting. The benefit is a durable link from each write to the
exact attempt that authorized it. No rollback spans the group. After a
failure, reconcile the affected workspace and prepare a new review.
