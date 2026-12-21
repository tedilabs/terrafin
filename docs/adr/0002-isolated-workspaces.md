# ADR 0002 · Isolate workspaces and serialize access to each state

2026-12-19 · Accepted · [Index](README.md)

A shared working directory risks selecting the wrong workspace or losing
a failed upload. A project-wide lock would serialize independent plans.
Use one private working directory per workspace job and serialize conflicts
by physical state.

## Prepare a working directory

- Pin a digest per root at submission. Copy uncommitted changes, variable
  files, `.terraform.lock.hcl` and relative modules in their original layout.
  Exclude state, Terraform data, Git metadata and Terrafin storage. Reject
  input drift and layouts that cannot be reproduced.
- Start Terraform in the original root with `-chdir` pointing to the copy.
  Set `TF_DATA_DIR` per job and pass `TF_WORKSPACE` only where safe. For S3,
  initialize without a selection to avoid recreating a deleted workspace.
  Resolve local state against the original root. Leave its selection intact.
- Initialize with a read-only lock file, [coordinate provider installs](0009-concurrent-provider-init.md)
  and keep each changed plan's directory through apply.

## Scheduling

| Scope | Jobs that must wait for one another |
| --- | --- |
| Local | Same canonical state file |
| S3 | Same bucket and resolved object key |
| HCP Terraform or TFE | Same canonical host and permanent workspace ID |
| Project | Init, upgrade, format, validate and workspace deletion exclude other jobs in the same root |

The [scheduler](0008-shared-runs.md) preserves submission order for conflicts.
Deletion needs both project and state access. External writers still require
backend locks, including S3 lockfiles or DynamoDB locking. Copies cost time
and disk space. Providers and provisioners retain host access, and independent
states can manage the same external object.
