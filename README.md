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
The demo creates its own home, local state and session history under
`/tmp`. On a fresh start it applies the local example to three workspaces
inside the sandbox. No cloud credentials are needed.

1. Press `Enter` on `api`. The four workspaces manage 0, 1, 2 and 1
   instances. Press `Ctrl+W` to check again. Populated rows now show `cached`.
2. Press `Esc` and `p` on `api`. Check all four workspace names, then press
   `Tab` and `Enter` to start the plans. Use `t` to switch between the table
   and the run timeline.
3. When the four plans are ready, press `a`. Highlight `dev`, press `Enter` to
   inspect the plan, then `Space` to include it. Repeat for `stage`.
4. Press `Tab`. Check that only `api/dev` and `api/stage` appear, with one
   update and one addition in total. Press `Enter` to apply them. After both
   succeed, press `Ctrl+W` to see five managed instances.
5. Press `q` to detach. Use the printed `make demo DEMO=…` command to return
   to the same sandbox. Resuming preserves the state you created.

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
| `terrafin --resume` | A session picker with saved locations and run history |

Press `?` for the focused panel's shortcuts, `:` for views, `/` to filter, `1` for the explorer
and `3` for details. In `:runs`, use `/review` to find plans waiting for you.
Use `F` to visit failures in the current group and `>` to see the latest retry.
See the [terminal guide](docs/tui.md) for approvals, cancellation and recovery.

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
then use `Ctrl+W` to retry a failed lookup.

**A new session runs up to 10 jobs at once.** Start with `terrafin --max-parallel 6`
or type [`:parallel 6`](docs/tui.md#change-the-run-limit) in a session to
adjust the limit. The `:runs` header shows the current value. Each session
remembers its limit when you resume it.

The lock timeout defaults to 30 seconds and history to 30 days.
[Configure defaults](docs/design.md#configuration) in
`~/.config/terrafin/config.yaml`, the environment or command-line flags.

**Release status** · Development builds. The [verification record](docs/verification.md)
covers real local runs, remote backend fixtures and the checks still needed
before distribution. Use [manual unlock](docs/tui.md#recover-a-remote-lock)
only after verifying the writer has stopped and the latest state is safe.

## Further reading

- [Product design](docs/design.md) covers discovery, sessions and configuration.
- [Architecture](docs/architecture.md) explains process ownership, scheduling and storage.
- [Decision records](docs/adr/README.md) document the trade-offs.
- [Contributing](CONTRIBUTING.md) explains how to test and submit a change.
