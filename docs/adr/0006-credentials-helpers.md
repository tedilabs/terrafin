# ADR 0006 · Resolve hosted credentials through Terraform helpers

2026-12-19 · Accepted · [Index](README.md)

[Hosted preflight](0001-local-execution.md#hcp-and-tfe-preflight) needs
credentials before Terraform starts. Daemon credentials could select the
wrong account. Follow [Terraform's lookup order](https://developer.hashicorp.com/terraform/cli/config/config-file#credentials-source-priority-order)
in the requesting terminal.

1. Check the host-specific `TF_TOKEN_*` variable.
2. Look for a matching `credentials` block in `~/.terraformrc` or
   `~/.terraform.d/*.tfrc` and `*.tfrc.json`. If `TF_CLI_CONFIG_FILE`
   is set, read only that file.
3. Use the configured `credentials_helper`. Resolve the executable
   `terraform-credentials-<name>` under `~/.terraform.d/plugins` or its
   `<os>_<arch>` subdirectory. Pass the configured arguments followed by
   `get` and the hostname. Allow up to 90 seconds for the lookup.

An installed `tfvault` helper can take a profile argument.

```hcl
credentials_helper "tfvault" {
  args = ["--profile", "work"]
}
```

Terrafin shares a lookup only within one hosted project load, omits helper
output from history and rechecks the credential fingerprint before writing.
Terraform resolves its own credentials. Keep temporary configuration
available until detached work finishes. After token rotation, plan again.
