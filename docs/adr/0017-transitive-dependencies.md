# ADR 0017 · Trace dependencies through child modules

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#trace-a-dependency)

Partly supersedes [ADR 0010](0010-module-inventory.md) and
[ADR 0016](0016-provider-inventory.md) on which directories to inspect.

## Context

A project may consume a provider or module solely through a reusable
component. Reading the root alone misses this use. A lock file can retain
an unused provider and cannot explain which module needs it. An installed
package may also contain examples that the project never calls.

## Decision

Start at each discovered project and follow its static module calls.
Classify a reference by the directory that declares it relative to this
root. **EXPLICIT** means the root and **IMPLICIT** means any descendant.
An inferred provider name follows the same rule. Keep both labels when
a group contains both kinds of reference.

For example, `module.platform.module.vpc` and `module.vpc` can resolve to
one source with one constraint. That row has both labels and two paths.
Each workspace of the root counts once regardless of aliases, paths,
`count`, `for_each` or current state. Filtering and sorting preserve that
group. Changing scope recomputes its labels and totals.

- Parse each reachable directory once per root and request. Follow
  [relative sources](https://developer.hashicorp.com/terraform/language/modules/sources)
  from the declaring directory. Keep distinct addresses when several
  calls reuse the directory.
- Resolve a downloaded package from the calling terminal's
  `TF_DATA_DIR/modules/modules.json`, defaulting to
  `.terraform/modules/modules.json`. Match Terraform's dotted call key,
  source, Git ref or version constraint and package path. A relative call
  inside a package inherits its source and version with the appropriate
  subdirectory. A checkout-specific cache path cannot split a group.
- Resolve [provider requirements](https://developer.hashicorp.com/terraform/language/modules/develop/providers)
  separately in each module. Apply the consuming project's
  [lock selections](https://developer.hashicorp.com/terraform/language/files/dependency-lock)
  to the whole tree. Ignore orphan lock and manifest entries.
- Keep readable branches when a dependency is unavailable. Report the
  failing path for stale or missing installations, unreadable declarations,
  symlinks, package escapes and cycles. Bound traversal to 64 active
  directories and 10,000 calls per project. Show a partial result when
  either bound is reached.
- Read configuration and installation metadata without initializing
  Terraform, executing module code, loading state or creating runs.
  Registry version checks and on-demand workspace listing keep their
  existing access rules.

## Alternatives and consequences

Running Terraform to install dependencies on open would change the
checkout and require network access. Walking every directory under the
module cache would include stale packages and unused examples. A static
walk leaves uninstalled descendants unknown and cannot evaluate dynamic
sources or verify the contents of an installed package. The
[manifest format](https://github.com/hashicorp/terraform/blob/main/internal/modsdir/manifest.go)
is internal to Terraform. An incompatible manifest leaves the affected
calls visible with a scan issue. The operator can inspect the issue,
initialize the project and rescan.
