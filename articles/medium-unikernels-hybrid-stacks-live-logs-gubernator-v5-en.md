# Running Docker Containers and Unikernels Side by Side in One docker-compose.yml

*How Gubernator v5.1 unifies Docker containers, Unikraft/KraftKit unikernels, and Hybrid stacks in a single orchestrator — with live WebSocket log streaming, multi-host watchdog reconciliation, and sticky zero-downtime redeploys.*

![Dual-Runtime Orchestrator: Docker Containers and Unikernel MicroVMs United](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/gubernator_v5_unikernels_cover.jpg)
*Gubernator v5.1 bridges standard OCI containers and lightweight Unikraft/KraftKit microVMs inside a single control plane.*

Modern infrastructure often pushes teams into an unnecessary all-or-nothing trade-off:

* Stick exclusively to **Docker containers** for rich ecosystems, stateful databases like PostgreSQL, and familiar tooling.
* Or adopt **Unikernels** (single-address-space microVMs powered by Unikraft and KraftKit) for minimal attack surfaces and fast edge proxies—only to inherit a completely separate toolchain, deployment workflow, and monitoring plane.

Real applications rarely fit neatly into one mold. Your **NGINX edge gateway or Redis cache** makes an ideal stripped-down Unikernel, while your **database or stateful backend** belongs in a standard Docker container.

With **[Gubernator](https://github.com/gubernator-org/gubernator) `v5.0` through `v5.1.0`**, both runtimes coexist cleanly on the same nodes, declared in the **same `docker-compose.yml`**, inspected through **real-time WebSocket log streams**, and updated across multi-host clusters with **zero downtime**.

---

## Dual-Runtime Architecture: Two Engines, One Control Plane

Gubernator deploys as a portable Go binary in a **Manager + Centurion Worker** cluster topology. Since `v5.0`, every Centurion node can run **Docker Engine** and **KraftKit (`0.13.1`) + QEMU/KVM** side by side and advertise `docker,unikernel` capabilities to the scheduler:

```text
                docker-compose.yml (Docker / Unikernel / Hybrid)
                                       │
                                       ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                   Gubernator Manager (API :4000 / UI :4001)                 │
│  • Dual-Runtime Parser (runtime:, x-gbnt-runtime:, gbnt.unikernel.* labels) │
│  • Placement Constraints + Sticky-vs-Spread Watchdog Reconciliation         │
│  • Schedule-Before-Teardown Atomic Stack Redeploy (Docker + gbnt-uk-*)      │
│  • Live WebSocket Log Multiplexer (/api/task/:id/logs/stream)               │
└──────────────────┬───────────────────────────────────┬──────────────────────┘
                   │ Docker API + SSH/KraftKit         │
                   ▼                                   ▼
┌──────────────────────────────────┐ ┌────────────────────────────────────────┐
│   node-local-manager (Manager)   │ │      node-gbnt-worker1 (Worker)        │
│   Runtimes: docker, unikernel    │ │      Runtimes: docker, unikernel       │
│  ┌─────────────┐ ┌────────────┐  │ │  ┌─────────────┐ ┌──────────────────┐  │
│  │Docker Engine│ │KraftKit +  │  │ │  │Docker Engine│ │KraftKit + QEMU   │  │
│  │Containers   │ │QEMU / KVM  │  │ │  │Postgres 16  │ │NGINX + Redis     │  │
│  └─────────────┘ └────────────┘  │ │  └─────────────┘ └──────────────────┘  │
└──────────────────────────────────┘ └────────────────────────────────────────┘
```

![Gubernator Centurions Nodes with Docker, Unikernel, and QEMU Runtimes](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-centurions-runtimes.png)
*Centurion nodes (`node-local-manager` and `node-gbnt-worker1`) advertising `docker`, `unikernel`, and `QEMU` runtimes concurrently.*

### Practical Lessons from Hardening Unikernels in `v5.0.2`

Running KraftKit inside cloud VMs and ARM64 hosts uncovered three important real-world details we resolved in `v5.0.2`:

* **Automatic KVM → QEMU TCG Fallback:** Many cloud servers and nested VMs (such as Multipass instances on Apple Silicon) do not expose `/dev/kvm`. With `gbnt.unikernel.kvm=auto`, Gubernator probes virtualization support and seamlessly passes `--disable-acceleration` to execute via QEMU TCG emulation when KVM is unavailable.
* **Shared, Deterministic State Directories:** Manager and Worker nodes share a clean layout under `/var/lib/gubernator/unikernels/` (`images`, `instances`, `runtime`, `config`, `manifests`, and `sources`) so SSH-managed workers never trip over mismatched paths or permissions.
* **Cross-Architecture Emulation:** ARM64 Centurions equipped with `qemu-system-x86` can run `x86_64` unikernel builds (like `unikraft.org/nginx:1.25`) alongside native `arm64` images (like `unikraft.org/nginx:1.15`).

---

## One Compose File for Pure Docker, Pure Unikernels, and Hybrid Stacks

Gubernator avoids inventing a proprietary orchestration language. Instead, it extends familiar `docker-compose.yml` syntax in three flexible ways:

1. **Per-service `runtime:` key (`runtime: unikernel` or `runtime: docker`):** Combine microVMs and containers inside the same stack—a **Hybrid Stack**.
2. **Root-level `x-gbnt-runtime: unikernel`:** Run the entire Compose stack on the Unikernel engine.
3. **Labels-First (`gbnt.runtime=unikernel` + `gbnt.unikernel.*`):** Configure platform (`qemu` / `fc`), vCPUs, RAM, KVM mode, rootfs (`initrd`), and placement constraints (`gbnt.node.runtime.unikernel == true`) natively in labels.

### Hybrid Stack Example: Unikraft NGINX + Docker PostgreSQL 16

Taken directly from `examples/example-unikernels/04-hybrid-gateway-postgres.yml`:

```yaml
name: hybrid-gateway-postgres

services:
  gateway:
    image: unikraft.org/nginx:1.15
    runtime: unikernel
    command: "/nginx -c /nginx/conf/nginx.conf"
    ports:
      - "8090:80"
    labels:
      - "ingress.host=hybrid-shop.gbnt.local"
      - "gbnt.caddy.port=8090"
      - "gbnt.unikernel.plat=qemu"
      - "gbnt.unikernel.vcpus=1"
      - "gbnt.unikernel.memory=256M"
      - "gbnt.unikernel.kvm=auto"
    deploy:
      replicas: 1

  database:
    image: postgres:16-alpine
    runtime: docker
    environment:
      POSTGRES_DB: shop
      POSTGRES_USER: shop
      POSTGRES_PASSWORD: shopsecret
    volumes:
      - /var/contenedores/hybrid-shop-pg:/var/lib/postgresql/data
    deploy:
      replicas: 1
```

### Pure Unikernel Example: Redis Cache with Placement Constraints

From `examples/example-unikernels/02-unikernel-redis-cache.yml`:

```yaml
name: unikernel-redis-cache
x-gbnt-runtime: unikernel

services:
  cache:
    image: unikraft.org/redis:7.0
    ports:
      - "6379:6379"
    labels:
      - "gbnt.unikernel.plat=qemu"
      - "gbnt.unikernel.vcpus=2"
      - "gbnt.unikernel.memory=256M"
      - "gbnt.unikernel.kvm=auto"
      - "gbnt.unikernel.rootfs=initrd"
    deploy:
      replicas: 1
      placement:
        constraints:
          - gbnt.node.runtime.unikernel == true
```

To help teams explore every pattern quickly, the repository includes five ready-to-run blueprints in `examples/example-unikernels/`:

* **`01-unikernel-nginx-edge.yml`** — Pure Unikernel NGINX edge server (`runtime: unikernel`) wired to Caddy Ingress (`edge-uk.gbnt.local`).
* **`02-unikernel-redis-cache.yml`** — Pure Unikernel Redis cache using `x-gbnt-runtime: unikernel` and node runtime placement constraints.
* **`03-unikernel-labels-helloworld.yml`** — Labels-first Unikernel configuration (`gbnt.runtime=unikernel` + `gbnt.unikernel.*`).
* **`04-hybrid-gateway-postgres.yml`** — Two-tier Hybrid stack combining an Unikraft NGINX gateway with a Docker PostgreSQL 16 database.
* **`05-hybrid-edge-redis-api.yml`** — Multi-service Hybrid architecture combining an Unikraft NGINX proxy, an Unikraft Redis session store, and a Docker API tracked with Sloth SLO labels.

### Visual Identity, Capability Guardrails, and Compose Studio

Gubernator's Flutter Web Dashboard makes mixed-runtime operations unmistakable:

* **Legions (Stacks):** Blue icons highlight Docker stacks, orange icons mark pure Unikernel stacks, and a dual **Blue Docker + Orange Unikernel (`HYBRID`)** badge calls out mixed stacks.
* **Containers (Workloads):** Docker containers (`postgres:16-alpine`) and Unikernel microVMs (`unikraft.org/nginx:1.25`, `unikraft.org/redis:7.0`) share one unified view while action menus adapt safely—container-only options like `Shell` and `Pause` are automatically disabled on Unikernels, leaving `Serial Logs`, `View Details`, `Restart`, `Stop`, and `Remove`.
* **Compose Studio:** An interactive YAML IDE paired with the **Gubernator Copilot** sidebar, featuring a dedicated **Unikernel** tab (`Unikernel Only` controls) to configure QEMU/Firecracker microVM labels visually.
* **Infrastructure Automation:** Gubernator's `ansible/` playbooks and `terraform/` modules provision both Docker CE and the KraftKit + QEMU/KVM Unikernel engine together on new nodes.

![Gubernator Legions Stacks View with Docker, Unikernel, and Hybrid Badges](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-legions-hybrid-stacks.png)
*Legions (Stacks) displaying Docker, Unikernel, and dual-icon Hybrid badges in one table.*

![Gubernator Tasks Table Showing Docker and Unikernel Workloads Side by Side](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-tasks-dual-runtime.png)
*Docker containers and Unikernel microVMs running side by side across cluster nodes.*

![Gubernator Compose Studio with Unikernel Copilot Sidebar](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-compose-studio-unikernel.png)
*Compose Studio editing a Unikernel manifest alongside the Unikernel-only Gubernator Copilot tab.*

---

## What's New in Gubernator `v5.1.0`: Live WebSocket Logs & Cluster Resilience

In **`v5.1.0`**, we integrated and adapted three high-impact community Pull Requests from **[@Luisbh-dev](https://github.com/Luisbh-dev)** (PRs `#1`, `#2`, and `#3`) so every improvement works seamlessly across Docker containers, Unikernels, and Hybrid stacks.

### 1. Live WebSocket Log Streaming for Containers and Serial Consoles (PR `#1`)

Gubernator `v5.1.0` replaces static log snapshots with a real-time WebSocket stream at `GET /api/task/:id/logs/stream`.

On the Go backend, the multiplexer inspects the task runtime and routes Docker tasks to `docker logs -f` while routing `gbnt-uk-*` unikernels to KraftKit serial console streaming (`LogsFollowCommand` and `RemoteLogsFollowCommand`). In the UI, a bounded **`LogBuffer`** (5,000 lines max) powers **`LogViewerDialog`**, displaying either a Docker `Logs:` header or an orange **`Serial Logs:`** header with a live status indicator, real-time line filtering, `Follow` auto-scroll, `Pause/Resume`, `Clear`, and `Copy`.

![Live Unikernel Serial Log Streaming Dialog over WebSocket in Gubernator v5.1.0](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-live-serial-logs.png)
*Live WebSocket streaming of Unikraft's serial boot console inside the redesigned `LogViewerDialog`.*

### 2. Multi-Host Watchdog Reconciliation & Node Failure Hygiene (PR `#2`)

When a worker Centurion temporarily disconnects, orchestrators should neither resurrect intentionally stopped stacks nor collapse spread workloads onto one host:

* **`sweepStaleWorkers`:** ignores workloads already marked stopped, paused, or terminal when cleaning up down workers.
* **Spread-Aware Reconciliation:** adds `MultiHostNodeID` (`"multi-host"`) protected by `reconcileMu` and triggers `ScheduleSingleReplicaWithSpread`—keeping `task.Status == "running"` guards and Unikernel runtime constraints fully intact.

### 3. Sticky Zero-Downtime Stack Redeploys (PR `#3`)

Both the REST API (`DeployStackWithOptions`) and dashboard redeployment handler (`deployStackHandler`) now execute a **schedule-before-teardown** strategy:

* **Sticky Placement:** favors nodes currently hosting the running stack unless placement constraints require otherwise.
* **Schedule First, Swap Atomically:** brings replacement containers or unikernels online and swaps records in an atomic SQLite transaction before tearing down old instances.
* **Unikernel-Safe Cleanup:** ensures `gbnt-uk-*` microVMs are stopped cleanly via `unikernel.RemoteStopCommand` and `RemoveInstance` rather than invoking Docker teardown calls.

---

## Runtime Capabilities Summary (Gubernator `v5.1.0`)

Here is how each stack mode behaves in practice across the platform:

* **Docker Stack (`runtime: docker`):** Executes via Docker Engine; shows the blue Docker icon; streams `docker logs -f` over WebSocket; unlocks full lifecycle controls (`Shell`, `Pause`, `Logs`, `Restart`, `Stop`, `Remove`); redeploys atomically with sticky schedule-before-teardown.
* **Unikernel Stack (`runtime: unikernel`):** Executes via KraftKit (`0.13.1`) + QEMU/KVM (with automatic TCG fallback); shows the orange Unikernel icon; streams microVM `Serial Logs:` over WebSocket (`LogsFollowCommand`); disables Linux-container-only controls (`Shell`, `Pause`) while keeping `Serial Logs`, `Restart`, `Stop`, and `Remove`; cleans up safely via `RemoteStopCommand` / `RemoveInstance`.
* **Hybrid Stack (mixed `docker` + `unikernel`):** Runs both engines concurrently from a single `docker-compose.yml`; displays the dual **Blue + Orange (`HYBRID`)** badge in Legions; automatically adapts action menus and `/api/task/:id/logs/stream` routing per service row; reconciles and redeploys atomically across both runtimes.

---

## Get Started with Gubernator `v5.1.0`

Multi-architecture container images (`linux/amd64`, `linux/arm64`, `linux/arm/v7`), source code, IaC playbooks, and the Unikernel/Hybrid examples are available now:

* **Docker Hub:** `cloudresources/gubernator:v5.1.0` (or `:latest`)
* **GitHub:** [https://github.com/gubernator-org/gubernator](https://github.com/gubernator-org/gubernator)
* **Unikernel & Hybrid Blueprints:** [`examples/example-unikernels/`](https://github.com/gubernator-org/gubernator/tree/main/examples/example-unikernels)

Thank you again to **[@Luisbh-dev](https://github.com/Luisbh-dev)** for the live WebSocket logging, multi-host watchdog reconciliation, and zero-downtime redeploy contributions in `v5.1.0`!

If you're experimenting with lightweight microVMs alongside containers, which part of your stack would you move to a Unikernel first—and what would you keep in Docker?

---

**Suggested Medium Tags:** `DevOps` · `Docker` · `Unikernels` · `Open Source` · `Cloud Native`
