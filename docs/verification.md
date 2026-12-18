# Verification

[Design](design.md) · [Architecture](architecture.md) · [Decisions](adr/README.md)

## Terraform CLI experiments

On 2026-12-19 we tested Terraform CLI 1.16.3 on macOS arm64 with an isolated
home, temporary directories, fake credentials and loopback services. These
results concern Terraform itself. They do not establish compatibility with
live AWS, HCP Terraform or Terraform Enterprise installations.

### Concurrency

Use [`terraform_data`](https://developer.hashicorp.com/terraform/language/resources/terraform-data)
to record a workspace name and per-workspace input without external resources.
Give each invocation a private source copy, `TF_DATA_DIR`, `TF_WORKSPACE` and plan path.

1. Initialize the copies and run `plan -detailed-exitcode -json -out=<path>`
   concurrently. Apply the resulting files concurrently.
2. Compare timestamps from CLI events. The later start preceded the earlier
   finish in both the plan and apply phases.
3. Check exit code 2, persisted outputs, a clean second plan, lock traffic,
   object keys and the absence of remote run requests.

| Backend | Observed result |
| --- | --- |
| Local | `default`, `dev` and `prod` wrote separate original states. The original `prod` selection, `path.cwd` and sibling module references survived |
| Mock S3 | Separate `env:/dev/network.tfstate` and `env:/prod/network.tfstate` objects and lock files |
| Mock HCP or TFE with cloud tags | `network-dev` and `network-prod` matched server names |
| Same API with a remote prefix | CLI names `dev` and `prod` mapped to `network-dev` and `network-prod` |
| Fixed server name | `cloud` used `network-dev` and `remote` used `default` for the same server target |

The API received no configuration version or run creation requests. An
isolated CLI experiment also tested the local-only guard with a mock Remote
response. Terrafin must reject a Remote preflight before execution.

### Boundaries and failures

| Scenario | Observed behavior |
| --- | --- |
| Refresh-only plan with a new output | Exit 2 with `+0 ~0 -0`. Apply updated the output and preserved the resource ID |
| Destroy plan | Resources remained until saved-plan apply. All three workspaces survived |
| Existing S3 lock | CLI failed and state was unchanged |
| Two plans for one state | Applying the first invalidated the second |
| Move and forget | Dry runs left state intact. No local backup was found for the simulated S3 mutations |
| Failed remote save confirmation | Both directories contained independent `errored.tfstate` files. Server locks remained |
| One `SIGINT` during a local provisioner | Exit 1. Both addresses remained even though the lock was released |

## Product acceptance checks

Use these as test cases for each relevant PR. Report automated, manual and
unverified checks separately.

| Area | What must hold |
| --- | --- |
| Discovery | Single root, Git worktrees and non-Git recursion, nested `.tf.json`, symlink loops and permission failures |
| Navigation | Four commands, completion, filters, selection and narrow terminals. Typing `d` in a filter has no side effects |
| Configuration | Flag 3 beats environment 2 beats YAML 4. Invalid options cannot create a session |
| Concurrency | Two sessions, shared-state aliases and independent states. No cross-session credentials or duplicate writes |
| Batches | Every mode, partial failure, no change, target additions and duplicate submissions. Apply only reviewed plans once |
| Real services | Exercise separate S3, HCP Local and TFE Local fixtures. Confirm locks, recovery and zero remote runs. Reject identity and mode changes |
| State | Preview, backup failure, move, forget and safe deletion. Preserve unrelated instances and block active or non-empty targets |
| Unlock | Reject local, active, ambiguous, changed and bulk targets. Verify stale-lock recovery, cancel and audit without retry |
| Lifecycle | Detach during queue, execution and review, resume and interrupt the daemon. Preserve history, never replay mutations |
| Privacy | Check secrets, malicious terminal controls, reconnect ordering, unavailable storage and retention boundaries |
