# ADR 0009 · Initialize independent workspaces in parallel

2026-12-21 · Accepted · [Index](README.md) · [Implementation](https://github.com/tedilabs/terrafin/pull/80)

## Context

A project plan could show ten running jobs while only one workspace
entered `terraform init` at a time. The runner held one daemon-wide
lock for the entire command whenever it saw a plugin cache or a Terraform
CLI configuration file. Even a file containing only a credentials helper
such as tfvault triggered the wait. Raising `:parallel` could only add
waiters. Terraform's [resource parallelism](https://developer.hashicorp.com/terraform/cli/commands/plan)
controls the graph inside each process.

Removing coordination entirely risks concurrent writes to a
[shared plugin cache](https://developer.hashicorp.com/terraform/cli/config/config-file#provider-plugin-cache).
We need to keep the package checks, reviewed inputs and physical state
boundaries while allowing independent workspaces to make progress.

## Decision

Keep [one working directory per workspace](0002-isolated-workspaces.md).
Resolve the cache from the submitting terminal's `TF_PLUGIN_CACHE_DIR`
or CLI settings. A [credentials helper](0006-credentials-helpers.md)
alone requires no cache lock.

| Condition | Lock scope and behavior |
| --- | --- |
| No shared cache | Run isolated initialization immediately. |
| All locked packages present | Under the lock, check the exact version and platform of every package. Link only those package directories into the private `TF_DATA_DIR`. Release before starting init. |
| Missing package | One init holds the lock while populating the shared cache. Each waiter rechecks the packages before deciding whether it must write. |
| Ambiguous cache settings, unreadable dependency lock file or explicit project init or upgrade | Keep exclusive access throughout init when a shared cache may be written. |

On a cache hit, give init a private writable `TF_PLUGIN_CACHE_DIR`.
Terraform verifies packages against `.terraform.lock.hcl` with
`-lockfile=readonly`. A rejected package can be replaced privately.
Keep the original installation policy, authentication and mirrors.
Log a cache wait after 250 ms. Cancellation while waiting starts no CLI.

### Plans and saved-plan applies

- Independent physical states can plan concurrently within the run limit.
  Each changed plan keeps its own working directory, installed packages
  and saved file. Pending reviews release execution slots.
- After [individual review](0005-saved-plan-review.md), approved applies
  for independent states can also run concurrently. Each apply reuses
  its plan's directory without running init again. Recheck the target,
  environment, source, CLI version, expiry and plan digest before execution.
- Serialize access to the same physical state, including aliases. Keep
  project exclusions for maintenance and deletion. Terraform still takes
  its backend locks. A state lock error requires separate investigation.
  Never pass `-lock=false` or [unlock](0004-remote-unlock.md) automatically.

## Alternatives and consequences

An empty cache per run would duplicate downloads. A writable link to the
whole cache would expose concurrent writers. Reusing one initialized
working directory would share backend metadata and recovery paths.
Package links keep those paths isolated at the cost of a per-run checksum
check and a dependency on the cached files through apply. The daemon
cannot coordinate unrelated processes that modify the same cache.

## Verification

Measure overlapping Terraform commands independently of the TUI's
running count. Three paired local trials used 22 workspaces, a warm
Random 3.9.1 cache, Terraform 1.16.3 and a limit of ten. Peak concurrent
initializations increased from one to ten and plans from five to ten.
Median group time fell from 2.11 s to 1.28 s. In a separate local test
all three saved-plan applies overlapped. These measurements describe the
fixtures. Remote service latency and available CPU can change the results.

The [concurrency tests](../verification.md#workspace-init-concurrency)
cover a cold cache, checksum mismatch, a credentials helper and canceled
waits. The [registry test](../verification.md#optional-provider-check)
exercises the complete plan, apply and state workflow.
