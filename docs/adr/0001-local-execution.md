# ADR 0001 · Run Terraform locally

2026-12-19 · Accepted · [Index](README.md)

## Context

State storage and execution location are independent. Depending on the
[server's execution mode](https://developer.hashicorp.com/terraform/cloud-docs/workspaces/settings),
a CLI invocation could delegate planning and applying to a remote worker.
Terrafin manages only local execution.

## Decision

A Go core starts the user's Terraform CLI. Support local files, S3, HCP
Terraform and Terraform Enterprise (TFE) in Local mode. Never change a
workspace's mode or start a remote run.

| Configuration | CLI workspace | State location |
| --- | --- | --- |
| `local`, default paths | `dev` | Original `terraform.tfstate.d/dev/terraform.tfstate` |
| `s3` with `key = "net.tfstate"` | `default` / `dev` | `net.tfstate` / `env:/dev/net.tfstate` with default prefix |
| `cloud` with `workspaces.name = "network-dev"` | `network-dev` | Server workspace `network-dev` |
| `cloud` with `workspaces.tags = ["network"]` | `network-dev` | Matching `network-dev` in scope |
| `backend "remote"` with `workspaces.name = "network-dev"` | `default` | Server workspace `network-dev` |
| `backend "remote"` with `workspaces.prefix = "network-"` | `dev` | Server workspace `network-dev` |

Resolve [`cloud` blocks](https://developer.hashicorp.com/terraform/language/terraform) and
[`remote` backends](https://developer.hashicorp.com/terraform/language/backend/remote)
separately. Show ambiguous mappings and prevent duplicate runs.

### HCP and TFE preflight

1. Resolve the configured hostname, organization, project and workspace
   selector. Follow [Workspaces API](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces)
   pagination and confirm the immutable ID, full name and effective mode.
2. Check identity and Local mode before initialization and execution. Block
   Remote, Agent, inaccessible and unknown modes, missing targets and a new
   ID under the same name. Do not create or retag workspaces during discovery.
3. Guard against mode changes between preflight and execution. Terraform 1.16.3's
   [cloud](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/cloud/backend.go)
   and [remote](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/backend/remote/backend.go)
   implementations recognize `TF_FORCE_LOCAL_BACKEND=1`. This is internal
   behavior. Permit execution only for tested combinations, setting the
   variable on child processes only. Otherwise offer diagnostics.
4. Read [CLI credentials](https://developer.hashicorp.com/terraform/cli/config/config-file)
   from host-specific `TF_TOKEN_*` variables, a literal `credentials` block
   in `~/.terraformrc` or the JSON file created by `terraform login`.
   `TF_CLI_CONFIG_FILE` selects an explicit configuration. Discovery does
   not execute credential helpers. Replan after changing CLI configuration.
5. Supply variables locally. Workspace variables and variable sets are not
   injected by Terrafin. Disable deletion for fixed-name mappings.

## Alternatives and consequences

Remote execution introduces a second queue and approval and cancellation
semantics. Embedding Terraform internals makes matching project-specific CLI
versions harder. Keep the CLI as the execution engine and record version
compatibility in the [verification guide](../verification.md).
