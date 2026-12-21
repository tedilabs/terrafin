# ADR 0016 · Compare provider requirements and lock selections

2026-12-21 · Partly superseded by [ADR 0017](0017-transitive-dependencies.md) · [Index](README.md) · [Terminal guide](../tui.md#browse-providers)

ADR 0017 extends discovery to child modules. Each project still supplies
the lock selections for its entire dependency tree.

## Context

Operators preparing an upgrade need to distinguish a shared constraint
from one exact selection. A lock file can include transitive or stale
dependencies, while an uninitialized checkout may have no lock at all.
A provider alias can name another configuration of the same package.

## Decision

Use the discovery scope and consumer rules from [ADR 0010](0010-module-inventory.md).
Read the root's `.tf` and `.tf.json` files on demand. Count direct
[provider requirements](https://developer.hashicorp.com/terraform/language/providers/requirements),
provider configurations and providers referenced by resources, data sources,
ephemeral resources and actions. Respect explicit provider assignments and
[overrides](https://developer.hashicorp.com/terraform/language/files/override).
Infer the local name from the type prefix when an assignment is absent.
Resolve an omitted source to `hashicorp/<local-name>` and the implicit
Terraform provider to `terraform.io/builtin/terraform`.

Group by canonical source and normalized declaration. Each project
contributes its workspaces once per group. Keep local names and aliases
in details. Read the exact selection for that source from a regular
[dependency lock file](https://developer.hashicorp.com/terraform/language/files/dependency-lock)
in the root. Report missing selections and mixed locks without splitting
a group. A damaged lock file leaves readable declarations visible.
Exclude orphan lock entries and ignore provider configuration values
other than aliases and legacy version constraints.

The terminal requests the highest stable version from the
[provider registry protocol](https://developer.hashicorp.com/terraform/internals/provider-registry-protocol).
Use the same per-view cancellation, bounded concurrency and credential
rules as Modules, with `providers.v1` discovery on private hosts. Skip
the built-in provider. Keep registry failure separate from declaration
errors. Loading consumers can list remote workspace names but never
initializes a backend, installs plugins, reads state or creates a run.

## Alternatives and consequences

Grouping by the locked version would hide which projects share an
upgrade policy. Running `terraform providers` would depend on the local
initialization and could require access to state. The inventory describes
potential consumers of the root configuration. It cannot establish
runtime use, validate plugin installation or enumerate dependencies
inside downloaded child modules. A registry release may lie outside the
declared constraint or lack a build for the current platform.
