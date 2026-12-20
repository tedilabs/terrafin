# ADR 0006 · Resolve hosted credentials through Terraform helpers

2026-12-19 · Accepted · [Index](README.md)

## Context

Terrafin queries HCP Terraform and Terraform Enterprise before the CLI starts.
The original preflight in [ADR 0001](0001-local-execution.md#hcp-and-tfe-preflight)
could reject a valid Terraform login when a password manager held the token.
This decision replaces the credential lookup rule in that ADR.

## Decision

Keep project scans static. For hosted workspace discovery and run checks,
follow the [Terraform CLI credential order](https://developer.hashicorp.com/terraform/cli/config/config-file#credentials-source-priority-order).

1. Use the submitting terminal's host-specific `TF_TOKEN_*` variable.
2. Look for a matching `credentials` block in `~/.terraformrc` and
   `~/.terraform.d/*.tfrc` or `*.tfrc.json`, including the login file.
   Setting `TF_CLI_CONFIG_FILE` selects that file alone.
3. Otherwise use the configured [credentials helper](https://developer.hashicorp.com/terraform/internals/credentials-helpers).
   Resolve `terraform-credentials-<name>` in `~/.terraform.d/plugins` or
   its `<os>_<arch>` subdirectory. Pass the configured arguments separately,
   followed by `get` and the validated hostname. Use the terminal's environment.
   Only the lookup operation is supported.

For example, an existing [tfvault](https://github.com/tedilabs/tfvault)
installation might have this block in `~/.terraformrc`.

```hcl
credentials_helper "tfvault" {
  args = ["--profile", "work"]
}
```

The helper receives `--profile work get app.terraform.io` for the default
HCP host. `tfvault status` reports the effective profile without printing a
token. If using `tfvault exec`, keep its temporary configuration available
until work finishes. Use a persistent CLI configuration for detached runs.

## Alternatives and consequences

Exporting tokens to every subprocess would expose them to unrelated commands.
Instead, Terraform resolves its own credentials. Terrafin does not export
helper tokens, capture helper diagnostics in the journal or cache credentials
across terminals. A review keeps an in-memory digest to reject a different
token at the next preflight. Recheck the profile and prepare a new review
after a rotation.

Helpers may prompt through a password manager. A lookup has a 90-second
limit. Cancellation stops the processes in that lookup's process group.
A missing executable, empty result or invalid response stops the operation.
Use `Ctrl+W` to reload workspaces after restoring access.
