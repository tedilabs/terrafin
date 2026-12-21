# ADR 0007 · Cache workspace inventories and protect resource details

2026-12-19 · Accepted · [Index](README.md)

Reading every state on every visit is expensive. A name and serial alone
cannot distinguish backends or detect a replaced state. Keep one revision
per physical state in an owner-only, disposable `inventory.db`. A cache
failure leaves live reads, runs and recovery available.

## Inventory and validation

Check access and version with the acting terminal's credentials before
reuse. Download changed state only when needed. An inventory check reads
at most 64 MiB. Unreadable, unsupported or ambiguous state leaves the count
unknown. A cached count never authorizes a write, deletion or unlock.

| Backend | Identity | Version check |
| --- | --- | --- |
| Local | Canonical original state path | File identity, size, modification and change times, checked again after reading |
| S3 | Endpoint, region, bucket and full key | ETag, version ID, size, modification time and available checksums. Fetch with `If-Match` |
| HCP Terraform or TFE | Host and permanent workspace ID | State version ID, serial and available lineage and checksums |

For a hosted state download, send the token only to the configured HTTPS
host and port at `/api/state-versions/<version-id>/hosted_state` for the
requested version. Strip authorization and referrer headers on redirects.

## Editing a displayed instance

Match the address and workspace to a read in the requesting terminal.
Recheck the backend revision before offering a move, forget, taint or
untaint preview. If only the CLI can read state, compare a digest of the
full `terraform show -json` output in memory. Masked values cannot identify
an instance. At confirmation, compare the complete `state pull` snapshot
with the preview again. A mismatch requires a new selection.

## What persists

- **Plaintext** includes backend identity, version metadata, serial, lineage,
  digest, check time, counts, addresses and types. A `for_each` key can
  reveal a customer name. Protect the [whole directory](../architecture.md#storage).
- **Encrypted details** come from an explicit [state inspection](../tui.md#state).
  Mask Terraform-marked sensitive attributes before saving. Require stable
  state across the read. Never cache raw state, outputs, provider-private
  bytes, tokens, helper responses or signed URLs.
- **Key storage** uses macOS Keychain or Linux Secret Service under the
  user's normal home. Verify a random 32-byte key by reading it back.
  SQLite holds its SHA-256 fingerprint and usage counter. If the store is
  unavailable or the key is wrong, keep live details in memory only.

Use AES-256-GCM with a random nonce. Authenticate the format, key ID, state
identity and revision, digest, address index and rendering context including
the source, environment and CLI version. Reserve each use before encryption
and stop before 2³² uses. Reject corrupt or mismatched details and read
again. Keeping the key outside SQLite protects a copied cache. It cannot
protect an unlocked account or visible terminal output.

## Reset the detail cache

For a temporary lock, unlock the desktop key store and retry `s`. For
deliberate rotation or permanent key loss, follow these steps.

1. Finish work and resolve pending reviews. Detach all clients with `q`,
   wait at least 30 idle seconds and verify that `terrafin __daemon` has
   exited. Keep Terrafin closed.
2. Record the key fingerprint before removing anything.

   ```sh
   sqlite3 -readonly "$HOME/.local/state/terrafin/inventory.db" \
     'SELECT id FROM cache_key WHERE slot = 1;'
   ```

3. In the desktop key manager, retire only the item matching both service
   `io.tedilabs.terrafin.state` and that fingerprint as account or username.
   Leave the key store alone if the ID is absent or ambiguous.
4. In `~/.local/state/terrafin/` remove only `inventory.db` and any
   `inventory.db-wal`, `inventory.db-shm` and `inventory.db-journal` files.
   Preserve `terrafin.db`, its sidecars, `work/` and `recovery/`.
5. Reopen a supported, populated workspace and press `s`. With key access,
   expect `encrypted locally`, then `verified cache` on a second inspection.

A fresh key cannot revoke access to old copies held with their old key.
