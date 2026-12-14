# Example Unikernels & Hybrid Stacks (`v5.0.0+`)

**Target:** Intermediate / Dual-Runtime Architects  
**Directory:** [`examples/example-unikernels/`](https://github.com/gubernator-org/gubernator/tree/main/examples/example-unikernels)

This guide demonstrates how to deploy both **pure Unikernel stacks** (Unikraft microVMs running via QEMU/KVM or TCG fallback) and **Hybrid stacks** combining Unikernel frontends/caches with Docker databases and APIs inside the same Compose definition.

---

## Visual Distinction in Gubernator

* **Unikernel (`unikernel`):** Marked with the **orange icon** in Legions (Stacks) and Containers (Tasks). Linux-only actions (`Shell`, `Pause/Resume`, GPU NVIDIA autoscale) are safely disabled, while `Serial Logs` and `View Details` expose the microVM telemetry.
* **Hybrid (`hybrid`):** Marked with **both icons side-by-side** (blue Docker + orange Unikernel + `HYBRID` pill) in Legions (Stacks), with each child service and task displaying its individual engine icon.

---

## Included Compose Examples

| File | Stack Runtime | Compose Syntax | Services |
| :--- | :--- | :--- | :--- |
| `01-unikernel-nginx-edge.yml` | `unikernel` | Standard `runtime: unikernel` | `edge` (`unikraft.org/nginx:1.15`, dual-arch ARM64/x86_64, Caddy `edge-uk.gbnt.local`) |
| `02-unikernel-redis-cache.yml` | `unikernel` | Root `x-gbnt-runtime: unikernel` | `cache` (`unikraft.org/redis:7.0`, 2 vCPUs / 256M RAM) |
| `03-unikernel-labels-helloworld.yml` | `unikernel` | *Labels-First* (`gbnt.runtime=unikernel`) | `helloworld` (`unikraft.org/nginx:1.15` daemon via labels + Caddy `hello-uk.gbnt.local`) |
| `04-hybrid-gateway-postgres.yml` | `hybrid` | Mixed per-service `runtime:` | `gateway` (Unikernel NGINX `1.15`) + `database` (Docker Postgres 16) |
| `05-hybrid-edge-redis-api.yml` | `hybrid` | Mixed + Sloth SLO | `edge-proxy` (Unikernel NGINX `1.15`) + `session-cache` (Unikernel Redis) + `orders-api` (Docker + SLO) |

---

## Deploying from CLI & Web Dashboard

```bash
# Deploy a pure Unikernel stack
gbnt stack deploy -c examples/example-unikernels/01-unikernel-nginx-edge.yml

# Deploy a Hybrid stack (Unikernel gateway + Docker Postgres)
gbnt stack deploy -c examples/example-unikernels/04-hybrid-gateway-postgres.yml

# Inspect stacks, tasks, and node runtimes
gbnt stack ls
gbnt task ls
gbnt node ls
```

You can also deploy the bundled blueprints directly from **POC Examples ➔ Unikernels & Hybrid** in the Web Dashboard or via `gbnt examples deploy`:

```bash
gbnt examples deploy unikernel-nginx-edge
gbnt examples deploy unikernel-redis-cache
gbnt examples deploy hybrid-gateway-postgres
```
