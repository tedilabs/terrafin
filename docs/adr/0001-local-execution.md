# ADR 0001 · Run Terraform locally

2026-12-19 · Accepted · [Index](README.md)

State can live remotely even when the operator needs local credentials,
tools and approval. Run the [selected Terraform CLI](../architecture.md#terraform-cli-selection)
on the operator's machine for every supported backend. Delegating execution
would introduce a second queue and approval process.

| Configuration | CLI workspace | State file, object key or server workspace |
| --- | --- | --- |
| Local with default paths | `dev` | `terraform.tfstate.d/dev/terraform.tfstate` |
| S3 with `key = "net.tfstate"` | `default` | `net.tfstate` |
| Same S3 backend with the default prefix | `dev` | `env:/dev/net.tfstate` |
| `cloud` selecting `network-dev` by name or tags | `network-dev` | `network-dev` |
| `remote` with `workspaces.name = "network-dev"` | `default` | `network-dev` |
| `remote` with `workspaces.prefix = "network-"` | `dev` | `network-dev` |

The CLI name determines the extra variable file. For the last two examples,
use `default.tfvars` and `dev.tfvars` respectively. The full server name
appears in the location and confirmation.

## HCP and TFE preflight

Use [local credentials](0006-credentials-helpers.md) to resolve the host,
organization, project and workspace selector. Verify the permanent workspace
ID and Local execution mode before initialization and execution. Reject
ambiguous mappings, changed identities, unknown modes, Remote and Agent
execution. Never switch the server's mode or create a missing workspace.

For hosted runs, require Terraform 1.16.3 and set `TF_FORCE_LOCAL_BACKEND=1`
on Terraform children. This relies on version-specific CLI behavior. Supply
inputs locally. Terrafin does not inject server variables or variable sets.
