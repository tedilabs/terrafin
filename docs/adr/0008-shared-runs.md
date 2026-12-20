# ADR 0008 · Share runs across terminals and archive completed work

2026-12-20 · Accepted 2026-12-21 · [Index](README.md) · [Product workflow](../design.md#shared-runs-and-automatic-archiving)

## Context

The daemon can keep a job running after its terminal closes. Before this change another
terminal started with an empty run list. A state conflict could therefore
reject an entire project plan while the run that explained it was visible
only in a different session. [PR #76](https://github.com/tedilabs/terrafin/pull/76)
corrected a false block from interrupted inspections. Operators still need
to find a genuine interrupted write from any terminal.

## Decision

Keep one daemon and one durable run history per local OS user and state
directory. Every terminal can monitor and act on that history. Remove
the session picker and controller role. This replaces
the session ownership rules in [ADR 0003](0003-session-daemon.md),
the scope of the run limit in [ADR 0002](0002-isolated-workspaces.md#scheduling)
and the controller requirement in [ADR 0005](0005-saved-plan-review.md).

| Owner | Data and responsibilities |
| --- | --- |
| Daemon | Stable run and group IDs, sanitized events, links, queue, state exclusions, reviews, checks, archive times and retention |
| Terminal connection | Discovery root and catalog, credentials, inventory access and the plans inspected on this connection |
| TUI | Focus, selected IDs, command input, confirmations, marks, filters, timeline and log position |

A new connection receives the same active runs regardless of its directory.
Page archived results and logs on demand. Use a consistent snapshot revision
for changes to the list and the existing event sequence for log tails.
Discard connection state on detach. Keep the execution inputs of submitted
jobs in memory only for as long as they are needed. The existing idle exit
rule still applies. No scheduler or timer needs to run while the daemon is off.

### Coordinate actions from several terminals

- Enforce one shared limit of **10** by default across all roots. Use the
  starting terminal's configured limit when launching the daemon. A joining
  terminal displays the effective limit and any difference from its request.
  Joining cannot raise it. Confirm `:parallel N` against the current value
  before changing it for everyone until daemon exit. Reducing the limit
  leaves running jobs alone. Preserve per-state order, project exclusions
  and Terraform's own locking. Inventory probes keep their separate limit.
- Require the selected run ID, expected state and run revision on a mutation.
  Bind the confirmation to the full target and action. Under the scheduler
  lock, check the whole request and durably record the transition once.
  A repeated request ID with the same intent returns its prior result.
  Reject a changed payload or stale selection and refresh the affected row.
  A stale cancel cannot interrupt a job that has since started.
- Any terminal may inspect a pending plan. Only a connection that inspected
  that exact plan can approve it. Recheck expiry, digest, source, target,
  execution mode and the acting terminal's environment and credentials.
  If the credentials or inputs changed, require a new plan and review.
  Keep the existing typed challenges. Consume the approval and create
  its apply in one transaction. If a second terminal races to approve,
  show the existing apply. A conflict in a batch queues no subset.
- Viewing a log never authorizes Terraform execution. Require an explicit
  choice of the recorded root before loading a target outside the current
  catalog. Revalidate it with the acting terminal's credentials. A missing
  root leaves history accessible. Never inherit another terminal's helper
  token, decrypted details or completed confirmation. Preserve the
  [manual unlock checks](0004-remote-unlock.md) and [cache boundaries](0007-state-cache.md).

### Keep archiving separate from the result

Capture the [archive delay](../design.md#archive-delay) and log
retention on submission. Preserve `ended_at` for execution timing. Record
`settled_at` when the run has finished and no review or recovery decision
remains. For ordinary completions both times are equal.

- Leave `archived_at` empty for live jobs, pending reviews, unresolved
  outcomes and runs with automatic archiving disabled.
- On a daemon tick and before the first snapshot after startup, archive
  eligible runs once when `now >= settled_at + archive_after`. Store that
  due time in UTC, including when the daemon was offline. Reopening logs
  or moving the clock back cannot undo the transition. Validate archive
  membership on the daemon before accepting an action from a stale view.
- Archiving changes list membership only. Preserve the result, links,
  event sequence, approval expiry, recovery files and state exclusion rules.
  A retry is a new run with its own timer.
- Apply log retention from settlement, independently of archive time.
  Preserve a group and its plan, apply and retry links while any linked run
  remains active, needs attention or is still within retention. Keep backup
  and recovery files under the [existing storage rules](../architecture.md#storage).

### Keep Quick Filter, search and sorting independent

Use the same [Quick Filter](../design.md#quick-filter-in-runs) row under
the Runs header in the table and timeline. Each terminal chooses one
scope, any combination of statuses, one optional activity interval and
any combination of actions. Match any choice within a group and require
all groups and the literal search to match. OPEN is the default. Every
status and action is eligible until the operator narrows that group.
ISSUES includes archived failures when the scope permits them.

Measure age from settlement or, if still awaiting a decision, the end
of execution. Fall back to start or submission. Queued, running and
canceling jobs are current. Automatic archiving and reading a log never
refresh activity. Time filters affect visibility only. They cannot approve
a plan, release a lock or dismiss an unresolved write.

Send every open run for global counts and recovery. Filter archived runs
before sorting, paging and collecting timeline groups. Cache the result
until the next matching row leaves the interval or the query or history
changes. Check that deadline on the normal poll so an idle daemon does
not return an expired page. The TUI checks its own row deadline as well.

Start the fixed bottom bar with the view and its scope. Show the client
build beside `terrafin` at the top. Put global counts and the effective
limit on the right of the bottom bar and the command prompt and
shortcuts above it. Use `4`–`6` for scope, `7`–`9` for status, `w` for time
and `x` for actions. Pressing `0` in the list restores the defaults and
preserves the text query and sort. A picker owns its shortcuts until
accepted or canceled. Never interpret typed or pasted text as a shortcut.
Reserve Shift + letter shortcuts for column sorting. Keep log search
independent of row selection.

### Upgrade existing histories

1. Bump the daemon protocol. Refuse an incompatible connection and let the
   old daemon finish its jobs and reviews before upgrading. Never start
   two schedulers on one history or stop a writer to migrate it.
2. With exclusive daemon ownership, take a consistent private SQLite backup
   including committed changes in the write-ahead log. Recover interrupted
   work using the original directory names. Keep the existing rules for
   unfinished jobs, expiring reviews and [uncertain writes](../architecture.md#cancellation-and-interrupted-work).
3. Within one migration transaction, map each legacy `(session, run)` to a
   distinct, never reused run number. Assign in submission order with the
   old session and run IDs breaking ties. Map groups within their original
   session. Translate parent, retry and event references. Preserve sequence
   numbers, log text, original timestamps and private file paths. Keep the
   old ID mapping for interpreting historical log text.
4. Import finished runs using their final decision time where available.
   If that time is ambiguous, start the clock at migration. Use the configured
   archive delay. Preserve the retention deadline calculated from each
   original session's activity and retention setting. Never prune during
   migration. Keep unresolved work protected until reconciliation.
5. Check counts, unique IDs, links and event ownership before committing
   the schema version. On failure roll back and refuse new work. Reopening
   a migrated database must never renumber runs or duplicate events. An
   older binary must reject the new schema. Restore the backup only before
   accepting new work or after reconciling subsequent activity.

## Alternatives and consequences

A global read-only dashboard would still require finding a controller to
act on an incident. A single shared explorer would let a directory change
in one terminal redirect another operator's selection. Separate explorers
let two terminals work in different checkouts while sharing the same queue.

Replacing a result with an `archived` status would make an older failed
plan indistinguishable from a successful one in searches. A separate
timestamp keeps both the outcome and the time it left the main view.

Anyone using this OS account can see activity across its projects. Paths
and resource addresses can identify infrastructure. Keep owner-only storage
and redacted logs. Separate OS accounts remain the isolation boundary.
One global limit can make a large project wait behind other work, but
opening extra terminals can no longer multiply the execution limit.

## Acceptance checks

| Scenario | Expected result |
| --- | --- |
| Start plans in A, detach, open B in a different repository | B shows the same IDs and log tails. Its explorer stays in B. A missing checkout permits log access. |
| Both terminals request ten runs | At most ten execute across the daemon. Independent states overlap. The same state stays serialized. |
| Two clients confirm the same plan or cancel a changing row | One apply at most. A stale cancellation sends no interrupt. Changing credentials requires a new review and a valid plan. |
| A project contains a genuine check and a past interrupted inspection | Only the check blocks submission. The message identifies the run across projects. No partial group starts. |
| Advance a test clock from 11h59m59s to 12h after completion | The finished run moves exactly once. A new review, a running job and an unresolved write remain visible. Test expiry and acknowledgement separately. |
| Search for `/failed` with a recent and an archived failure | OPEN shows the recent row. Pressing `6` shows the archived row and `4` shows both. The query and sort order survive both switches. |
| Select ARCHIVED, ISSUES, 1h and Apply | Find matching failures beyond the first page. Remove a row at the one-hour mark even when no other run changes. |
| Toggle ACTIVE and REVIEW, type `/dev`, sort by `I` and press `0` | Both statuses match before reset. After reset OPEN retains `/dev` and the chosen sort. |
| Search for `/archived` and `/#56` | Both are literal searches. Neither the text nor the digits change the Quick Filter in either layout. A second terminal stays unchanged. |
| Select filters in an 80-column terminal with color disabled | All four groups and the reset key fit on one line. Brackets mark each selection. Shift + letter shortcuts never switch filters. |
| Change the delay or close every terminal overnight | Existing runs keep their delay. Catch up on restart. Verify disabled archiving and independent retention. |
| Two old sessions both contain run #1 and linked retries | New IDs are unique. Counts and log ownership survive restart. A forced migration failure leaves the old history readable. |
