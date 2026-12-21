# ADR 0002 · Isolate workspaces and serialize access to each state

2026-12-19 · Accepted · [Index](README.md)

Switching workspaces in a shared directory risks selecting the wrong state
or overwriting another job's `errored.tfstate`. Locking the whole project
would serialize independent plans. Instead, isolate workspace jobs and
order conflicts by their underlying state.

## Prepare a working directory

- Pin a digest of each root at plan submission. Copy the working files,
  including uncommitted changes, variable files, `.terraform.lock.hcl` and
  relative local modules in their original layout. Exclude state, Terraform
  data directories, Git metadata and Terrafin storage. Reject input drift
  or a layout that cannot be reproduced.
- Start each child in the original root and pass `-chdir` to its private copy.
  Set `TF_WORKSPACE` and `TF_DATA_DIR` per child. Read the original selection
  for display and deletion checks. Preserve it throughout the run.
- Initialize with a read-only dependency lock file and
  [coordinate shared provider installs](0009-concurrent-provider-init.md).
  Resolve local state paths against the original project, even for an
  implicit local backend. Keep each changed plan's directory through apply.

## Scheduling

| Scope | Jobs that must wait for one another |
| --- | --- |
| Local | Same canonical state file |
| S3 | Same bucket and resolved object key |
| HCP Terraform or TFE | Same canonical host and permanent workspace ID |
| Project | Init, upgrade, format, validate and workspace deletion exclude other jobs in the same root |

The [scheduler](0008-shared-runs.md) preserves submission order for conflicts.
Deletion requires both project and state access. Keep Terraform's own backend
locks for external coordination. Require S3 lockfiles or DynamoDB locking.

Copies cost disk space and time. Providers and provisioners can still access
the host, and independent states can still manage the same external object.
