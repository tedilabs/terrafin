# ADR 0006 · Resolve hosted credentials through Terraform helpers

2026-12-19 · Accepted · [Index](README.md)

Terrafin needs credentials before starting Terraform to verify
[hosted workspace identity and mode](0001-local-execution.md#hcp-and-tfe-preflight).
Use the [Terraform CLI credential order](https://developer.hashicorp.com/terraform/cli/config/config-file#credentials-source-priority-order)
in the requesting terminal. Sharing the daemon's credentials could select
the wrong account.

1. Check the host-specific `TF_TOKEN_*` variable.
2. Look for a matching `credentials` block in `~/.terraformrc` or
   `~/.terraform.d/*.tfrc` and `*.tfrc.json`. If `TF_CLI_CONFIG_FILE`
   is set, read only that file.
3. Use the configured `credentials_helper`. Resolve the executable
   `terraform-credentials-<name>` under `~/.terraform.d/plugins` or its
   `<os>_<arch>` subdirectory. Pass the configured arguments followed by
   `get` and the hostname. Allow up to 90 seconds for the lookup.

For example, an existing tfvault installation might use this CLI configuration.

```hcl
credentials_helper "tfvault" {
  args = ["--profile", "work"]
}
```

Check `tfvault status` in the launching shell. Approve only password manager
prompts you expect. Use `Ctrl+L` to retry workspace discovery after restoring
access. Keep temporary configurations available until detached work finishes.

Terrafin leaves Terraform to resolve its own credentials. It shares a lookup
within one hosted project load, keeps helper output out of history and checks
the credential fingerprint again before a write. After rotating a token,
prepare a new plan.
