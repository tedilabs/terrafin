# ADR 0013 · Recover saved plans after daemon replacement

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#restart-an-older-daemon)

## Context

Terraform has finished when a plan enters review. Waiting for an operator
to approve or discard every saved plan can delay an [upgrade](0012-daemon-upgrades.md)
for an hour. A plan file alone cannot establish its original execution
environment, target, deadline or identity.

## Decision

1. Keep the private plan and its isolated working directory. In the same
   transaction that marks a run ready, record the file digest, Terraform
   version and a combined digest binding the job, source, counts, deadline,
   file, version, environment and hosted credential fingerprint. Keep
   rendered text, raw environment and credentials out of the journal.
2. A requested restart waits for other terminals, queued, running and
   canceling work and in-memory state previews. It can hand off saved
   plan, destroy, refresh and replacement reviews. A normal detach keeps
   the daemon available to enforce expiry.
3. On startup restore only unconsumed pending plans with an intact file
   and time remaining. Expire missing, modified, legacy and overdue plans
   individually. No Terraform command runs during recovery. If the daemon
   was offline at expiry, clean up on the next startup.
4. On first inspection, use that terminal's environment to revalidate the
   source, execution context, CLI and target. Render the saved file again.
   A different credential or environment cannot grant inspection rights.
   The original terminal environment can retry. Changed inputs, a changed
   file or a different Terraform version invalidate that plan.
5. Preserve [one-time approval](0005-saved-plan-review.md). Discard every
   connection's prior inspection rights. Never renew a deadline, recreate
   a plan, replay a write or automatically release a lock.

## Consequences

The first inspection takes an extra read and CLI invocation. The journal
uses optional fields in the existing run JSON. Older daemons lack the
original checks and cannot hand off their plans. A downgrade can expire
pending reviews. Recovery of a running or queued apply still follows
[interrupted work rules](../architecture.md#cancellation-and-interrupted-work).
