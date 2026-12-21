# Contributing to terrafin

Use English for product copy, docs, comments and pull requests. Start with
the [user workflow](docs/tui.md) and [architecture](docs/architecture.md).
Describe the input and expected result. For a bug, reproduce it in a test
before changing the implementation.

## Make one change at a time

Open a pull request against `main` for each independently reviewable change.
Keep unrelated cleanup out of the diff. Create worktrees under
`~/.git-worktrees/tedilabs/terrafin/<worktree-name>/`.

```sh
git fetch origin main
git worktree add --no-track -b docs/project-discovery \
  ~/.git-worktrees/tedilabs/terrafin/project-discovery origin/main
cd ~/.git-worktrees/tedilabs/terrafin/project-discovery
```

## Check your work

Use Go 1.26 or newer, Git, Make, Terraform CLI 1.16.3 and tmux. Some tests
skip when Terraform is missing. Check `terraform version` first.

| Change | Check |
| --- | --- |
| Go | Run `gofmt` on changed files and `make test` while iterating. Before merging, `make check` verifies formatting, runs `go vet` and tests with the race detector |
| Terminal | Try [`make demo`](README.md#try-it-locally) at 80×24 and in a wide window. `make smoke` drives the built executable through a private tmux socket, including plan, review, apply, both graph views, detach and resume |
| Docs | Render Markdown, verify links and anchors, parse configuration examples and compare shortcuts and terminal diagrams with the UI |
| Architecture | Keep the [decision index](docs/adr/README.md) current. For a new decision, use the next four-digit number in `docs/adr/NNNN-short-title.md`. Include date, status, context, decision, alternatives and consequences. Keep existing IDs stable |
| Packaging | Run `make dist`, then `(cd dist && shasum -a 256 -c SHA256SUMS)`. Use `sha256sum -c SHA256SUMS` on Linux. Check the archive targets and the native executable's `--version` |

Use a temporary directory, isolated home, test credentials, `terraform_data`
and mock backends. Use dedicated test infrastructure for live checks and
record the target, result and cleanup. Never unlock a live environment as
a test. Keep state, backups, saved plans, private inputs, raw logs and
tokens out of commits and PRs. Use the isolated demo for screenshots and
fictional names in examples. The dependency lock file `.terraform.lock.hcl`
may be checked in.

### Optional provider check

This opt-in test downloads `hashicorp/random` from the public registry. It
uses a private plugin cache and temporary local state to exercise concurrent
plans, applies and masking of generated passwords.

```sh
TERRAFIN_TEST_RANDOM=1 go test -race -count=1 -run '^TestRegistryProvider$' ./internal/terraform
```

## Open and merge a PR

1. Stage only the intended files. Read `git diff --cached` and run
   `git diff --cached --check`. Check the committed diff with
   `git diff --check origin/main...HEAD`.
2. Push the branch and open a PR against `main`. Describe the motivation,
   behavior, checks and anything left unverified. Include keys and screen
   transitions for UI changes, state and lock effects for runner changes.
3. Check the final diff, required checks and feedback. A maintainer can
   squash merge the reviewed commit. Never bypass required checks.
4. Fast-forward the main checkout with `git pull --ff-only`. Verify the
   merged files and remove only your own clean worktree and merged branch.

## Review priorities

Start each review comment with a priority such as `**P2**`. Use one issue
and one priority per comment. List the priorities used in the summary.
Judge the cost of merging unchanged. If in doubt, choose the higher number.

| Priority | Cost of merging unchanged | Author action |
| --- | --- | --- |
| **P1** | Outage, data loss, security issue, incorrect behavior or violation of an agreed decision or policy | Fix before merge |
| **P2** | Established convention broken, expensive structure or unrelated changes | Fix or explain why it stays |
| **P3** | A clear improvement in consistency, readability or maintenance | Fix if cheap or follow up |
| **P4** | Cosmetic change only | Author's choice, no reply needed |
| **P5** | Question, context or praise | No change expected |
