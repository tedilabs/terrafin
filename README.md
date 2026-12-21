# terrafin

Run Terraform across workspaces from one terminal. Plan a whole project,
compare the changes, then apply just the workspaces you choose in parallel.
Close the terminal and come back to the same runs with `terrafin --resume`.

![Six local applies share a timeline. Three finished, two are running and one is waiting. Stage is selected with its log below.](docs/images/timeline.png)

Press `t` in [Runs](docs/tui.md#runs) to see what is running together.
The dotted section shows time in the queue. A solid line marks execution.
In this local test, the concurrency limit was two.

Named after the terrapin. Written in Go for macOS and Linux.

## Try it locally

Use Go 1.26 or newer, Terraform CLI 1.16.3 on your PATH, Git, Make and an
interactive terminal. From a checkout of this private repository, run

```sh
make demo
```

The three sample projects use Terraform's built-in `terraform_data` resource.
The demo creates its own home, local state and run history under
`/tmp`. On a fresh start it applies the local example to three workspaces
inside the sandbox. No cloud credentials are needed.

1. Press `Enter` on `api`. The four workspaces manage 0, 1, 2 and 1
   instances. Press `Ctrl+L` to check again. Populated rows now show `cached`.
2. Press `Esc` and `p` on `api`. Check all four workspace names, then press
   `Tab` and `Enter` to start the plans. Use `t` to switch between the table
   and the run timeline.
3. When the four plans are ready, press `a`. Highlight `dev`, press `Enter` to
   inspect the plan, then `Space` to include it. Repeat for `stage`.
4. Press `Tab`. Check that only `api/dev` and `api/stage` appear, with one
   update and one addition in total. Press `Enter` to apply them. After both
   succeed, press `Ctrl+L` to see five managed instances.
5. Press `q` to detach. Use the printed `make demo DEMO=…` command to return
   to the same sandbox. Resuming preserves the state you created.

To see which workspaces share a dependency, type `:modules` and press
`Enter`. A fresh demo shows one local module, `../shared/labels`, used
by three projects and 12 workspaces. Press `s` and choose `api` to narrow
the list to four workspaces. Press `Enter` on the module for the names.
Press `Esc` then `o` to see the built-in Terraform provider for the
same project. Press `m` to return to Modules.

Press `Ctrl+G` on a workspace to [trace dependencies](docs/tui.md#explore-graphs).
Use `Tab` to switch between workspace links, resource dependencies, module
calls and an available saved plan. Press `v` for the full node list and
`Ctrl+G` to return to your selection.

In Runs, press `t` to compare workspaces on a timeline. Press `v` on a
plan or apply to [follow individual resources](docs/tui.md#follow-a-run-graph).
Select a row and press `Enter` for its changes and dependencies.

![The api project after applying dev and stage. Five instances are managed across four workspaces. The default and prod plans are still in review.](docs/images/workspaces.png)

## Work with a real project

From the checkout, build the binary and add it to this shell's PATH.

```sh
make build
export PATH="$PWD/bin:$PATH"
terrafin --version
```

Change to a trusted Terraform directory and choose a scope.

| Command | Opens |
| --- | --- |
| `terrafin` | The current directory as one Terraform project |
| `terrafin -a` or `terrafin --all` | Projects under the Git root, or under the current directory outside Git |
| `terrafin --resume` | Shared Runs immediately, without scanning a checkout |

**Which Terraform runs?** Terrafin uses an external `terraform` executable
from the submitting terminal's PATH. A [mise shim](https://mise.jdx.dev/dev-tools/shims.html)
can select a different CLI in each project, including within one `-a`
invocation. A version-specific binary earlier on PATH takes precedence.
Check the [selection guide](docs/architecture.md#terraform-cli-selection)
for wrappers, version constraints and how to verify the CLI in a plan log.

**Every terminal shares one run list.** Each keeps its own explorer, filters
and credentials. Live work, pending reviews and unresolved writes bring you
straight to Runs. Press `q` to detach. A terminal opened later can follow the
same log and inspect a plan before approving it.

The bottom status bar shows the current view on the left and shared activity
on the right. Press `?` for shortcuts, `:` for views, `1` for the explorer and
`3` for details. In [Runs](docs/tui.md#find-a-run), choose `4` ALL, `5` OPEN
(the default) or `6` ARCHIVED. Toggle `7` ACTIVE, `8` REVIEW and `9` ISSUES
in any combination. Press `w` for recent activity and `x` to select actions.
For example, `6` then `9` finds archived failures. Press `0` to reset the
quick filters while keeping your literal `/` search and sort order.
Type `:runs #6` to go straight to an ID, even in the archive. Use `f` for
the next failure. Follow a retry or apply with `>` and go back with `<`.
See the [terminal guide](docs/tui.md) for approvals, cancellation and recovery.

Press `1` to act on the highlighted explorer node. Use `p` to plan one
workspace or `h` then `p` to check the entire project's scope. Use `a`
to review plans and choose which to apply. Press `2` to return to the
list and its own selection.

Open [`:modules`](docs/tui.md#browse-modules) or [`:providers`](docs/tui.md#browse-providers)
to trace dependencies across the checkout. Use `m` or `o` on a project or
workspace to narrow the scope. **EXPLICIT** means a reference in the root.
**IMPLICIT** means a reference inside a child module at any depth.
Type `/implicit` and press `Enter` to filter. Press `Enter` again on a row
to see the call paths. Use `Shift+T` to sort by type.

Each source and declared **VERSION** appears once, even when both types
apply. Every workspace in a consuming project counts once, including ones
where a condition disables the call. Compare **LATEST** from the registry
with the declaration and, for providers, **LOCKED** from each root.
Use `/mixed` to find different locks. Terrafin reads local and installed
modules. If a package is missing, press `!` to inspect the incomplete scan.

Opening a project checks each loaded workspace in the background.
[Managed counts and state revisions](docs/tui.md#read-the-workspace-list)
are cached locally alongside addresses, resource types and identity metadata.
These fields are plaintext. Inspecting state with `s` can save masked
attributes encrypted with a key held in macOS Keychain or Linux Secret
Service. If the key store is unavailable, details stay in memory.
Read the [cache design and limits](docs/adr/0007-state-cache.md) before
using sensitive workspaces.

Terrafin runs the Terraform CLI on your machine. Opening a workspace list
can contact a backend. Even a plan can execute provider code with access
to your environment. Treat projects, their dependencies and your terminal
as trusted. Protect the [local files](docs/architecture.md#storage).

| State storage | Requirements |
| --- | --- |
| Local | Existing workspace paths, including Terraform's default layout |
| S3 | A complete bucket and key plus backend locking |
| HCP Terraform or Terraform Enterprise | An existing workspace verified in Local mode, Terraform CLI 1.16.3 and local credentials and inputs |

Terrafin honors the Terraform CLI's [credentials helper](docs/adr/0006-credentials-helpers.md)
for hosted workspaces. If you use [tfvault](https://github.com/tedilabs/tfvault),
check `tfvault status` in the terminal where you run `terrafin`. Keep your
existing profile. Approve any password manager prompt for your request,
then use `Ctrl+L` to retry a failed lookup.

**Up to 10 jobs run across all terminals by default.** Start the daemon with
`terrafin --max-parallel 6` or confirm [`:parallel 6`](docs/tui.md#change-the-run-limit)
to change the shared limit until the daemon exits.

Settled runs move to ARCHIVED after 12 hours. Use `--archive-after 90m` to
shorten the delay or `--archive-after 0s` to disable it. History retention
defaults to 30 days and the lock timeout to 30 seconds. [Configure defaults](docs/design.md#configuration)
in `~/.config/terrafin/config.yaml`, the environment or command-line flags.

The header shows the client build. Read the current view and scope at the
bottom left. Use `terrafin --nerd-font` for [optional icons](docs/tui.md#read-the-status-bar)
or set `nerd-font: true` in the configuration file. Standard Unicode is the default.

**Installed a newer build?** Terrafin [offers to restart an older daemon](docs/tui.md#restart-an-older-daemon)
on startup. Press `Enter` to keep it running or `Tab` then `Enter` to
restart when idle. Compatible daemons hand off saved plans with their
original deadlines. Inspect each one again before applying it. The prompt
lists runs delaying shutdown. Use `f` to review the impact of forcing a
restart. A forced stop can interrupt work and leave Terraform running.

**Upgrading from sessions?** Finish reviews, wait for running jobs and detach
all older clients. The first new daemon [backs up and migrates history](docs/architecture.md#upgrading-from-sessions)
and assigns unique run numbers across projects.

**Release status** · Development builds. The [verification record](docs/verification.md)
covers real local runs, remote backend fixtures and the checks still needed
before distribution. Use [manual unlock](docs/tui.md#recover-a-remote-lock)
only after verifying the writer has stopped and the latest state is safe.

## Further reading

- [Product design](docs/design.md) covers discovery, shared Runs and configuration.
- [Architecture](docs/architecture.md) explains process ownership, scheduling and storage.
- [Decision records](docs/adr/README.md) document the trade-offs.
- [Contributing](CONTRIBUTING.md) explains how to test and submit a change.
