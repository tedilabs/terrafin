# Contributing to terrafin

Use English for product copy, docs, comments and pull requests. Check the
[terminal guide](docs/tui.md) and [architecture](docs/architecture.md) for
expected behavior. Describe the input and expected result. Reproduce bugs
in a test before changing the implementation.

Follow the Tedilabs [code of conduct](https://github.com/tedilabs/.github/blob/main/.github/CODE_OF_CONDUCT.md).
Use the [bug report form](https://github.com/tedilabs/terrafin/issues/new?template=bug-report.yml)
for reproducible problems. Report vulnerabilities privately through the
[security policy](https://github.com/tedilabs/.github/blob/main/.github/SECURITY.md).

## Make one change at a time

Keep each pull request focused on one change. Create worktrees under
`~/.git-worktrees/tedilabs/terrafin/<worktree-name>/`.

```sh
git fetch origin main
git worktree add --no-track -b docs/project-discovery \
  ~/.git-worktrees/tedilabs/terrafin/project-discovery origin/main
cd ~/.git-worktrees/tedilabs/terrafin/project-discovery
```

## Check your work

With [pre-commit](https://pre-commit.com/) installed, run `pre-commit install`
to enable the pre-commit and commit-msg hooks. Use a Conventional Commit
subject such as `fix(tui): preserve the selected workspace after reload`.
Run `pre-commit run --all-files` to check Go, Terraform formatting, YAML and
trailing whitespace before opening a PR.

Use Go 1.26 or newer, Git, Make, Terraform CLI 1.16.3 and tmux. To match CI,
run `mise install` with the versions in [mise.toml](mise.toml). Check
`terraform version` first. Some tests skip when Terraform is missing.

On pull requests and pushes to `main`, CI runs `make check` and `make smoke`
on Linux and macOS. Linux also runs `govulncheck` and verifies all four
archives from `make dist` and their checksums. CI does not publish packages.

| Change | Check |
| --- | --- |
| Go | Run `gofmt` on changed files and `make test` while iterating. Before merging, `make check` verifies formatting, runs `go vet` and tests with the race detector |
| Terminal | Try [`make demo`](README.md#try-it-locally) at 80×24 and in a wide window. `make smoke` drives the built executable through a private tmux socket, including plan, review, apply, both graph views, detach and resume |
| Docs | Render Markdown, verify links and anchors, parse configuration examples and compare shortcuts and screenshots with the UI |
| Architecture | Update the [decision index](docs/adr/README.md) and relevant records. Keep IDs stable. For new records, use the next four-digit ID in `docs/adr/NNNN-short-title.md`. Include date, status, context, decision, alternatives and consequences |
| Packaging | Run `make dist`, then `(cd dist && shasum -a 256 -c SHA256SUMS)`. Use `sha256sum -c SHA256SUMS` on Linux. Check the archive targets and the native executable's `--version` |

Test with a temporary directory, isolated home, test credentials,
`terraform_data` and mock backends. For live checks, use dedicated test
infrastructure and record the target, result and cleanup. Never unlock a
live environment as a test.

Keep state, backups, saved plans, private inputs, raw logs and tokens out of
commits and PRs. The dependency lock file `.terraform.lock.hcl` may be checked
in. Use the isolated demo for screenshots and fictional names in examples.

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
2. Push your branch and open a PR against `main` using the
   [PR template](.github/pull_request_template.md). Describe the motivation,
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
