# ADR 0017 · Trace dependencies through child modules

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#trace-a-dependency)

Scanning roots alone misses dependencies in child modules. Scanning every
installed file counts stale packages and examples. Follow reachable calls,
preserving every path. Label root references **EXPLICIT** and descendants
**IMPLICIT**.

- Parse each directory once per root and request. Resolve local calls from
  the parent. For installed packages, match path, source and version or ref
  in `TF_DATA_DIR/modules/modules.json` (normally under `.terraform`). Preserve
  package identity across relative calls.
- Resolve provider names and aliases in the declaring module. Use only the
  consuming root's `.terraform.lock.hcl` for selected versions.
- Count each workspace once per source and declared version. Static calls
  show possible consumers regardless of conditions, aliases or state.
- Keep readable branches and report missing or stale installs, symlinks,
  package escapes, unreadable declarations and cycles. Limit traversal to
  64 active directories and 10,000 calls per project.

Discovery installs nothing and fetches no state. Registry queries and
workspace name lookups can still contact external services.
