# ADR 0004 · Recover one remote lock at a time

2026-12-19 · Accepted · [Index](README.md)

A timeout cannot prove a writer stopped. Automatic unlocking could corrupt
state. Require [manual recovery](../tui.md#recover-a-remote-lock) of one
workspace with a one-minute preview, explicit acknowledgement that the
writer stopped and a typed challenge.

Check for a free slot and exclusive state access at submission and approval.
Deferring an unlock behind a writer could release a different lock. Recheck
the target, invalidate conflicting reviews and record the outcome in Runs.

- For S3, pass the exact UUID to [`terraform force-unlock`](https://developer.hashicorp.com/terraform/cli/commands/force-unlock).
  With both S3 and DynamoDB locking, Terraform can release one lock and
  fail on the other. Reconcile any partial unlock.
- For hosted state, the server reuses `organization/workspace`. Keep writers
  paused through the request. Verify Local mode, the user holding the lock,
  reason, state version and force-unlock permission. Send the request to
  the permanent workspace ID.

Unlocking leaves upload recovery open and never retries the operation.
