# Where the encryption key is kept

Device passwords are encrypted in the database. The key that opens them is never in the database, so a copy of the database alone gives none of them away. `encryption_key` in the configuration file says where the key is.

The gateway reads it once, when it starts, and keeps it only in memory. If it cannot get the key, it does not start. It never tries another place by itself.

## In a file (the default)

```json
"encryption_key": { "file": "encryption_key" }
```

Make the file with `go run ./cmd/gateway -new-key encryption_key`. Only the gateway's account may read it (`chmod 600`).

## In HashiCorp Vault or OpenBao

Both answer the same requests, so the settings are the same. The key has to be in a key-value store of **version 2**.

1. Make a key as above, or take the one you have. Put it in Vault. For OpenBao, write `bao` instead of `vault`.

   ```bash
   vault kv put -mount=secret device-access-manager key=@encryption_key
   ```

2. Let the gateway read only that. This is the policy:

   ```
   path "secret/data/device-access-manager" { capabilities = ["read"] }
   ```

3. Give the gateway a role (AppRole) with that policy, and put its secret ID in a file with `chmod 600`. The secret ID must work more than once, because the gateway uses it at every start.
4. Change the configuration file:

   ```json
   "encryption_key": {
     "from": "vault",
     "address": "https://vault.example:8200",
     "path": "device-access-manager",
     "role_id": "the-role-id",
     "secret_id_file": "vault_secret_id"
   }
   ```

5. Start the gateway and connect to a device. Keep a safe copy of the key, then delete the file.

| Setting | Meaning |
|---|---|
| `address` | Must be https, except on the same computer |
| `mount` | The key-value store. `secret` if left out |
| `path` | The secret in it |
| `field` | The value in the secret. `key` if left out |
| `role_id`, `secret_id_file` | Sign in with a role |
| `token_file` | Sign in with a token instead, for example one that Vault Agent writes |
| `ca_file` | The company's own certificate authority, if it has one |
| `namespace` | Only if the company uses namespaces |

Good to know:

- Vault is only needed when the gateway starts. Sessions go on if it stops later.
- Someone who controls the running gateway can still use the key. Vault keeps it off the disk and out of backups, and records who read it.
- Moving the key does not change it. There is no command to replace it yet.
- This has been tested with an imitation Vault, not with a real one yet.
