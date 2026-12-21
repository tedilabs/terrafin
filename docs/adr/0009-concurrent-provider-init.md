# ADR 0009 · Initialize independent workspaces in parallel

2026-12-21 · Accepted · [Index](README.md)

Serializing every `terraform init` wastes run slots. Allowing simultaneous
writers to a [shared plugin cache](https://developer.hashicorp.com/terraform/cli/config/config-file#provider-plugin-cache)
risks conflicting installs. Give each workspace a
[private data directory](0002-isolated-workspaces.md) and coordinate
access to shared packages.

Resolve `TF_PLUGIN_CACHE_DIR` or the CLI cache setting from the submitting
terminal. A credentials helper alone requires no installation lock.

| Condition | Behavior |
| --- | --- |
| No shared cache | Initialize independently |
| All locked versions present for this platform | Check and link each package under the lock. Release it before init. Use a private writable cache for new installs |
| Missing package | Hold exclusive access through installation. Each waiter checks the cache again |
| Ambiguous shared cache, unreadable lock file or in-place init or upgrade | Keep exclusive access during init when a write is possible |

Terraform verifies linked packages against `.terraform.lock.hcl` with
`-lockfile=readonly`. A failed check can trigger a private replacement.
The daemon cannot coordinate unrelated processes modifying the same cache.

## Plans and saved-plan applies

Independent states can plan concurrently up to the [shared limit](0008-shared-runs.md).
A pending plan releases its slot. After [individual approval](0005-saved-plan-review.md),
independent applies can run concurrently too. Each reuses the original
working directory and packages without another init. Keep linked packages
available until the review and apply finish. State locks still apply.
