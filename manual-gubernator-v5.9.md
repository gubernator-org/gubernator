# 🏛️ Manual Oficial de Uso y Operación — Gubernator (`gbnt`) `v5.9`

[![GitHub Release](https://img.shields.io/github/v/release/gubernator-org/gubernator?style=flat-square)](https://github.com/gubernator-org/gubernator/releases)
[![Documentation](https://img.shields.io/badge/docs-GitHub%20Pages-blue?style=flat-square)](https://gubernator-org.github.io/gubernator/)
[![License](https://img.shields.io/github/license/gubernator-org/gubernator?style=flat-square)](https://github.com/gubernator-org/gubernator/blob/main/LICENSE)

**Gubernator (`gbnt`)** es un orquestador de contenedores híbrido escrito en Go que combina la **sencillez operativa de Docker Swarm** (soporte nativo para `docker-compose.yml` y unión inmediata de nodos) con la **flexibilidad de planificación de HashiCorp Nomad** (etiquetas de afinidad de hardware/GPU, *Storage Affinity*, almacenamiento distribuido, despliegues *Zero-Downtime* y GitOps, unikernels con KraftKit, gestión de secretos con OpenBao Vault, observabilidad SRE eBPF/Grafana/Loki/Jaeger y cumplimiento normativo empresarial de 8 estándares).

---

## 📑 Índice de Contenidos

1. [Arquitectura del Entorno en Vivo (Clúster de 2 Nodos)](#1-arquitectura-del-entorno-en-vivo-clúster-de-2-nodos)
2. [Instalación, Actualización (`v5.9`) y Unión de Nodos (`gbnt legion`)](#2-instalación-actualización-v59-y-unión-de-nodos-gbnt-legion)
3. [Acceso al Dashboard Web y Control de Identidad (RBAC, AD/LDAP, MFA)](#3-acceso-al-dashboard-web-y-control-de-identidad)
4. [Vista General del Clúster (`Overview`) y Topología](#4-vista-general-del-clúster-overview-y-topología)
5. [Gestión de Nodos del Clúster (`Centurions [Host]`)](#5-gestión-de-nodos-del-clúster-centurions-host)
6. [Legions, `Compose Studio` y Motor Compose Unificado (`v5.9`)](#6-legions-compose-studio-y-motor-compose-unificado-v59)
7. [Despliegues Zero-Downtime, Rollouts y GitOps](#7-despliegues-zero-downtime-rollouts-y-gitops)
8. [Unikernels y Stacks Híbridos (Docker + KraftKit)](#8-unikernels-y-stacks-híbridos-docker--kraftkit)
9. [Gestión de Contenedores y Carga de Trabajo (`Containers`)](#9-gestión-de-contenedores-y-carga-de-trabajo-containers)
10. [Almacenamiento Persistente, GlusterFS, Backups y `Storage Affinity` (Phase 18)](#10-almacenamiento-persistente-glusterfs-backups-y-storage-affinity-phase-18)
11. [Secretos (`The Praetorian Guard`) y Módulo OpenBao Vault](#11-secretos-the-praetorian-guard-y-módulo-openbao-vault)
12. [Seguridad de Imágenes, SBOM, Firma Cosign y Cumplimiento (8 Estándares)](#12-seguridad-de-imágenes-sbom-firma-cosign-y-cumplimiento-8-estándares)
13. [Ingress Multi-Nodo (`Caddy` + WAF) y Descubrimiento DNS (`CoreDNS`)](#13-ingress-multi-nodo-caddy--waf-y-descubrimiento-dns-coredns)
14. [Observabilidad SRE: Grafana, Loki Logs, SLOs y `eBPF Live Hub`](#14-observabilidad-sre-grafana-loki-logs-slos-y-ebpf-live-hub)
15. [Guía Rápida de Comandos CLI (`gbnt`)](#15-guía-rápida-de-comandos-cli-gbnt)

---

## 1. Arquitectura del Entorno en Vivo (Clúster de 2 Nodos)

| Nodo (Hostname) | Rol en Gubernator | IP Red Principal (LAN) | IP Red Storage (`enp0s2`) | Servicios Principales |
| :--- | :--- | :--- | :--- | :--- |
| **`gbnt-manager`** (`node-local-manager`) | 👑 **Manager** | `192.168.252.48` | `10.10.100.27/24` | API (`:4000`), Web UI (`:4001`), Health/Swagger (`:4002`), CoreDNS, Caddy, Stack SRE (Prometheus, Grafana, Loki, Jaeger) |
| **`gbnt-worker1`** (`node-gbnt-worker1`) | 🛡️ **Worker (Centurion)** | `192.168.252.49` | `10.10.100.25/24` | Agente Worker `gbnt`, Docker Engine, GlusterFS Peer, Caddy Worker, Promtail, Node Exporter, Workloads |

### Mapa de Puertos de Gubernator

```mermaid
flowchart LR
    subgraph Host["Host Principal (macOS / Linux)"]
        Browser["Navegador Web / CLI gbnt"]
    end

    subgraph Manager["Nodo 1: gbnt-manager (192.168.252.48 / 10.10.100.27)"]
        UI["Puerto 4001: Flutter Web UI + JWT/RBAC"]
        API["Puerto 4000: REST API (Bearer Token)"]
        OBS["Puerto 4002: /metrics, /health, /swagger"]
        SRE["Stack SRE: Grafana :3000 | Prometheus :9090 | Loki :3100 | Jaeger :16686"]
    end

    subgraph Worker1["Nodo 2: gbnt-worker1 (192.168.252.49 / 10.10.100.25)"]
        Agent["Agente Worker gbnt (Cache SQLite Local)"]
        App["Stacks Desplegados"]
    end

    Browser -->|HTTP :4001| UI
    Browser -->|REST :4000| API
    API <-->|Heartbeat + SSH + Red 10.10.100.0/24| Agent
    Agent --> App
```

---

## 2. Instalación, Actualización (`v5.9`) y Unión de Nodos (`gbnt legion`)

### 2.1 Descarga e Instalación del Binario Único (`gbnt`)

```bash
# Linux (ARM64 / AMD64)
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -sSL "https://github.com/gubernator-org/gubernator/releases/latest/download/gbnt-linux-${ARCH}" -o /usr/local/bin/gbnt
chmod +x /usr/local/bin/gbnt
gbnt version
```

### 2.2 Notas importantes al actualizar a `v5.9`

* **Opciones de seguridad en Compose:** A partir de `v5.9.0`, las claves `user`, `cap_drop` y `security_opt: ["no-new-privileges:true"]` se aplican **de verdad** en `docker run` (antes se ignoraban). Revisa tus stacks previamente endurecidos en el próximo redeploy.
* **Paridad en Compose Studio:** Los stacks desplegados desde el Dashboard ahora aplican también `healthcheck`, `dns`, `cpus`, `mem_limit` y `deploy.resources` exactamente igual que `gbnt stack deploy`.
* **Storage Affinity (`preferred` por defecto):** Los servicios con volúmenes locales (no compartidos) vuelven automáticamente al último nodo que tuvo sus datos.

### 2.3 Inicialización y Unión de Nodos

```bash
# En gbnt-manager (192.168.252.48)
export GBNT_API_TOKEN="my-gubernator-api-token"
gbnt legion init --advertise-addr 192.168.252.48
gbnt legion join-token

# En gbnt-worker1 (192.168.252.49)
gbnt legion join 192.168.252.48:4000 \
  --token "<JOIN_TOKEN>" \
  --node-id "node-gbnt-worker1" \
  --advertise-addr "192.168.252.49"

# Verificar
gbnt node ls
```

---

## 3. Acceso al Dashboard Web y Control de Identidad

Accede en **`http://192.168.252.48:4001`** (credenciales iniciales por defecto: `admin` / `admin`).

![Pantalla de Login de Gubernator](docs/images/v3.2.6/01-login.png)

* **Active Directory / OpenLDAP:** Soporte multi-servidor con LDAPS (`636`) y StartTLS.
* **SSO / OIDC y MFA TOTP (ENS):** Segundo factor obligatorio configurable para cuentas privilegiadas.
* **RBAC en 3 niveles:** `admin`, `operator` y `readonly`.

![Control de Acceso, Usuarios Locales, LDAP/AD y MFA](docs/images/v3.2.6/13-security-compliance.png)

---

## 4. Vista General del Clúster (`Overview`) y Topología

![Topología de Stacks, Ingress y Contenedores](docs/images/v4.1.5/cluster-topology.png)

![Vista General del Clúster (Overview)](docs/images/v3.2.6/02-overview.png)

Muestra en tiempo real nodos activos, stacks, servicios, contenedores, almacenamiento total de disco host, perfil SRE activo y métricas térmicas de CPU/RAM/Disco/Red por Centurión.

---

## 5. Gestión de Nodos del Clúster (`Centurions [Host]`)

![Gestión de Nodos Centurions](docs/images/v4.1.5/centurions-nodes.png)

* Interruptores de planificación (`active`, `pause`, `drain`, `maintenance`).
* Etiquetas de hardware/IA (`gbnt.node.gpu=nvidia`, `gbnt.node.zone=eu-west`).
* Edición remota de `/etc/docker/daemon.json` y asistente **+ Add Centurion**.

---

## 6. Legions, `Compose Studio` y Motor Compose Unificado (`v5.9`)

![Panel de Stacks (Legions)](docs/images/v4.1.5/legions-stacks.png)

![Compose Studio e IDE YAML con Gubernator Copilot](docs/images/v3.2.6/14-compose-studio.png)

### Novedades clave del Motor Compose Unificado (`internal/compose`)
* **Paridad total CLI / Dashboard / Rollouts:** El mismo parser gestiona `gbnt stack deploy`, Compose Studio y los despliegues *Zero-Downtime*.
* **17 nuevas opciones soportadas en contenedores Docker** (manager y workers por SSH, con *quoting* POSIX exacto para `command` y healthchecks `CMD`):
  `entrypoint`, `user`, `working_dir`, `hostname`, `cap_drop`, `security_opt` (solo `no-new-privileges`), `extra_hosts`, `tmpfs`, `shm_size`, `init`, `read_only`, `tty`, `stdin_open`, `stop_signal`, `stop_grace_period`, `ulimits`, `sysctls`.
* **Diálogo de avisos (`warnings`):** Cualquier clave no soportada o mal formada (ej. `depends_on`, `container_name`, `networks`, erratas) se reporta en CLI, API (`warnings`), logs del Manager y en un `AlertDialog` en Compose Studio.
* **Bloqueo de acceso al host:** `privileged`, `cap_add`, `devices`, `pid`, `ipc`, `network_mode`, `userns_mode`, `cgroup_parent` y `group_add` permanecen bloqueadas por seguridad y se reportan con aviso.

Consulta la referencia completa en [`docs/compose.md`](docs/compose.md).

---

## 7. Despliegues Zero-Downtime, Rollouts y GitOps

* **Estrategias:** `blue-green`, `rolling` y `recreate` (recomendada para bases de datos con volúmenes locales).
* **Consistencia de revisiones (`v5.7.3+`):** Las definiciones en la tabla `services` se sincronizan atómicamente en promociones manuales, rollbacks instantáneos, aborts y rolling updates; el rollback/rollforward por defecto omite revisiones `failed` y `preview`.
* **GitOps Hot Sync (`gbnt.git.strategy=inplace`):** Actualiza el contenido mediante un directorio *staging* sin recrear el inodo del directorio montado (evita carpetas vacías en contenedores en ejecución) y resuelve ramas y tags anotados de forma exacta.

---

## 8. Unikernels y Stacks Híbridos (Docker + KraftKit)

Gubernator soporta stacks con servicios Docker estándar y **unikernels KraftKit** (`runtime: unikernel` o `x-gbnt-runtime: unikernel`) en el mismo manifiesto Compose. Consulta [`docs/unikernel.md`](docs/unikernel.md) y [`docs/example-unikernels.md`](docs/example-unikernels.md).

---

## 9. Gestión de Contenedores y Carga de Trabajo (`Containers`)

![Tabla de Contenedores y Workloads](docs/images/v3.2.6/05-containers.png)

* Filtros por columna y búsqueda global, chips de puertos clicables, acciones masivas (*Start/Stop/Restart/Remove*) y terminal web interactiva.
* `gbnt service scale <servicio>=<n>` y `gbnt service rm <servicio>` (detiene contenedores en todos los nodos antes de borrar los registros).

---

## 10. Almacenamiento Persistente, GlusterFS, Backups y `Storage Affinity` (Phase 18)

![Almacenamiento Persistente y Backups (The Granaries)](docs/images/v3.2.6/06-storage-backups.png)

* **6 pestañas en `The Granaries`:** `Volumes`, `Backups & Snapshots` (`.tar.gz` + SHA-256 + `docker pause`), `Schedules`, `Storage Pools` (`/var/contenedores`), `Network Mounts & fstab` (NFS/CIFS/S3/GlusterFS) y `GlusterFS Cluster`.
* **Storage Affinity (`gbnt.storage.affinity`):**
  * `preferred` *(por defecto)*: reprograma el servicio en el último Centurión que tuvo sus volúmenes locales; si no está disponible, cae en otro nodo con aviso.
  * `required`: espera a que vuelva el nodo con los datos (aborta el deploy antes de parar nada si ese nodo está caído).
  * `none`: ignora los volúmenes locales.
  * Los volúmenes de solo lectura (`:ro`), rutas de sistema, volúmenes Git y almacenamiento compartido (NFS, GlusterFS, Ceph, CIFS, `fuse.*`) se excluyen automáticamente. Consulta [`docs/storage-backups.md`](docs/storage-backups.md).

---

## 11. Secretos (`The Praetorian Guard`) y Módulo OpenBao Vault

* **Almacén cifrado integrado:** Secretos cifrados con **AES-256-GCM** en SQLite, con scopes `global` o por stack (`--scope <stack>`).
* **Rotación segura:** Omitir `--scope` al actualizar un secreto existente conserva su scope actual.
* **Protección ante colisiones entre scopes (`409 Conflict`):** Si intentas crear un secreto con un nombre que ya existe en otro scope, Gubernator lo rechaza antes de cifrar o sincronizar con OpenBao, pide elegir un nombre distinto (ej. `<scope>_<name>`) y recuerda que puedes activar el módulo **OpenBao Vault** si necesitas namespaces jerárquicos por ruta.
* **Módulo OpenBao Vault (`v5.7.2+`):** Actívalo con `gbnt secret enable` o desde **Dashboard → Vault / OpenBao**.

Consulta la guía completa en [`docs/secrets-vault.md`](docs/secrets-vault.md).

---

## 12. Seguridad de Imágenes, SBOM, Firma Cosign y Cumplimiento (8 Estándares)

![Seguridad de Imágenes, Escaneo CVE, SBOM y Firma Cosign](docs/images/v3.2.6/07-image-security-sbom.png)

* **The Imperial Seal:** Escaneo de CVEs, SBOM CycloneDX/SPDX, firma criptográfica Cosign ECDSA P-256 y Admission Gatekeeper.
* **8 estándares de cumplimiento integrados:** **ENS (RD 311/2022, 100% ALTO)**, **NIS 2**, **CIS Docker v1.6.0**, **ISO/IEC 27001:2022**, **EU DORA**, **OWASP Top 10 / Docker Top 10**, **PCI-DSS v4.0** y **SOC 2 Type II**.
* **Cadena forense de auditoría determinista:** Verificación ordenada por `rowid` de SQLite con normalización previa al hash (sin falsos positivos por cambios de reloj NTP).
* **OWASP Compose Auto-Hardening seguro (`v5.9.0+`):** Detecta imágenes oficiales cuyo *entrypoint* necesita `root`/`CHOWN` (`postgres`, `mysql`, `mariadb`, `mongo`, `nginx`, `httpd`, `redis`, `rabbitmq`, `elasticsearch`, etc.) y omite forzar `user: "10001:10001"` y `cap_drop: [ALL]` devolviendo advertencias explícitas, mientras sí aplica `no-new-privileges:true`, límites de recursos, externalización de secretos y binding `127.0.0.1` en puertos sensibles.

Consulta [`docs/compliance.md`](docs/compliance.md).

---

## 13. Ingress Multi-Nodo (`Caddy` + WAF) y Descubrimiento DNS (`CoreDNS`)

![Certificados TLS Gestionados en Caddy](docs/images/v4.1.5/caddy-tls-certs.png)

![Caddy Ingress Visualization Suite](docs/images/v3.2.6/09-caddy-ingress.png)

![CoreDNS Management Suite](docs/images/v3.2.6/10-coredns.png)

* **Caddy Ingress:** Enrutamiento automático por etiquetas (`ingress.host`, `gbnt.caddy.port`), rotación/subida de certificados TLS y **WAF & Threat Shield**.
* **CoreDNS:** Descubrimiento automático `*.gbnt.local`, registros estáticos personalizados y diagnóstico `Curl`/`Ping`/`Dig`.

---

## 14. Observabilidad SRE: Grafana, Loki Logs, SLOs y `eBPF Live Hub`

![Monitorización del Clúster en Vivo con Grafana](docs/images/v3.2.6/11-monitoring-grafana.png)

![Explorador Centralizado Loki Logs](docs/images/v3.2.6/11-loki-logs.png)

![SLO & Error Budgets Suite](docs/images/v3.2.6/08-slo-error-budgets.png)

![eBPF Live Hub & Kernel Observability](docs/images/v3.2.6/12-ebpf-live-hub.png)

* **Autoscaler seguro (`v5.7.3+`):** Si faltan muestras en Prometheus no escala hacia abajo en falso y filtra las consultas de CPU por servicio.
* **eBPF Live Hub:** Cierre limpio de goroutines en `Engine.Stop()` sin *data races*.

---

## 15. Guía Rápida de Comandos CLI (`gbnt`)

```bash
export GBNT_API_TOKEN="my-gubernator-api-token"

# 1. Clúster y Nodos (Centurions)
gbnt legion init --advertise-addr 192.168.252.48
gbnt legion join-token
gbnt node ls
gbnt node label node-gbnt-worker1 gpu=nvidia zone=eu-1

# 2. Stacks (Legions), Servicios y Tareas
gbnt stack deploy -c docker-compose.yml mi-stack
gbnt stack ls
gbnt service scale api=3
gbnt service rm api
gbnt task ls
gbnt task logs <task-id>

# 3. Secretos (The Praetorian Guard) y OpenBao Vault
gbnt secret enable
gbnt secret status
gbnt secret ls
gbnt secret set DB_PASSWORD 's3cr3t!' --scope payments
gbnt secret rm DB_PASSWORD

# 4. Almacenamiento, Backups y GlusterFS (The Granaries)
gbnt volume ls
gbnt backup create <volume-name> --freeze
gbnt mount ls
gbnt gluster status

# 5. Seguridad, SBOM, Firma y Cumplimiento
gbnt scan nginx:latest
gbnt sbom nginx:latest --format cyclonedx
gbnt security key generate
gbnt image sign nginx:latest
gbnt dora && gbnt nis2 && gbnt cis && gbnt iso27001 && gbnt security ens

# 6. Observabilidad SRE y SLOs
gbnt monitor init
gbnt monitor status
gbnt slo ls
gbnt slo sync

# 7. Versión y Métricas Públicas de Adopción
gbnt version --metrics
```

---

> 📌 **Repositorio Oficial:** [https://github.com/gubernator-org/gubernator](https://github.com/gubernator-org/gubernator)  
> 📖 **Documentación Online (GitHub Pages):** [https://gubernator-org.github.io/gubernator/](https://gubernator-org.github.io/gubernator/)
