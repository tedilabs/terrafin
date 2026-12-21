# ADR 0014 · Show shutdown blockers and confirm forced restarts

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#force-a-restart)

## Context

An older daemon may wait for every review to expire before its idle timer
starts. Reconnecting to request status can keep that timer from starting.
An operator waiting for an upgrade needs to identify the blockers, decide
whether to return to Runs and have a way out of an indefinite wait.

## Decision

- Keep the default choice and graceful path from [ADR 0012](0012-daemon-upgrades.md).
  Show executing, canceling and queued runs, followed by reviews that
  cannot be handed off. Count [recoverable plans](0013-recover-saved-plans.md)
  separately. Refresh the private journal with a [read-only SQLite URI](https://www.sqlite.org/uri.html)
  once a second without opening a daemon connection.
- Make force a separate, typed decision available before and during the
  wait. Display the consequences. Reject pasted input. Clear confirmation
  when blockers change or the status check fails. Never escalate on a timer.
- Record the socket identity and same-user process ID at the successful
  handshake. Use [local peer credentials on macOS](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/un.h)
  and [SO_PEERCRED on Linux](https://man7.org/linux/man-pages/man7/unix.7.html).
  Under the launch lock, require an existing daemon owner and the same
  socket and peer. Recheck the run selection and revisions. Refuse a
  missing identity, replacement daemon or stale confirmation.
- [Stop only that process](https://pkg.go.dev/os#Process.Kill). Wait for the
  ownership lock to be released. Let normal startup reclaim the socket and
  reconcile the journal. Never kill a process group or release a backend lock.

## Consequences

The same path works with compatible protocol 2 daemons that predate
restart requests. A journal check cannot freeze other terminals or a
running provider. A job can change between the last read and termination.
Other terminals lose their connections, queued work is canceled, and
unrecoverable reviews expire. A Terraform child may still own a lock or
write state. Preserve evidence and require [operator reconciliation](../tui.md#reconcile-an-interrupted-run)
for uncertain writes.
