# ADR 0012 · Restart an older daemon when idle

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#restart-an-older-daemon)

> [ADR 0013](0013-recover-saved-plans.md) allows a confirmed restart to hand off saved plans.
> [ADR 0014](0014-forced-restarts.md) adds an explicit force option to the startup and waiting screens.

## Context

Installing a new executable leaves the previous daemon serving all
terminals. Its protocol can still be compatible while it lacks fixes in
the current client. The daemon owns [queued work and pending reviews](0008-shared-runs.md).
Stopping it during an apply can leave an uncertain write.

## Decision

Return build metadata in the protocol 2 greeting. Before requesting a
catalog, offer **Keep running** by default and **Restart** by explicit
confirmation. Preserve the protocol check for incompatible daemons.

| Pair of builds | When to offer a restart |
| --- | --- |
| Releases with or without a leading `v` | The daemon has lower semantic version precedence. Prereleases sort before the final release. Ignore build metadata. |
| Different `dev-` labels | Both Git commit timestamps are known and the client's is later. Hashes have no chronological ordering. |
| Empty protocol 2 greeting | This daemon predates build reporting. Show a legacy label and use its normal idle exit. |
| Equal, newer, mixed or otherwise incomparable versions | Keep the connection without prompting. |

On confirmation, request an early idle exit from the connected daemon
and detach the startup connection. The daemon continues accepting clients.
It checks for zero connections, tasks and reviews before it can exit.
Only the grace period changes. The original protocol 2 daemon receives
no new operation and exits after its usual idle period.

Wait for the socket to disappear or be replaced without holding the launch
lock. This lets another terminal finish a review. Serialize the final
shutdown with connection attempts and keep the daemon lock until the
databases close. Reuse normal startup to join a replacement or start one
copy of the installed executable, then send the original startup request.

## Alternatives and consequences

Restarting on every build mismatch could downgrade a newer daemon.
Signaling a PID could interrupt another terminal's work. Waiting for idle
keeps jobs, saved plans and logs under one owner's control. A terminal
or review can delay the upgrade. The operator can leave the wait to
handle a review, and normal review expiry still applies. The new daemon
gets its initial run limit from the terminal that starts it.
