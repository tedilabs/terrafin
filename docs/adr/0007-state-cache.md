# ADR 0007 · Cache workspace inventories and protect resource details

2026-12-19 · Accepted · [Index](README.md)

## Context

A workspace list should answer how much infrastructure each workspace manages
before the first run. Downloading every state on every visit is expensive.
Two backends can share a workspace name, serial and even a lineage. State can
also contain [plaintext secrets](https://developer.hashicorp.com/terraform/language/manage-sensitive-data)
that a user never intends to view.

## Decision

Separate a disposable, owner-only `inventory.db` from the run journal. Retain
one current entry per physical state across terminals. Give the database and
its journals the same file protections as run history. A cache error
must leave live reads, runs and recovery available.

| Stored in plaintext | Encrypted before SQLite sees it | Excluded from the cache |
| --- | --- | --- |
| Backend identity, validators, serial, lineage, SHA-256, check time, managed instance count, addresses and types | Resource details after masking sensitive attributes, on first inspection | Raw state files, outputs, provider-private bytes, tokens, signed URLs, secret keys and helper responses |

An address can reveal a customer name in a `for_each` key. Protect the whole
directory, including backups. Encryption protects copied cache files. It
cannot protect an unlocked account from code running as that user, a process
memory dump, or visible terminal output. Source state, saved plans and
[recovery files](../architecture.md#storage) have separate lifetimes.

### Inventory and validation

Probe loaded workspaces in the background with bounded concurrency. Project
scanning stays static. Count current managed instances across modules and
indices. Exclude data sources and deposed instances. Distinguish an observed
zero from a pending or failed check. Never spend a run slot, take a state
lock or initialize providers to count resources.

| Backend | Cache identity | Read before reusing an entry |
| --- | --- | --- |
| Local | Canonical original state path | File identity, size, modification and change times. Check again after reading |
| S3 | Endpoint namespace, bucket and resolved object key including any workspace prefix | [Object metadata](https://docs.aws.amazon.com/AmazonS3/latest/API/API_HeadObject.html) including ETag and version ID when present. Bind the download to the observed object |
| HCP Terraform and TFE | Canonical host and permanent workspace ID | [Current state version](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/state-versions) including ID, serial and any available lineage or checksum |

Check access with the current terminal's credentials before reuse. Compare
all available validators for equality. A rollback, same-serial replacement
or changed checksum is a miss. The local file and S3 object contain the
serial inside the body. Use their external validators to avoid reading that
body again. An ETag is an opaque validator. Record a SHA-256 of the actual
bytes on every download. No external validator can detect an unreported
change to those bytes. Fail closed on ambiguous identity or denied access.

Replace changed rows atomically and drop their old details. Ignore superseded
probes and invalidate affected views after a possible write, including a
failed apply. Recheck before showing cached details. Never use an inventory
to approve changes, decide emptiness for deletion or release a lock.

### Protect the key

1. Defer key access until an explicit state inspection. On first use generate
   32 random bytes with Go's `crypto/rand`. Use their SHA-256 fingerprint as
   the opaque key ID so the daemon can detect a mismatched key. Store the key
   under service `io.tedilabs.terrafin.state` and the opaque ID in
   [macOS Keychain](https://developer.apple.com/documentation/security/keychain-services)
   or [Secret Service](https://specifications.freedesktop.org/secret-service-spec/latest/)
   on Linux. Read it back before committing the ID. Use a fresh ID for a new
   database. Roll back unverified new items. Never derive the key from
   login credentials or a machine ID.
2. Keep the key outside SQLite, source trees, command arguments, environment,
   YAML, logs and client messages. Keep key use inside the user's daemon.
   Terraform credentials and [tfvault](0006-credentials-helpers.md) remain
   independent. Loading a workspace list needs no cache key.
3. Use AES-256-GCM through Go's
   [`NewGCMWithRandomNonce`](https://pkg.go.dev/crypto/cipher#NewGCMWithRandomNonce).
   Store its nonce and authentication tag with the ciphertext. Bind the
   format, key ID, physical state, revision, state digest and rendering
   context as authenticated data. Reject a swapped, corrupt or outdated
   payload. Reserve each encryption in SQLite and stop before 2³² uses.
   Keep the unlocked key scoped to one operation. A 15-second timeout
   bounds each unlock. At most one OS request is outstanding. A denied or
   timed-out read suppresses a second prompt to store the live result.
   Retry on the next explicit inspection. Roll back a new item if its
   creation finishes after the requesting inspection was canceled.
4. Obtain display values from `terraform show -json` only on demand. Mask
   provider-marked sensitive fields before encryption. Save the result only
   when the backend revision is stable across the read. A verified hit can
   then serve a subsequent inspection. Never write a plaintext fallback to
   the cache, its journal or a temporary file. Use the key store only
   under the operating system account's normal state directory. The demo
   and isolated homes have memory-only detail views.

### Failure, loss and rotation

| Situation | Operator experience |
| --- | --- |
| Key store missing, locked, denied or timed out | Keep inventory available. Allow live inspection in memory. Skip detail caching and explain why without including provider diagnostics |
| Existing key missing, malformed or wrong | Leave the original key ID alone. Skip decryption. A copied database alone cannot recover details |
| Authentication failure or stale context | Reject the cached value. Use a fresh authorized read |
| Rotation or permanent loss | Follow the [cache reset procedure](#reset-the-detail-cache) to retire the exact key and rebuild from live state |

### Reset the detail cache

Use this procedure for deliberate rotation or permanent key loss. For a
temporary lock, unlock the desktop key store and retry `s` first.

1. Finish active work and resolve pending reviews. Detach all clients with
   `q`. Allow at least 30 idle seconds and verify that the user's
   `terrafin __daemon` process has exited. Keep Terrafin closed during the
   reset.
2. Before deleting anything, record the key ID. This read-only query returns
   the 64-character fingerprint. It cannot retrieve the secret key.

   ```sh
   sqlite3 -readonly "$HOME/.local/state/terrafin/inventory.db" \
     'SELECT id FROM cache_key WHERE slot = 1;'
   ```

3. In Keychain Access or the Linux Secret Service manager, match **both**
   service `io.tedilabs.terrafin.state` and the ID as the account or username.
   Retire only that exact item. If it is already missing, continue. If the
   query returns no ID or the item is ambiguous, leave the key store alone.
4. In `~/.local/state/terrafin/` remove only `inventory.db` and any
   `inventory.db-wal`, `inventory.db-shm` and `inventory.db-journal` files.
   Preserve `terrafin.db`, its sidecars, `work/` and `recovery/`. Leave
   Terraform's own state and credentials untouched.
5. Run `terrafin` in the project directory. Open a populated workspace on a supported
   backend and press `s` with the key store available. Expect `encrypted
   locally`, then `verified cache` after closing and reopening the view.
   If it shows `memory only`, check desktop key access and backend support.

Rotation discards replaceable data. It needs no export or passphrase and
leaves run history, plans and recovery intact. A new key cannot revoke access
to old copies held together with their old key. Follow the
[OWASP key separation guidance](https://cheatsheetseries.owasp.org/cheatsheets/Cryptographic_Storage_Cheat_Sheet.html)
when backing up the machine.

## Alternatives and consequences

A key next to the database would travel with a copied directory. A passphrase
would require unlocking during unattended use. Encrypting raw state on every
load would retain unnecessary secrets and could prompt during startup.
On-demand encryption trades the first detailed read for a smaller exposure
and an uninterrupted workspace list.

Test cold and warm loads, identical serials with changed validators, missing
permissions, interrupted writes, unavailable key stores, swapped rows and
corrupt ciphertext. Search database files and journals for sentinel secrets.
Use a disposable test key store throughout automated verification.
