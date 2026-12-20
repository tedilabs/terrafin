# ADR 0003 · A local daemon owns sessions and runs

2026-12-19 · Accepted · [Index](README.md)

> [ADR 0008](0008-shared-runs.md) supersedes session selection and controller ownership. The daemon now owns one shared run history.

## Context

Apply and log collection should continue after closing a terminal. A second
terminal needs its own history while sharing concurrency control. Borrow
[Herdr Core's](https://herdr.dev/core/) separation of UI and process lifetime.

## Decision

Ship one Go executable with separate TUI and background processes on macOS
and Linux. A daemon per OS user coordinates all sessions.

- Connect through a private Unix socket. On startup take a launch lock and
  recheck before spawning a detached daemon. Separate it from the controlling
  terminal, standard streams and process group. Refuse unsafe socket paths
  and incompatible protocol versions.
- Start a new session unless the user opens the resume picker. One terminal
  controls a session. Concurrent viewers stay read-only until they explicitly
  claim a vacant controller role for their attached session. The core checks
  vacancy and grants control under the same lock. Clear prior inspection
  records on transfer. The new controller uses its own environment for new
  requests. Other sessions operate independently.
- Continue submitted jobs and logging after disconnect. Pending reviews
  never approve themselves. The daemon may exit when no clients, pending
  jobs or valid plans remain.
- Only the core writes sessions, groups, runs and events to SQLite.
  Commit related changes in [one transaction](https://www.sqlite.org/atomiccommit.html).
  Persist the approval outcome through a link to the parent run.
  Keep the review body and execution environment in memory and store
  plan files and recovery data separately.

## Alternatives and consequences

Running Terraform directly under the TUI ties execution to terminal failure.
A separate daemon per session would require additional cross-session locking.
Sharing a daemon requires [isolation of credentials and recovery](../architecture.md).

The guarantee is survival of **UI detachment**. After reboot, OS logout or
daemon failure, restore history. Never infer success or automatically replay
an unfinished apply.
