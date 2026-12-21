# ADR 0008 · Share runs across terminals and archive completed work

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#open-shared-runs)

A Terraform job can outlive its terminal. Separate client queues would
lose sight of cross-checkout conflicts and make approvals hard to find.
One daemon per OS user and state directory owns the queue, history and
[run limit](../tui.md#change-the-run-limit). Every attached terminal can
follow and act on shared runs.

- Give each run a stable ID. Use the first ID as the group number. Link
  retries and applies to their parent. Check for an active retry, pending
  review or unresolved descendant under the scheduler lock before retrying.
- Keep each client's catalog, credentials, inspection rights and state
  results separate. Submitted jobs retain the environment needed to finish
  after detach. Opening a log needs no checkout. Approval requires
  [fresh inspection](0005-saved-plan-review.md) by the acting connection.
- Record work before dispatch and keep selected events in SQLite. Resolve
  links before paging the archive. [Archive and retention](../architecture.md#archive-and-retention)
  follow settlement, so open reviews and unresolved writes remain visible.

## Daemon lifetime

Exit after 30 idle seconds without clients, tasks or reviews. An explicit
[restart](../tui.md#restart-an-older-daemon) can skip the delay and hand
off recoverable plans. It waits for other terminals, active and queued jobs
and in-memory previews. Poll the journal read-only to display blockers
without keeping a connection open.

Force requires a separate typed confirmation. Under the launch lock, verify
the original socket, same-user peer process, daemon ownership and displayed
blockers. Stop only that daemon and wait for its ownership lock to release.
A Terraform child may keep writing. Preserve evidence and require
[reconciliation](../tui.md#reconcile-an-interrupted-run) for uncertain work.
