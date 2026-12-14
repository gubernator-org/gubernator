---
title: "Running Docker Containers and Unikernels Side by Side in One docker-compose.yml (Gubernator v5.1)"
published: false
tags: devops, docker, unikernel, opensource
series: Gubernator Orchestrator
cover_image: https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/gubernator_v5_unikernels_cover.jpg
canonical_url: https://github.com/gubernator-org/gubernator
description: "How Gubernator v5.1 orchestrates Docker containers, Unikraft/KraftKit unikernels, and Hybrid stacks from a single Compose file—plus real-time WebSocket log streaming, multi-host watchdog reconciliation, and sticky zero-downtime redeploys."
---

Modern infrastructure often forces an unnecessary binary choice:

* Go all-in on **Docker containers** for rich ecosystems, stateful databases, and standard tooling.
* Or adopt **Unikernels** (single-address-space microVMs via Unikraft / KraftKit) for ultra-fast boot times, minimal attack surface, and lightweight edge proxies or caches—only to end up maintaining an entirely separate control plane just to run them.

In reality, workloads rarely fit one box. Your **edge HTTP proxy or in-memory cache** might thrive as a stripped-down Unikernel, while your **PostgreSQL database or legacy API** belongs in a standard Docker container.

With **[Gubernator](https://github.com/gubernator-org/gubernator) `v5.0` through `v5.1.0`**, you no longer have to choose. You can declare **pure Docker**, **pure Unikernel**, and **Hybrid** stacks side by side inside the **same `docker-compose.yml`**, monitor both runtimes in real time over WebSockets, and roll updates across multi-node clusters without dropping live workloads.

---

## 🧭 Dual-Runtime Architecture: Containers + MicroVMs on One Plane

Gubernator follows a single-binary **Manager + Centurion Worker** topology. Starting with `v5.0`, each Centurion node advertises its available execution engines—such as `docker,unikernel`—allowing the scheduler to run Docker Engine and **KraftKit (`0.13.1`) + QEMU/KVM** concurrently on the same host:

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

### Real-World Unikernel Engineering Lessons (`v5.0.2`)

Running KraftKit inside cloud VMs and heterogeneous clusters surfaces subtle edge cases quickly. During `v5.0.2` validation on a 2-node ARM64 Multipass cluster (`gbnt-manager` + `gbnt-worker1`), we hardened the Unikernel engine around three practical realities:

1. **Graceful KVM → QEMU TCG Fallback:** Cloud instances and nested VMs (like Apple Silicon Multipass guests) often lack `/dev/kvm`. Setting `gbnt.unikernel.kvm=auto` tells Gubernator to probe hardware virtualization and automatically pass `--disable-acceleration` cleanly when falling back to QEMU TCG software emulation.
2. **Deterministic Runtime State Paths:** KraftKit instances share a structured root under `/var/lib/gubernator/unikernels/` (`images`, `instances`, `runtime`, `config`, `manifests`, `sources`), avoiding permission drift between local Manager execution and SSH-bridged Workers.
3. **Cross-ISA MicroVM Support:** When an Unikernel image such as `unikraft.org/nginx:1.25` is built for `x86_64`, ARM64 Centurion nodes with `qemu-system-x86` installed can still execute it cleanly alongside native `arm64` images like `unikraft.org/nginx:1.15`.

---

## 📄 One `docker-compose.yml` for Pure Docker, Pure Unikernel, and Hybrid Stacks

Gubernator lets you target runtimes at three levels of granularity—without inventing an alien DSL:

1. **Per-Service Standard Syntax (`runtime: unikernel` or `runtime: docker`):** Mix and match engines inside the exact same Compose file to create a **Hybrid stack**.
2. **Stack-Level Extension (`x-gbnt-runtime: unikernel`):** Declare every service in a Compose file as a Unikernel at the root level.
3. **Labels-First (`gbnt.runtime=unikernel` + `gbnt.unikernel.*`):** Attach vCPU, memory, platform (`qemu`/`fc`), KVM mode, and rootfs configuration purely via labels, plus placement constraints such as `gbnt.node.runtime.unikernel == true`.

### Example 1: Hybrid Stack (Unikraft NGINX Edge + Docker PostgreSQL 16)

From [`examples/example-unikernels/04-hybrid-gateway-postgres.yml`](https://github.com/gubernator-org/gubernator/blob/main/examples/example-unikernels/04-hybrid-gateway-postgres.yml):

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

### Example 2: Pure Unikernel Stack (`x-gbnt-runtime` + Placement Constraint)

From [`examples/example-unikernels/02-unikernel-redis-cache.yml`](https://github.com/gubernator-org/gubernator/blob/main/examples/example-unikernels/02-unikernel-redis-cache.yml):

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

To make onboarding effortless, [`examples/example-unikernels/`](https://github.com/gubernator-org/gubernator/tree/main/examples/example-unikernels) ships five progressive blueprints (`01-unikernel-nginx-edge.yml` through `05-hybrid-edge-redis-api.yml`, including mixed Unikernel edge/cache + Docker API + Sloth SLOs), also deployable directly from the dashboard's **POC Blueprints ➔ Unikernels & Hybrid** catalog or via `gbnt examples deploy`.

### Visual Clarity, Adapted Task Controls, and Compose Studio

In the Flutter Web UI (**Legions [Stacks]** and **Containers [Workloads]**), every workload's execution engine is visible at a glance:

* **Blue Docker icon:** standard OCI container workload.
* **Orange Unikernel icon:** Unikraft / KraftKit microVM.
* **Blue + Orange (`HYBRID`) badge:** a single Compose stack orchestrating both engines together.

![Gubernator Legions Stacks View with Docker, Unikernel, and Hybrid Badges](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-legions-hybrid-stacks.png)

Inside **Containers (Cohorts & Workloads)**, Gubernator lists Docker containers (like `postgres:16-alpine`) and Unikernel instances (like `unikraft.org/nginx:1.25` and `unikraft.org/redis:7.0`) in one unified table while **safely adapting action menus** to the underlying runtime—options specific to Linux containers (`Shell` and `Pause/Resume`) are explicitly disabled for Unikernels, leaving `Serial Logs`, `View Details`, `Restart`, `Stop`, and `Remove` available.

![Gubernator Tasks Table Showing Docker and Unikernel Workloads Side by Side](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-tasks-dual-runtime.png)

Authoring manifests is equally streamlined in **Compose Studio**: its **Gubernator Copilot** sidebar features a dedicated **Unikernel** tab (`Unikernel Only` badges) for toggling `runtime: unikernel`, choosing QEMU auto-TCG vs. Firecracker MicroVM (`x86_64` KVM), enforcing hardware KVM, or picking lightweight vCPU/RAM profiles while watching YAML update in real time.

![Gubernator Compose Studio with Unikernel Copilot Sidebar](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-compose-studio-unikernel.png)

And for teams provisioning infrastructure from scratch, Gubernator's `ansible/` playbooks and `terraform/` modules automate installing both Docker CE and the KraftKit + QEMU/KVM Unikernel stack across multi-node clusters.

---

## ⚡ What's New in `v5.1.0`: Live WebSocket Logs & Resilient Operations

Version **`v5.1.0`** levels up day-2 observability and cluster resilience by integrating and adapting three major community contributions from **[@Luisbh-dev](https://github.com/Luisbh-dev)** (PRs `#1`, `#2`, and `#3`) to work seamlessly across both Docker and Unikernels.

### 1. Live WebSocket Log Streaming for Containers & Unikernel Serial Consoles (PR `#1`)

Instead of polling HTTP snapshots, Gubernator `v5.1.0` exposes a full-duplex WebSocket endpoint:

```text
GET /api/task/:id/logs/stream
```

On the backend (`internal/web/logs_stream.go` and `internal/unikernel/`), the handler detects whether the target task is an OCI container or a `gbnt-uk-*` microVM:

* **Docker tasks:** streams `docker logs -f` locally or over SSH.
* **Unikernel tasks:** streams live KraftKit serial console output via `LogsFollowCommand` and `RemoteLogsFollowCommand`.

On the frontend (`web-ui/lib/utils/log_buffer.dart` and `log_viewer_dialog.dart`), a bounded **`LogBuffer`** (capped at **5,000 lines**) powers the redesigned **`LogViewerDialog`**: it swaps dynamically between blue `Logs:` and orange **`Serial Logs:`** headers, displays a green `Live` streaming indicator, and supports live **Filter lines** search, **Follow** auto-scroll pinning, **Pause/Resume**, **Clear**, and **Copy**.

![Live Unikernel Serial Log Streaming Dialog over WebSocket in Gubernator v5.1.0](https://raw.githubusercontent.com/gubernator-org/gubernator/main/articles/images/v5.1.0-live-serial-logs.png)

### 2. Multi-Host Watchdog Reconciliation & Down-Worker Hygiene (PR `#2`)

When a Worker node goes offline unexpectedly, naive reconcilers either overwrite intentionally stopped workloads or collapse multi-host stacks onto a single surviving machine:

* **`sweepStaleWorkers` (`internal/api/server.go`):** skips terminal/stopped/paused tasks when marking workloads on unresponsive workers, leaving intentionally stopped stacks alone.
* **Spread-Aware Reconciliation (`internal/api/watchdog.go`):** introduces `MultiHostNodeID` (`"multi-host"`) under a dedicated `reconcileMu` lock and calls `ScheduleSingleReplicaWithSpread` to preserve balanced distribution across hosts—while keeping `task.Status == "running"` guards and Unikernel runtime constraints intact.

### 3. Sticky Zero-Downtime Stack Redeploys (PR `#3`)

Redeploying an active stack used to risk tearing down running containers or unikernels *before* verifying replacement placement. In `v5.1.0`, both the REST API (`DeployStackWithOptions` in `internal/api/stack.go`) and Web UI redeploy path (`deployStackHandler` in `internal/web/server.go`) use a **schedule-before-teardown** workflow:

1. **Sticky Node Placement:** prefers nodes already hosting the active stack (`stickyNodeForStack`) unless constraints require a different host (such as Unikernel placement rules or Hybrid multi-host fallback).
2. **Schedule New Tasks First & Swap Atomically:** provisions replacement containers/unikernels and commits DB updates in an atomic SQLite transaction before retiring old instances.
3. **Unikernel-Safe Teardown:** routes `gbnt-uk-*` teardowns (`stopOldTaskContainer` / `stopTaskOnNode`) cleanly through `unikernel.RemoteStopCommand` and `RemoveInstance` rather than calling Docker APIs on a microVM.

---

## 📊 At a Glance: Dual-Runtime Capabilities in Gubernator `v5.1.0`

| Capability | Docker Stack (`runtime: docker`) | Unikernel Stack (`runtime: unikernel`) | Hybrid Stack (`docker` + `unikernel`) |
| :--- | :--- | :--- | :--- |
| **Execution Engine** | Docker Engine (OCI containers) | KraftKit (`0.13.1`) + QEMU / KVM (auto TCG fallback) | Both engines concurrently on the same cluster |
| **Legions [Stacks] Icon** | Blue Docker badge | Orange Unikernel badge | **Blue Docker + Orange Unikernel (`HYBRID`)** |
| **Live WebSocket Streaming** | `Logs:` (`docker logs -f`) | **`Serial Logs:`** (`LogsFollowCommand`) | Per-task runtime routing (`/api/task/:id/logs/stream`) |
| **Task Action Guardrails** | Full (`Shell`, `Pause`, `Logs`, `Restart`, `Stop`, `Remove`) | MicroVM-safe (`Serial Logs`, `Restart`, `Stop`, `Remove`; `Shell` & `Pause` disabled) | Adapted per service row automatically |
| **Redeploy Strategy** | Schedule-before-teardown + Sticky placement | Schedule-before-teardown + `RemoteStopCommand` / `RemoveInstance` | Coordinated atomic swap across both runtimes |

---

## 🚀 Try Gubernator `v5.1.0` Today

Multi-architecture container images (`linux/amd64`, `linux/arm64`, `linux/arm/v7`) are live on Docker Hub, alongside full source code, Ansible playbooks, Terraform modules, and the 5 Unikernel/Hybrid examples on GitHub:

* **Docker Hub:** `cloudresources/gubernator:v5.1.0` (and `:latest`)
* **GitHub Repository:** [https://github.com/gubernator-org/gubernator](https://github.com/gubernator-org/gubernator)
* **Unikernel & Hybrid Examples:** [`examples/example-unikernels/`](https://github.com/gubernator-org/gubernator/tree/main/examples/example-unikernels)

Big thanks again to **[@Luisbh-dev](https://github.com/Luisbh-dev)** for contributing the live log streaming, multi-host watchdog reconciliation, and zero-downtime redeploy improvements shipped in `v5.1.0`!

Would you pair a **Unikraft gateway or Redis cache** with standard **Docker stateful services** inside the same Compose stack? Let us know which workloads you'd split first in the comments!
