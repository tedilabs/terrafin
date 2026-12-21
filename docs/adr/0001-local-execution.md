# ADR 0001 · Run Terraform locally

2026-12-19 · Accepted · [Index](README.md)

Use the [local Terraform CLI](../architecture.md#terraform-cli-selection)
for every supported backend. This lets operators supply credentials and
inputs locally and avoids a second execution queue and approval process.

| Configuration | CLI workspace | State file, object key or server workspace |
| --- | --- | --- |
| Local with default paths | `dev` | `terraform.tfstate.d/dev/terraform.tfstate` |
| S3 with `key = "net.tfstate"` | `default` | `net.tfstate` |
| Same S3 backend with the default prefix | `dev` | `env:/dev/net.tfstate` |
| `cloud` selecting `network-dev` by name or tags | `network-dev` | `network-dev` |
| `remote` with `workspaces.name = "network-dev"` | `default` | `network-dev` |
| `remote` with `workspaces.prefix = "network-"` | `dev` | `network-dev` |

The CLI name selects the variable file (`default.tfvars` and `dev.tfvars`
in the last two rows). Confirmations show the full server name.

## HCP and TFE preflight

Resolve the selector with [local credentials](0006-credentials-helpers.md).
Require an unambiguous mapping to an existing workspace. Verify its
permanent ID, Local execution mode and state read permission before
initialization and execution. Never change server mode or create a
missing workspace.

Hosted runs depend on Terraform 1.16.3 and `TF_FORCE_LOCAL_BACKEND=1`.
Supply inputs locally. Terrafin does not inject server variables or
variable sets.
