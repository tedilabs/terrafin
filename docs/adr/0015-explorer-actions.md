# ADR 0015 · Act on the focused explorer node

2026-12-21 · Accepted · [Index](README.md)

## Context

[ADR 0011](0011-terminal-shortcuts.md) restricted Terraform actions to the
list. That removed the path from a running plan to another workspace in the
tree. A list behind the explorer may have a filter, marked rows or even a
different meaning for the same key.

## Decision

The highlighted explorer node is the sole target while the tree has focus.
A workspace uses the single-target action. A project reloads its workspace
list and shows the full scope before submission. The footer distinguishes
**Plan** from **Plan all**. If the target disappears, require a new selection.

Reuse the list's review, approval and named recovery commands. Keep marking
and run or state-row shortcuts local to their lists. A canceled explorer
action leaves the original marks intact. Details remain read-only.

## Consequences

From a workspace, `1 h p` checks the scope of a project plan, even with
filters or marks in the background. To act on the marked rows instead,
press `2` first. Applying any plan still requires a separate decision.
