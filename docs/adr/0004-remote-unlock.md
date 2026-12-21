# ADR 0004 · Recover one remote lock at a time

2026-12-19 · Accepted · [Index](README.md)

A timeout cannot distinguish a slow writer from an abandoned lock. Removing
a live lock risks corrupting state. Require [manual recovery](../tui.md#recover-a-remote-lock)
on one remote workspace, with a one-minute preview, explicit acknowledgement
that the writer stopped and a typed challenge.

Require an available run slot and exclusive access to the state at submission
and approval. Never queue the unlock behind another writer. Revalidate the
target, record the outcome in Runs and invalidate conflicting reviews.

- For S3, pass the exact UUID to
  [`terraform force-unlock`](https://developer.hashicorp.com/terraform/cli/commands/force-unlock).
  A lock ID from a failed run is only a hint. Terraform can release one
  lock and fail on the other when both S3 and DynamoDB locking are enabled.
  Require reconciliation after a failed dual unlock.
- For hosted state, recheck Local mode, permanent workspace ID, user holding
  the lock, reason, state version and permission to force unlock. Send the
  request to that ID. The server can reuse `organization/workspace` across
  locks, so other writers must remain paused through the final request.

Releasing a lock leaves upload recovery open. Preserve recovery files and
never repeat the interrupted operation automatically.
