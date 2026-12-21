# ADR 0010 · Count module consumers from declarations

2026-12-21 · Partly superseded by [ADR 0017](0017-transitive-dependencies.md) · [Index](README.md) · [Terminal guide](../tui.md#browse-modules)

ADR 0017 extends discovery to child modules and checks the installed
version against its constraint. The consumer and registry rules still apply.

## Context

Before a module upgrade, operators need to find every workspace that
could use a declaration. A state address can be absent in a new workspace
or when a condition disables a call. Reading every state would also
require credentials, transfer sensitive data and delay the first result.

## Decision

Read direct [module blocks](https://developer.hashicorp.com/terraform/language/block/module)
in the discovered projects' `.tf` and `.tf.json` files. Apply module
[overrides](https://developer.hashicorp.com/terraform/language/files/override)
in filename order before reading `source` and `version`. Include each
[project candidate](../design.md#startup-and-project-discovery) as its own
root. Filter projects by exact path or directory ancestry before grouping.

Group calls by source and declared version. Keep subdirectories distinct.
Normalize the public registry hostname, equality syntax and spacing around
version operators. Preserve constraint order. Use a repository's `ref` when
present and resolve local paths relative to the declaring root. Drop URL
credentials, fragments and other query parameters. See Terraform's
[module sources](https://developer.hashicorp.com/terraform/language/modules/configuration).

Count each project and workspace pair once per group. Preserve every call
name in details. Include all workspaces even when a module uses `count` or
`for_each`. Show a version from the last local initialization only when
the manifest entry matches both the direct call name and source. Never
use that version to combine or split declarations.

Read local names and reuse available workspace lists. Only inspect remote
names on a request for details or a reload. Keep unknown totals distinct
from zero. Read backend settings independently so an unresolved source
cannot hide the consumers of another call. An S3 bucket listing needs a
known bucket and key. Locking remains mandatory for executable targets.
Do not initialize a backend, fetch state, evaluate inputs or schedule a
run to build the inventory.

### Registry versions

Starting 2026-12-21, show **VERSION** from the declaration beside
**LATEST** from the [registry version list](https://developer.hashicorp.com/terraform/internals/module-registry-protocol).
Select the highest stable semantic version across all releases. A release
outside a constraint is useful when planning an upgrade. Keep the
constraint, consumer count and installed version independent of this lookup.

The terminal requests metadata when the operator opens Modules. Reuse one
lookup per registry package across versions and subdirectories until the
operator leaves the view or rescans. Discard late responses. Use anonymous
requests for the public registry. For other hosts, discover `modules.v1`
via [service discovery](https://developer.hashicorp.com/terraform/internals/remote-service-discovery)
and use the [terminal's credentials](0006-credentials-helpers.md). Require
a same-host HTTPS endpoint and reject redirects to avoid forwarding
credentials. Registries that delegate to another host remain unavailable.
A lookup failure leaves local declarations and consumer lists usable.

## Alternatives and consequences

Counting entries in state would miss inactive calls. Grouping by the
installed version would hide differences in constraints and exclude
uninitialized checkouts.

The inventory describes the checkout as written. It cannot establish
which instances exist or identify transitive dependencies in downloaded
modules. Flag unreadable roots and expressions that require evaluation.
Keep readable calls available. Constraints with equivalent meanings but
different expressions can appear on separate rows. URLs distinguished
only by an omitted query parameter can share a row.
