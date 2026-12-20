# ADR 0004 · Recover one remote lock at a time

2026-12-19 · Accepted · [Index](README.md)

## Context

A failed remote state upload or an interrupted Terraform process can leave a
lock behind. Removing a live writer's lock can corrupt state. The operator
must first verify the owner has stopped, check any recovery state and inspect
the latest backend version. Lock age alone cannot establish that a writer
has stopped.

## Decision

Expose [`:unlock`](0011-terminal-shortcuts.md) only for a single remote
workspace. Display the backend, complete
target, lock ID and available holder information. Refuse local files, groups,
active Terrafin jobs for that state, unknown mappings and unverified server
execution modes. Enforce the checks again in the daemon.

1. Request the exact lock identifier and explicit acknowledgement that the
   owner stopped and the latest state is safe. A failed S3 run may suggest
   the nonce in its lock acquisition diagnostic for the same workspace.
   The operator still verifies it. Show a distinct final action.
2. Revalidate the target under the scheduler's exclusive state key. Reject a
   changed target or lock. Never queue an unlock to run later behind a writer.
3. Use [Terraform force-unlock](https://developer.hashicorp.com/terraform/cli/commands/force-unlock)
   with an argument array for S3. Terraform checks the lock ID. Never delete
   lock files directly or disable ordinary locking. For a backend configured
   with both an S3 lockfile and a DynamoDB table, show both and warn that
   release can be partial. [Terraform checks each store independently](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/backend/remote-state/s3/client.go).
   If the CLI fails during a dual unlock, require reconciliation before
   resuming normal work on this state.
4. For HCP and TFE, resolve the Local workspace again and compare the immutable
   ID, user holding the lock, reason, state version and permissions. Send the
   [force-unlock action](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces)
   to the verified ID. The [cloud implementation](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/cloud/state.go)
   uses `organization/workspace` as a force-unlock ID. It can be reused across
   locks. Explain the residual race even after revalidation.
5. Record the attempt and outcome in Runs. Invalidate affected plans and
   never retry the interrupted operation automatically.

## Alternatives and consequences

Automatic unlock after a timeout would treat a slow writer as an abandoned one.
A generic shell prompt loses target and audit guarantees. Explicit confirmation
costs a few keystrokes and still requires coordination with external operators.
An unlock does not settle a failed state upload. Preserve recovery files.
