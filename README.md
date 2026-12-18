# terrafin

A keyboard-driven terminal for Terraform. Compare plans across workspaces,
apply the ones you reviewed in parallel, and come back to the same run logs
after closing your terminal. Named after the terrapin.

## Try a local run

Use Go 1.26 or newer, Terraform CLI 1.16.3 on your PATH and an interactive
macOS or Linux terminal. Run `make demo` from the checkout. The three sample
projects use Terraform's built-in `terraform_data` resource. The demo creates
its own temporary home, local state and session history under `/tmp`.

1. Press `p` on `api`. Check the four workspace names, then press `Tab` and
   `Enter` to start the plans.
2. Once all four plans are ready, press `a`. Highlight `dev`, press `Enter` to
   inspect the plan, then `Space` to include it. Repeat for `stage`.
3. Press `Tab`. Check that only `api/dev` and `api/stage` appear with three
   additions in total. Press `Enter` to apply them.
4. Press `q` to detach. Run the printed `make demo DEMO=…` command to return
   to the same sandbox. Running `make demo` alone starts a fresh one.

## Use your own project

Run `make build` and launch `bin/terrafin` from your Terraform directory.
Add `-a` to discover projects from the Git root, or `--resume` to reopen
a session. Only run Terraform in projects you trust. Plans can execute
provider code and access your environment.

## Documentation

- [Product design](docs/design.md) covers discovery, sessions and configuration.
- [Terminal guide](docs/tui.md) walks through keys, review and state recovery.
- [Architecture](docs/architecture.md) explains process ownership, scheduling and storage.
- [Decisions](docs/adr/README.md) record the trade-offs behind the design.
- [Verification](docs/verification.md) separates CLI experiments from release checks.
- [Contributing](CONTRIBUTING.md) explains how to test and submit a change.
