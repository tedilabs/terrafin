# Contributing to terrafin

Start with the [user workflow](docs/design.md) and choose a [test case](docs/verification.md).
Describe the input and the expected result. When fixing a bug, reproduce it in
a test first. Write product copy, design documents, code comments and PRs in English.

## Make one change at a time

Every change after the initial bootstrap goes through a pull request against
`main`. Keep unrelated cleanup out of the diff. Each change should be small
enough to review and revert independently.

Put Git worktrees under `~/.git-worktrees/tedilabs/terrafin/<worktree-name>/`.
For example, to work on project discovery from the main checkout, run

```sh
git fetch origin main
git worktree add --no-track -b docs/project-discovery \
  ~/.git-worktrees/tedilabs/terrafin/project-discovery origin/main
cd ~/.git-worktrees/tedilabs/terrafin/project-discovery
```

## Check your work

- **Docs.** Keep examples and keys in sync. Render Markdown, verify links,
  check terminal diagrams at their intended width and parse configuration examples.
- **Decisions.** Add the next four-digit number to the [ADR index](docs/adr/README.md).
  Record date, status, context, decision, alternatives and consequences in
  `docs/adr/NNNN-short-title.md`. Link a replacement to its predecessor in both directions.
- **Go.** Use Go 1.26 or newer. Run `gofmt` on the files you changed and
  `make test` while iterating. Before merging, run `make check` for formatting,
  vet and the [race detector](https://go.dev/doc/articles/race_detector).
- **Terminal.** Run `make demo` to check the flow yourself. Use `make smoke`
  with tmux and Terraform 1.16.3 to exercise the packaged executable,
  detachment and resume. Check the terminal at 80×24 and in a wide layout.
  Use the isolated demo for screenshots.
- **Terraform.** Use a temporary working directory, isolated home and test credentials.
  Start with `terraform_data` and mock backends. Use dedicated test infrastructure
  for live checks and record the target, outcome and cleanup. Never unlock a
  live environment as a test. The [optional provider check](docs/verification.md#optional-provider-check)
  requires explicit opt-in and a network connection.
- **Privacy.** Keep state, backups, plans, private inputs, raw logs and tokens out
  of commits and PRs. Use fictional account and workspace names in examples.
  The provider dependency lock file `.terraform.lock.hcl` may be checked in.

Stage only the files you intend to change. Read `git diff --cached` and run
`git diff --cached --check` before committing. Check the whole PR with
`git diff --check origin/main...HEAD`.

## Open and merge a PR

1. Push the branch and open a PR against `main`. Use a descriptive title such as
   `fix: preserve the selected workspace`.
2. Describe the motivation, changed behavior, checks performed and anything
   left unverified. Include keys and screen transitions for UI work, state and
   lock effects for runner changes.
3. Check the final diff, required checks and review feedback. A maintainer can
   squash merge the reviewed commit. Never bypass required checks.
4. Fast-forward the main checkout with `git pull --ff-only`. Verify the merged
   files and remove only your own clean worktree and merged branch.

## Review priorities

Start each review comment with its priority, for example `**P2**`. Use one
issue and one priority per comment. List the priorities used in the summary.
Judge the cost of merging unchanged. If the greater harm is unclear, choose
the higher number.

| Priority | Cost of merging unchanged | Author action |
| --- | --- | --- |
| **P1** | Outage, data loss, security issue, incorrect behavior or violation of an agreed decision or policy | Fix before merge |
| **P2** | Established convention broken, expensive structure or unrelated changes | Fix or explain why it stays |
| **P3** | A clear improvement in consistency, readability or maintenance | Fix if cheap or follow up |
| **P4** | Cosmetic change only | Author's choice, no reply needed |
| **P5** | Question, context or praise | No change expected |

An example of a blocking finding follows.

> **P1** Two terminals can compute different lock keys for the same S3 object.
> Use the resolved object key and add a regression test covering both paths.
