# ADR 0011 · Keep navigation independent of Terraform actions

2026-12-21 · Partly superseded by [ADR 0015](0015-explorer-actions.md) · [Index](README.md)

## Context

Pressing `Ctrl+D` to scroll used to open a destroy plan. `Ctrl+U` could open
remote lock recovery. The action filter in Runs shared `x` with removal of a
state binding or workspace. Moving to the explorer could silently change the
target of a Terraform shortcut.

## Decision

- Follow [Vim motions](https://vimhelp.org/quickref.txt.html) for row and
  half-page movement. Arrow and page keys cover the same operations.
  `End` jumps to the last row and resumes log following. Reserve uppercase
  letters for sorting, including `G` for the run group.
- Follow [lazygit’s panel controls](https://github.com/jesseduffield/lazygit/blob/master/docs/keybindings/Keybindings_en.md)
  for numbered focus and panel cycling. Keep [tmux’s default prefix](https://github.com/tmux/tmux/wiki/Getting-Started)
  free. Require list focus for Terraform actions and preserve marks when
  moving between panels.
- Use [K9s-style commands and filters](https://k9scli.io/topics/commands/).
  `/` filters text. `:` completes view names and commands. Unique view
  prefixes open immediately on Enter. An action requires the complete name.
- Keep frequent plan and review keys on the list. Use `:destroy-plan` for
  planning destruction alone, `:fmt` for formatting files, `:forget` for one
  state binding, `:delete-workspace` for one empty workspace and `:unlock`
  for [lock recovery](0004-remote-unlock.md). Keep all checks and final
  approvals. This replaces the original `Ctrl+U` binding in ADR 0004.
- `Esc` backs out one level. `Ctrl+C` and `q` dismiss an overlay or detach
  from the main view. Text fields accept `q` literally and `Ctrl+U` clears
  the input. Interrupting a run requires `c` and confirmation.

## Alternatives

Using one letter for every operation makes infrequent writes easy to
trigger in the wrong panel. A flat, single-line completion list also hides
the active choice on compact screens. Keep named operations discoverable
with a scrolling menu that checks the selection before suggesting them.
Inside command, filter and confirmation fields, reserve horizontal motion
and `Ctrl+W` for text editing. Outside text fields the reload alias remains.

## Consequences

The [migration table](../tui.md#commands-and-shortcut-changes) and contextual
`?` guide expose the new commands. Terminal tests cover focus changes,
completion, review cancellation and the unchanged state after discarding a
preview. `Ctrl+W` remains a reload alias while the UI advertises `Ctrl+L`.
