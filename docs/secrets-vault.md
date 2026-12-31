# 🔐 Secrets & OpenBao Vault (The Praetorian Guard)

**The Praetorian Guard** is Gubernator's built-in secret management subsystem. It stores encrypted secrets in the Manager's SQLite database (**AES-256-GCM**) and optionally integrates with an **OpenBao** (open-source Vault-compatible) server running on `gbnt-net`.

---

## 1. Architecture & Storage Modes

| Mode | Storage Backend | When to Use |
| :--- | :--- | :--- |
| **Built-in Encrypted Store (always on)** | Manager SQLite encrypted with AES-256-GCM (`GBNT_VAULT_KEY`) | Simple single-cluster secrets without extra containers |
| **OpenBao Vault Module (`v5.7.2+`)** | Dedicated OpenBao KV v2 container on `gbnt-net` (`http://vault.gbnt.local:8200`) + SQLite metadata | Hierarchical per-path secret namespaces, Vault-compatible APIs, and scoped access tokens (`bao-*`) |

Enabling OpenBao automatically syncs DNS (CoreDNS) and ingress (Caddy) and mirrors newly created/rotated secrets to OpenBao KV v2.

---

## 2. Scopes, Rotation & Collision Protection (`v5.9.0+`)

Every Praetorian secret has a **name** (`^[A-Za-z0-9][A-Za-z0-9_./-]{0,127}$`) and a **scope**:

* **`global`**: readable by every stack in the cluster (default when creating a *new* secret without `--scope`).
* **`<stack-name>`**: readable only by services belonging to that stack.

### Rotation Behavior
* Omitting `--scope` when updating an existing secret **preserves its current scope** so rotating a stack secret never accidentally exposes it as `global`.
* Passing the **same** `--scope` rotates the secret in place and increments its `version`.

### Cross-Scope Name Collision Protection (`409 Conflict`)
Secret names are unique across the built-in store. Starting in **`v5.9.0`**, attempting to save a secret whose name already exists in a **different** scope is rejected **before** encrypting or syncing to OpenBao:

* **HTTP status:** `409 Conflict` (both `/v1/secrets` and `/api/secrets`)
* **Behavior:** Leaves the existing secret untouched and asks you to choose a distinct name (for example `<scope>_<name>`) or rotate the secret inside its existing scope.
* **Tip:** If you need hierarchical per-path secret namespaces across multiple stacks, enable the **OpenBao Vault** module (`gbnt secret enable` or **Dashboard → Vault / OpenBao**).

---

## 3. CLI Reference (`gbnt secret`)

```bash
# Module lifecycle (OpenBao on gbnt-net)
gbnt secret status
gbnt secret enable
gbnt secret disable

# Secret CRUD (plaintext values are never returned by ls)
gbnt secret ls                        # list all scopes
gbnt secret ls --scope payments       # filter by stack scope
gbnt secret set DB_PASSWORD 's3cr3t!' --scope payments
gbnt secret set DB_PASSWORD 'r0t4t3!' # rotates in place, keeps scope "payments"
gbnt secret rm DB_PASSWORD
```

---

## 4. Injecting Secrets into Compose Stacks

Use `${secret:NAME}` inside `environment` values or the Gubernator secret labels:

```yaml
services:
  api:
    image: myapp:1.0
    environment:
      DATABASE_URL: "postgres://app:${secret:PAYMENTS_DB_PASS}@db.gbnt.local/app"
    labels:
      gbnt.secrets: "API_KEY"
      gbnt.secret.CUSTOM_JWT: "JWT_SECRET"
      gbnt.secret.vault_addr: "true"   # injects VAULT_ADDR and BAO_ADDR
```

> **Note:** Standard `${VARIABLE}` shell interpolation is not performed on Compose files and is reported as a warning on deploy. `${secret:NAME}` is always supported.
