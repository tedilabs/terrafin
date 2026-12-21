# ADR 0017 · Trace dependencies through child modules

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#trace-a-dependency)

A root can depend on a module or provider only through a child. Scanning
the entire installation would also count unused examples and stale packages.
Follow reachable static calls from each project. Keep every declaring path
and label root references **EXPLICIT** and descendants **IMPLICIT**.

- Parse each directory once per root and request. Resolve local calls
  relative to their parent and installed packages through
  `TF_DATA_DIR/modules/modules.json`, normally under `.terraform`. Match
  call path, source and version or ref. Preserve a package's identity
  through relative calls inside it.
- Resolve provider names and aliases within each declaring module. Use
  only the consuming root's `.terraform.lock.hcl` for selected versions.
  Ignore unused lock entries.
- Group by source and declared version. Count each workspace once per
  group regardless of paths, aliases, `count`, `for_each` or current state.
  A static inventory measures possible consumers. It cannot evaluate every
  condition or verify installed package contents.
- Keep readable branches and flag missing installations, stale manifests,
  symlinks, package escapes, unreadable declarations and cycles. Bound
  traversal to 64 active directories and 10,000 calls per project.

Browsing reads declarations without installing dependencies or fetching
state. Version lookups can contact registries. Inspecting consumers can
request workspace names from the backend.
