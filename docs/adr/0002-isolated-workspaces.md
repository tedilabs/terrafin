# ADR 0002 · Isolate workspaces and serialize access to each state

2026-12-19 · Accepted · [Index](README.md)

> [ADR 0008](0008-shared-runs.md) proposes replacing the per-session limit with one daemon-wide limit.

## Context

Locking a project would force `prod` to wait for `dev`. Switching the current
workspace in a shared directory risks running against the wrong target.
Even with separate environment variables, two failed uploads can write to
the same `errored.tfstate`.

## Decision

Keep one private directory per workspace plan through its apply. Serialize
access to the underlying state even if it has several names.

### Prepare a working directory

1. Record a digest of each root at group submission. Verify it against every
   staged copy and reject drift. Include uncommitted changes,
   variable files, `.terraform.lock.hcl` and relative local modules with their
   original layout. Exclude Git metadata, caches, state, backups, plans and
   Terrafin's own storage.
2. Make independent writable copies without hard links to source files.
   Start each child in the original project and use `terraform -chdir=<copy>`
   to preserve [`path.cwd`](https://developer.hashicorp.com/terraform/language/expressions/references).
   Stop if the required layout cannot be reproduced.
3. Set [`TF_WORKSPACE` and `TF_DATA_DIR`](https://developer.hashicorp.com/terraform/cli/config/environment-variables)
   per child. Exclude the caller's data directory from the source digest
   and copy. Read its workspace selection for display and deletion checks.
   Leave the original selection and the daemon's environment untouched. Keep the same absolute paths, CLI, modules and
   providers from init through [saved-plan apply](https://developer.hashicorp.com/terraform/tutorials/automation/automate-terraform).
4. Prepare with `init -input=false -lockfile=readonly`. Require explicit
   initialization for missing dependencies and an explicit upgrade for
   version changes. Coordinate [shared cache writes](0009-concurrent-provider-init.md)
   while allowing independent workspace initializations to overlap.
5. For [local state](https://developer.hashicorp.com/terraform/language/backend/local),
   resolve `path` and `workspace_dir` against the original directory. Pass
   absolute paths at init. Add an explicit local backend only in a copy of
   an implicit local configuration. Stop if the original state is ambiguous.

### Scheduling

| Scope | Identity | Rule |
| --- | --- | --- |
| Local | Canonical original state file | One writer per file |
| S3 | Bucket and resolved object key | One writer per object |
| HCP and TFE | Canonical server host and permanent workspace ID | Coordinate aliases and checkouts |
| Project | Canonical source path | Explicit init, upgrade, fmt, validate and workspace deletion require exclusive access |

Preserve FIFO order per state. Other states can use remaining session slots.
Queued jobs and pending reviews consume no slots. A live CLI waiting for its
backend lock counts as running. Deletion requires both project and state.
Private initialization does not require an exclusive project lock.

Keep [Terraform locking](https://developer.hashicorp.com/terraform/language/state/locking)
for coordination outside this process. Verify locking such as
[S3 `use_lockfile`](https://developer.hashicorp.com/terraform/language/backend/s3).
Block writes if locking or identity is unknown. Never retry with `-lock=false`
or unlock automatically.

## Alternatives and consequences

Copies add preparation time and storage but preserve separate recovery files.
Keep explicitly requested formatting and dependency updates distinct from
plan preparation. This design cannot sandbox providers or `local-exec`.
Different states might manage the same external resource or write the same
absolute path. Explain those limits and refuse known conflicting operations.
