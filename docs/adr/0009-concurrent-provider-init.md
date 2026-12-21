# ADR 0009 · Initialize independent workspaces in parallel

2026-12-21 · Accepted · [Index](README.md)

Serializing all `terraform init` calls wastes slots. Concurrent writes to a
[shared plugin cache](https://developer.hashicorp.com/terraform/cli/config/config-file#provider-plugin-cache)
risk conflicting installs. Give each job a [private data directory](0002-isolated-workspaces.md)
and coordinate writers within the daemon.

Read `TF_PLUGIN_CACHE_DIR` or `plugin_cache_dir` from the submitting terminal.
A credentials helper alone needs no installation lock.

| Cache condition | Initialization |
| --- | --- |
| No shared cache | Run independently |
| All locked packages present for this platform | Check and link packages under the lock. Release it before init and install new packages in a private cache |
| Missing package | Hold the lock through installation. Each waiter checks again |
| Ambiguous cache, unreadable lock file or in-place init or upgrade | Keep exclusive access when a shared write is possible |

Terraform checks linked packages against `.terraform.lock.hcl` with
`-lockfile=readonly`. Outside processes can still modify the cache.

Independent plans and [approved applies](0005-saved-plan-review.md) run
in parallel up to the [shared limit](0008-shared-runs.md). Pending reviews
release their slots. Apply reuses the plan directory without another init,
so keep linked packages available through apply. Backend locks still apply.
