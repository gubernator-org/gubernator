# SPEC-rollout-git-volumes.md — Stack Rollback/Rollforward, Zero-Downtime Caddy & Git-Backed Volumes

## 1. Overview

Gubernator `v5.2.0` introduces three tightly integrated capabilities for production stack lifecycles:

1. **Stack Revisions (Rollback & Rollforward)**: Immutable revision history per stack capturing the exact Compose YAML, resolved Docker image digests (`sha256:...`), and exact Git commit SHAs of mounted volumes. Supports forward and backward navigation (`v1 -> v2 -> v3`, rollback to `v2`, rollforward to `v3`, non-destructive branching `v2 -> v4` with `parent_revision=2`).
2. **Zero-Downtime Rollouts with Caddy & CoreDNS**: Automatic **Blue-Green** deployments (with warm standby enabled by default for instant <1s rollback) and **Rolling Updates** with readiness probes, Preview URLs (`<slot>.<ingress.host>`), and manual promotion gates.
3. **Git-Backed Volumes (`gbnt.git.*`)**: Declarative Labels-First configuration to sync container volumes from Git repositories using immutable `release-dir` mounts (Blue and Green serve different commits simultaneously) or `inplace` updates with `post_reload`, backed by an AES-256-GCM encrypted `GitCredential` Vault.

---

## 2. Labels-First Declarative Reference

### 2.1 Zero-Downtime Rollout Labels (`gbnt.deploy.*`)

| Label | Default | Values / Description |
| --- | --- | --- |
| `gbnt.deploy.strategy` | `auto` | `auto` (Blue-Green when `ingress.host` is present without static host ports on single-node, else `recreate`), `blue-green`, `rolling`, `recreate` |
| `gbnt.deploy.health_uri` | `gbnt.caddy.health_uri` or TCP check | HTTP path probed for 2xx/3xx readiness (e.g. `/health`) |
| `gbnt.deploy.health_timeout` | `30s` | Per-attempt/overall readiness deadline |
| `gbnt.deploy.health_retries` | `5` | Maximum probe attempts before failing rollout |
| `gbnt.deploy.health_interval` | `2s` | Delay between probe attempts |
| `gbnt.deploy.drain_grace` | `10s` | Connection draining wait time after Caddy reload |
| `gbnt.deploy.keep_standby` | `true` | Keep previous Blue/Green slot running (`traffic_state=standby`) for instant <1s rollback |
| `gbnt.deploy.auto_promote` | `true` | Auto-switch traffic after healthcheck passes. When `false`, exposes `<slot>.<ingress.host>` and waits in `awaiting_promotion` |
| `gbnt.deploy.batch_size` | `1` | Number of tasks replaced per rolling wave |
| `gbnt.deploy.max_surge` | `1` | Extra tasks allowed during a rolling wave |
| `gbnt.deploy.delay` | `5s` | Pause between rolling waves |
| `gbnt.deploy.failure_action` | `rollback` | Action on rolling batch failure: `rollback` or `pause` |

### 2.2 Git-Backed Volume Labels (`gbnt.git.*`)

Simple form (single repository per service):

```yaml
services:
  web:
    image: nginx:alpine
    volumes:
      - /var/contenedores/mi-web/www:/usr/share/nginx/html:ro
    labels:
      - "ingress.host=mi-web.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.strategy=blue-green"
      - "gbnt.git.repo=https://github.com/org/mi-web.git"
      - "gbnt.git.branch=main"
      - "gbnt.git.path=/var/contenedores/mi-web/www"
      - "gbnt.git.subpath=dist"
      - "gbnt.git.auth=github-prod"
      - "gbnt.git.strategy=release-dir"
      - "gbnt.git.sync=on-deploy"
      - "gbnt.git.interval=5m"
      - "gbnt.git.post_reload=nginx -s reload"
```

Multi-repository form (multiple Git volumes in the same service): prefix keys with a zero-based index (`gbnt.git.0.repo`, `gbnt.git.0.path`, `gbnt.git.1.repo`, `gbnt.git.1.path`, etc.).

> **Security Rule**: Tokens (PAT) and SSH private keys are **NEVER** stored in Compose labels. Labels reference only the credential alias (`gbnt.git.auth=<name>`) stored encrypted with AES-256-GCM in the `git_credentials` table.

---

## 3. Revision Lifecycle & Non-Destructive History

- Each deploy/redeploy/rollback/rollforward/git-sync records an immutable `StackRevision` row linked by `StackName` (and re-linked to current `StackID` when `recreate` rotates IDs).
- `Stack.CurrentRevision` points to the active revision; `Stack.LatestRevision` tracks the highest revision number.
- **Rollback**: Moves pointer to `to_revision` (default `CurrentRevision - 1`). If warm `standby` tasks for `to_revision` are already running and healthy, switches traffic atomically in <1s via Caddy/CoreDNS reload. Otherwise performs a cold restore using the stored YAML (with optional pinned image digests) and exact recorded Git commit SHAs.
- **Rollforward**: Available whenever `CurrentRevision < LatestRevision`. Defaults to `CurrentRevision + 1`.
- **Non-destructive edit after rollback**: Deploying a new Compose while at `v2` (when `v3` exists) creates `v4` with `ParentRevision = 2`, keeping `v3` intact.

---

## 4. Network Isolation & Multi-Host Ordering

### 4.1 Task `TrafficState`
Each `db.Task` tracks:
- `Revision` (int)
- `Slot` (`"blue"`, `"green"`, `""`)
- `TrafficState` (`""`/`"serving"`, `"verifying"`, `"preview"`, `"draining"`, `"standby"`)

Legacy rows with empty `TrafficState` are treated as `"serving"` so upgrades never drop live routes.

### 4.2 Caddy & CoreDNS Filtering
- Production routes in `aqueducts.GenerateCaddyfile()` and `aqueducts.GenerateHostsFile()` include **ONLY** tasks with `status = 'running'` and `TrafficState` in `("", "serving")`.
- Preview routes (`<slot>.<ingress.host>`, e.g. `green.app.gbnt.local`) are generated when tasks have `status = 'running'` and `TrafficState = "preview"`.
- During `verifying` or `preview`, containers attach ONLY slot-scoped Docker DNS aliases (`<svc>-<slot>`, `<svc>-<slot>.<stack>`, `<svc>-<slot>.gbnt.local`) on `gbnt-net`, preventing premature internal DNS round-robin.

### 4.3 Multi-Host Reload Order
1. Probe readiness of incoming slot containers locally on Manager or via SSH on target Worker.
2. Synchronize & reload **Worker Caddyfiles FIRST** (synchronously confirming reload).
3. Update & reload **Manager Caddyfile and CoreDNS**.
4. Wait `drain_grace`; transition old slot to `standby` (if `keep_standby=true`) or stop & remove containers.

---

## 5. Git Volume Sync Modes & Distribution

- All `git` network operations (`ls-remote`, `fetch`, `archive`) execute **exclusively on the Manager** so credentials never leave the control plane.
- Bare mirror cache stored at `/var/contenedores/.gbnt-git-cache/<stack>/<repo-hash>.git`.
- **`release-dir` (default)**: Extracts exact commit (and optional `subpath`) via `git archive` into `/var/contenedores/<stack>/releases/rev-<N>-<shortSHA>/<slug>/`. Containers mount this immutable directory directly; atomic symlink `<path> -> <releaseDir>` is updated upon promotion. Old releases beyond the last 10 revisions are pruned.
- **`inplace`**: Extracts commit directly into `<path>` and optionally executes `gbnt.git.post_reload` inside running containers.
- **Multi-node distribution**: If `/var/contenedores` is backed by a shared storage pool (GlusterFS / NFS / CIFS), a single Manager export serves all nodes. Otherwise, the Manager transfers the release archive to target Workers via `tar | ssh`.

---

## 6. 3-Layer Update Detection

Gubernator detects updates across three independent layers (Git for Compose is optional):
1. **Compose definition**: SHA-256 of local draft vs active revision `ComposeSHA256`, or optional remote GitOps Compose repo (`git_compose_repo`, `git_compose_branch`, `git_compose_path`).
2. **Container image digests**: Lightweight registry manifest inspection (`docker manifest inspect`) comparing remote `sha256:...` against `StackRevision.ImageDigests`.
3. **Git-backed volumes**: `git ls-remote` comparing remote branch/tag SHA against `StackRevision.GitSnapshots`.

---

## 7. API & CLI Summary

- `GET /v1/stack/:id/revisions` & `GET /v1/stack/:id/revisions/:rev` (diff)
- `POST /v1/stack/:id/rollback` & `POST /v1/stack/:id/rollforward`
- `POST /v1/stack/:id/promote`, `POST /v1/stack/:id/abort`, `POST /v1/stack/:id/prune-standby`
- `GET /v1/stack/:id/rollout-status` & `GET /v1/stack/:id/updates`
- `POST /v1/stack/:id/git-sync` & `POST /v1/stack/:id/webhook` (HMAC validated)
- `GET/POST/DELETE /v1/git/credentials` & `POST /v1/git/test`
- CLI parity under `gbnt stack [history|rollback|rollforward|promote|abort|prune-standby|updates|git-sync]` and `gbnt git cred [ls|add|rm|test]`.
