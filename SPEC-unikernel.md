# Gubernator v5.0.0 — Especificación Dual-Runtime: Docker + Unikernels + Stacks Híbridos (`SPEC-unikernel.md`)

> **Versión:** `v5.0.0` (Fases 1, 2 y 3 implementadas; Fases 4 y 5 en hoja de ruta)  
> **Motores soportados simultáneamente:** **Docker Engine** (`runc`) + **Unikraft (`kraft` / KraftKit sobre QEMU-KVM / Firecracker)**  
> **Modos de Stack Compose:** `docker` (puro), `unikernel` (puro) y `hybrid` (mixto Docker + Unikernel en un mismo `docker-compose.yml`)

---

## 1. Visión General y Principios de Diseño

A partir de la versión **`v5.0.0`**, Gubernator deja de ser un orquestador mono-runtime (exclusivamente Docker) para convertirse en una plataforma **Dual-Runtime**, donde **cada servidor Centurion (Manager y Workers)** puede ejecutar en paralelo:

1. **Contenedores Docker** (`gbnt-<taskID>`) mediante `dockerd` / `containerd`.
2. **MicroVMs Unikernel** (`gbnt-uk-<taskID>`) mediante el motor **Unikraft (`kraft`)** sobre **QEMU/KVM** (con *fallback* automático a emulación QEMU TCG cuando `/dev/kvm` no está disponible) o **Firecracker**.
3. **Stacks Híbridos (`hybrid`)**: un único `docker-compose.yml` puede combinar servicios Docker (p. ej. `postgres:16-alpine` o GPU/AI) con servicios Unikernel (p. ej. API gateways, proxies o microservicios de baja latencia `unikraft.org/nginx:1.25`), compartiendo descubrimiento de servicios vía **CoreDNS (`*.gbnt.local`)** y enrutamiento HTTPS vía **Caddy Ingress**.

---

## 2. Arquitectura Dual-Runtime

### 2.1 Topología de Nodo y Clúster

```mermaid
flowchart TB
    User["Usuario (Web UI :4001 / CLI gbnt)"] --> API["Gubernator Manager (:4000 / :4001)"]
    API --> Parser["Compose & Runtime Resolver<br/>(internal/unikernel/compose.go)"]
    Parser --> DB["SQLite State<br/>(Stack.Runtime: docker | unikernel | hybrid)"]
    Parser --> Sched["Scheduler & Affinity Engine<br/>(gbnt.node.runtime.* / kvm)"]

    Sched -->|Docker Task| ExecD["Docker Executor<br/>(internal/docker)"]
    Sched -->|Unikernel Task| ExecU["Unikernel Executor<br/>(internal/unikernel)"]

    subgraph Node["Centurion Node (Manager o Worker via SSH / Agent)"]
        direction LR
        ExecD --> DockerD["Docker Engine (runc)<br/>gbnt-<taskID>"]
        ExecU --> KraftD["KraftDriver (kraft CLI)<br/>gbnt-uk-<taskID>"]
        KraftD --> VMM["QEMU / KVM (o TCG fallback)<br/>/ Firecracker MicroVM"]
        DockerD --- Net["Red Clúster: gbnt-net + gbnt-uk0"]
        VMM --- Net
        Net --- DNS["CoreDNS (:53) + Caddy Ingress (:80/:443)"]
    end
```

### 2.2 Flujo de Despacho de un Stack Híbrido

```mermaid
sequenceDiagram
    participant U as Usuario (UI / CLI)
    participant P as Compose Resolver
    participant S as Scheduler
    participant D as Docker Engine
    participant K as Unikernel Engine (kraft)
    participant A as Aqueducts (CoreDNS + Caddy)

    U->>P: Deploy docker-compose.yml
    P->>P: Resuelve runtime por servicio (gateway=unikernel, db=docker)
    P->>P: Calcula Stack.Runtime = "hybrid"
    P->>S: Planifica Stack (atómico si un nodo soporta ambos, o split multi-host)
    par Servicio Docker (db)
        S->>D: Pull & Run gbnt-<taskID>
    and Servicio Unikernel (gateway)
        S->>K: kraft pkg pull + kraft run gbnt-uk-<taskID>
    end
    D-->>A: Actualiza hosts CoreDNS + rutas Caddy
    K-->>A: Actualiza hosts CoreDNS + rutas Caddy
```

---

## 3. Modelo de Datos y Persistencia (`internal/db`)

Los tres modelos principales del plano de control incorporan soporte explícito de runtime (con retrocompatibilidad automática a `"docker"` mediante hooks `BeforeSave` y `AfterFind`):

| Modelo | Campo(s) nuevos | Valores posibles | Propósito |
| :--- | :--- | :--- | :--- |
| **`Stack`** | `Runtime` (`varchar(32)`) | `"docker"`, `"unikernel"`, `"hybrid"` | Identifica si el stack contiene solo Docker, solo Unikernel o mezcla ambos. |
| **`Service`** | `Runtime` (`varchar(32)`), `UnikernelConfig` (JSON) | `"docker"`, `"unikernel"` | Define el motor de cada servicio y sus parámetros VMM (`UnikernelConfig`). |
| **`Task`** | `Runtime` (`varchar(32)`) | `"docker"`, `"unikernel"` | Enruta ciclo de vida, logs, inspect, watchdog y bloqueo de shell/pause. |

### Estructura `UnikernelConfig`

```go
type UnikernelConfig struct {
	Driver      string   `json:"driver,omitempty"`       // default "kraft"
	Platform    string   `json:"platform,omitempty"`     // "qemu", "fc" (firecracker), "xen"
	Arch        string   `json:"arch,omitempty"`         // "x86_64", "arm64"
	VCPUs       int      `json:"vcpus,omitempty"`        // default 1
	Memory      string   `json:"memory,omitempty"`       // p.ej. "256M", "512M"
	KVM         string   `json:"kvm,omitempty"`          // "auto", "true", "false"
	Kernel      string   `json:"kernel,omitempty"`       // ruta explícita a imagen kernel
	Initrd      string   `json:"initrd,omitempty"`       // ruta explícita a initrd/cpio
	RootfsType  string   `json:"rootfs_type,omitempty"`  // "initrd", "9pfs", "virtiofs", "erofs"
	NetworkMode string   `json:"network_mode,omitempty"` // "bridge", "tap", "user"
	Args        []string `json:"args,omitempty"`         // argumentos de arranque kernel/app
}
```

---

## 4. Especificación Compose YAML (`docker-compose.yml`)

### 4.1 Prioridad de Detección por Servicio (`ResolveServiceRuntime`)

Implementado en [`internal/unikernel/compose.go`](internal/unikernel/compose.go), Gubernator evalúa cada servicio en este orden estricto:

1. **Campo estándar de Compose Spec `runtime:`**, o extensiones `x-gbnt-runtime:` / `x-runtime:` en el servicio.
   - Aliases reconocidos para Unikernel: `unikernel`, `unikernels`, `unikraft`, `kraft`, `qemu`, `firecracker`, `fc`, `urunc`, `io.containerd.urunc.v2`.
   - Aliases para Docker: `docker`, `runc`, `container` (o vacío).
2. **Etiqueta explícita de servicio o constraint**: `gbnt.runtime=unikernel|docker` o `gbnt.service.runtime=unikernel|docker`.
3. **Autodetección por labels `gbnt.unikernel.*`**: si el servicio declara cualquier etiqueta `gbnt.unikernel.*` (y no tiene override explícito a `docker`), se clasifica automáticamente como `unikernel`.
4. **Heurística de imagen OCI Unikraft**: imágenes con prefijo `unikraft.org/` o `kraftkit.sh/` (salvo override explícito `runtime: docker` o `gbnt.runtime=docker`).
5. **Hint a nivel raíz de stack**: `x-gbnt-runtime: unikernel` o `x-runtime: unikernel` (o `--runtime unikernel` en CLI / parámetro `runtime` en API).
6. **Valor por defecto**: `docker`.

> [!NOTE]
> **Precedencia de Overrides en Stacks Híbridos:** Si declaras `x-gbnt-runtime: unikernel` en la raíz del Compose pero un servicio concreto declara `runtime: docker` (o `gbnt.runtime=docker`), ese servicio se ejecutará en Docker y el stack quedará clasificado automáticamente como **`hybrid`**.

### 4.2 Referencia Completa de Labels `gbnt.unikernel.*`

| Etiqueta / Propiedad | Valores / Ejemplo | Por defecto | Descripción |
| :--- | :--- | :--- | :--- |
| `runtime` (estándar Compose) | `unikernel` \| `docker` \| `runc` | `docker` | Selector estándar por servicio. |
| `x-gbnt-runtime` (raíz/servicio) | `unikernel` \| `docker` \| `hybrid` | `docker` | Extensión Compose de Gubernator. |
| `gbnt.runtime` | `unikernel` \| `docker` | — | Equivalente *Labels-First* por servicio. |
| `gbnt.unikernel.driver` | `kraft` | `kraft` | Driver del motor Unikernel. |
| `gbnt.unikernel.plat` / `platform` | `qemu` \| `fc` \| `xen` | `qemu` | Hipervisor / VMM objetivo (`fc` = Firecracker). |
| `gbnt.unikernel.arch` | `x86_64` \| `arm64` | Host arch | Arquitectura objetivo de la MicroVM. |
| `gbnt.unikernel.vcpus` | `1`, `2`, `4` | `1` (o `cpus`) | Número de vCPUs asignadas a la MicroVM. |
| `gbnt.unikernel.memory` / `mem` | `128M`, `256M`, `1G` | `256M` (o `mem_limit`) | Memoria RAM exclusiva asignada a la MicroVM. |
| `gbnt.unikernel.kvm` | `auto` \| `true` \| `false` | `auto` | `auto` usa KVM si `/dev/kvm` es accesible en arquitectura nativa y hace fallback a QEMU TCG (`--disable-acceleration`); `true` exige un nodo con `gbnt.node.unikernel.kvm=true`. |
| `gbnt.unikernel.rootfs` | `cpio` \| `erofs` \| `initrd` | `cpio` | Tipo de sistema de archivos raíz (`--rootfs-type` en KraftKit `0.13+` acepta `cpio` y `erofs`; `initrd` usa el valor por defecto del paquete OCI). |
| `gbnt.unikernel.net` / `network` | `bridge` \| `tap` \| `user` | `bridge` | Modo de red conectado al puente `gbnt-uk0`. |
| `gbnt.unikernel.kernel` | `/ruta/kernel` | — | Kernel Unikernel explícito (opcional). |
| `gbnt.unikernel.initrd` | `/ruta/initrd.cpio` | — | Imagen initrd explícita (opcional). |
| `gbnt.unikernel.args` | `"-c /etc/nginx.conf"` | `command` | Argumentos pasados tras `--` al boot de la aplicación. |

### 4.3 Ejemplos de `docker-compose.yml`

#### A) Stack 100% Unikernel (Estándar `runtime: unikernel`)

```yaml
name: uk-nginx-edge

services:
  edge:
    image: unikraft.org/nginx:1.25
    runtime: unikernel
    ports:
      - "8080:80"
    labels:
      - "ingress.host=edge.gbnt.local"
      - "gbnt.caddy.port=8080"
      - "gbnt.unikernel.plat=qemu"
      - "gbnt.unikernel.vcpus=2"
      - "gbnt.unikernel.memory=256M"
      - "gbnt.unikernel.kvm=auto"
      - "gbnt.unikernel.rootfs=initrd"
```

#### B) Stack Híbrido (`hybrid`: Gateway Unikernel + Base de Datos Docker)

```yaml
name: hybrid-shop-api

services:
  gateway:
    image: unikraft.org/nginx:1.25
    runtime: unikernel
    ports:
      - "8088:80"
    labels:
      - "ingress.host=shop.gbnt.local"
      - "gbnt.caddy.port=8088"
      - "gbnt.unikernel.plat=qemu"
      - "gbnt.unikernel.memory=256M"
      - "gbnt.unikernel.vcpus=1"

  database:
    image: postgres:16-alpine
    runtime: docker
    environment:
      POSTGRES_PASSWORD: secret
      POSTGRES_DB: shop
    volumes:
      - /var/contenedores/shop-pg:/var/lib/postgresql/data
```

---

## 5. Motor Unikernel (`internal/unikernel`) y Despacho Multi-Nodo

### 5.1 Interfaz `Driver` y `KraftDriver`

- **Convención de nombres:**
  - Contenedores Docker: `gbnt-<taskID>`
  - Instancias Unikernel: `gbnt-uk-<taskID>`
  Esta separación por prefijo garantiza que la reconciliación y la limpieza de huérfanos (`PruneOrphanContainers` vs `PruneOrphanInstances`) jamás colisionen entre sí.
- **Estado local, rutas KraftKit unificadas y consola serie:**
  - Directorio configurable vía `GBNT_UNIKERNEL_DIR` (por defecto `/var/lib/gubernator/unikernels/`, con fallback a `~/.gbnt/unikernels/`).
  - Cada instancia guarda en `/var/lib/gubernator/unikernels/<instanceName>/` su `meta.json` (metadatos VMM, plataforma, arquitectura, RAM, KVM, capacidades) y `console.log` (salida de consola serie capturada).
  - Todos los comandos `kraft` comparten explícitamente `--runtime-dir`, `--config-dir`, `--manifests-dir` y `--sources-dir` bajo `/var/lib/gubernator/unikernels/` con `KRAFTKIT_NO_WARN_SUDO=1` y `--no-prompt --log-type basic` para evitar conflictos de permisos y parseo JSON limpio.
- **Compatibilidad KraftKit `0.13.1`, KVM vs QEMU TCG (`--disable-acceleration`) y fallback cruzado `arm64 → x86_64`:**
  - En nodos *bare-metal* o VMs con virtualización anidada (`/dev/kvm` accesible R/W) y arquitectura coincidente, `KraftDriver` arranca con KVM habilitado.
  - En nodos sin `/dev/kvm` o cuando se ejecuta emulación cruzada (`x86_64` sobre host `arm64`), `KraftDriver` añade **`--disable-acceleration`** (`-W`) automáticamente para arrancar mediante QEMU TCG (`qemu-system-x86_64` / `qemu-system-aarch64`).
  - `PullImage` y `resolveLocalPackageArch` intentan descargar `--plat qemu --arch <hostArch>` y, si una imagen OCI Unikraft (como `unikraft.org/nginx:1.25`) solo existe publicada en `x86_64`, realizan fallback automático a `x86_64` con TCG emulado.
  - Tanto `StartInstance` como `RemoteStartCommand` verifican `kraft ps -a -o json` tras el arranque; si el Unikernel termina inmediatamente (`exited`/`dead`), devuelven el extracto real de `console.log` en el error de la tarea.
- **Coordinación Worker / Manager / Watchdog y ejecución por SSH (`internal/api/executor.go`, `internal/cli/legion.go`, `internal/api/watchdog.go`):**
  - **Proactiva por SSH:** `executeRemoteWorkerUnikernelTask` utiliza los generadores seguros en [`internal/unikernel/remote.go`](internal/unikernel/remote.go) (`RemoteStartCommand`, `RemoteStopCommand`, `RemoteActionCommand`, `RemoteLogsCommand`, `RemoteInspectCommand`).
  - **Sin colisiones de estado:** el bucle del agente worker solo arranca tareas Unikernel en estado `pending` (evitando competir mientras Manager ejecuta el pull/arranque por SSH), y el Watchdog solo inspecciona instancias que ya están en estado `running`.

---

## 6. Capacidades de Nodo y Planificación (Scheduler)

### 6.1 Etiquetas de Sistema Autodetectadas

Tanto el Manager ([`internal/db/db.go`](internal/db/db.go)) como los Workers al unirse o enviar heartbeat ([`internal/cli/legion.go`](internal/cli/legion.go)) publican estas etiquetas en `Node.Labels`:

| Label de Nodo | Valores | Significado |
| :--- | :--- | :--- |
| `gbnt.node.runtime.docker` | `true` \| `false` | Presencia del CLI/daemon de Docker. |
| `gbnt.node.runtime.unikernel` | `true` \| `false` | Presencia de `kraft` o `qemu-system-*` (sobreescribible con `GBNT_UNIKERNEL_ENABLED`). |
| `gbnt.node.unikernel.driver` | `kraft` | Driver activo (`GBNT_UNIKERNEL_DRIVER`). |
| `gbnt.node.unikernel.kvm` | `true` \| `false` | Disponibilidad R/W de `/dev/kvm` (sobreescribible con `GBNT_UNIKERNEL_KVM`). |

### 6.2 Reglas de Planificación

- **Servicio Unikernel:** evita nodos con `gbnt.node.runtime.unikernel=false` y prioriza nodos que anuncian `gbnt.node.runtime.unikernel=true`. Si el servicio exige `gbnt.unikernel.kvm=true`, filtra a nodos con `gbnt.node.unikernel.kvm=true`.
- **Stack Híbrido (`hybrid`):**
  1. Si existe un Centurion activo que soporta ambos runtimes (`docker=true` y `unikernel=true`) y cumple todos los constraints, el stack se despliega de forma atómica en ese nodo.
  2. Si ningún nodo único cumple ambos requisitos (p. ej. un clúster heterogéneo con nodos Docker-only y nodos Unikernel-only), Gubernator conmuta automáticamente a **planificación distribuida por servicio (`multi-host`)**, ubicando los servicios Docker en nodos Docker y los Unikernels en nodos Unikernel.

---

## 7. API REST, Web API y CLI

### 7.1 Endpoints y Guardas de Capacidad

| Endpoint | Comportamiento Docker | Comportamiento Unikernel |
| :--- | :--- | :--- |
| `GET /api/runtime/capabilities` | Lista capacidades locales y de todos los Centurions | Incluye `unikernel_available`, `unikernel_driver`, `kvm_available` |
| `POST /api/task/:id/action` (`start`, `stop`, `restart`) | Ejecuta en Docker | Ejecuta en `kraft` (local o SSH remoto) y actualiza DB + Aqueducts |
| `POST /api/task/:id/action` (`pause`, `unpause`) | Pausa / reanuda contenedor | **HTTP `400 Bad Request`**: la VMM Unikernel no soporta `pause`/`unpause` |
| `GET /api/task/:id/shell` (WebSocket) | Abre `/bin/sh` vía PTY | **HTTP `400 Bad Request`** previo al upgrade WS (*"unikernels have no OS shell or userspace"*) |
| `GET /api/task/:id/logs` | `docker logs --tail 200` | `kraft logs` / consola serie (`console.log`) |
| `GET /api/task/:id/inspect` | `docker inspect` | JSON estructurado (`InstanceDetails` con `capabilities: {shell: false, pause: false, ...}`) |

### 7.2 Comandos CLI (`gbnt`)

- `gbnt stack ls`: muestra la columna `RUNTIME` (`docker`, `unikernel`, `hybrid`).
- `gbnt stack services <id>`: muestra la columna `RUNTIME` por servicio.
- `gbnt stack deploy -c compose.yml --runtime unikernel`: permite forzar o sugerir el runtime desde CLI.
- `gbnt task ls`: muestra la columna `RUNTIME` por instancia.
- `gbnt node ls`: muestra la columna `RUNTIMES` (p. ej. `docker,unikernel(kvm)`).

---

## 8. Interfaz Web (Flutter) y Matriz de Capacidades

### 8.1 Sistema Visual Dual-Icon

- **Docker:** icono azul (`web-ui/assets/images/runtime_docker.png`).
- **Unikernel:** icono naranja (`web-ui/assets/images/runtime_unikernel.png`).
- **Híbrido (`hybrid`):** muestra **ambos iconos juntos** (azul + naranja) con etiqueta **`HYBRID`** y tooltip descriptivo.

### 8.2 Matriz de Acciones en Menús (`TasksPage` y `LegionsPage`)

| Acción | Docker | Unikernel | En UI para Unikernel |
| :--- | :---: | :---: | :--- |
| **Start / Stop / Restart / Remove** | ✅ | ✅ | Habilitado (enrutado al motor Unikernel) |
| **Logs** | ✅ | ✅ | Etiquetado como **`Serial Logs`** |
| **View Details (Inspect)** | ✅ | ✅ | Muestra metadatos de MicroVM (VMM, vCPU, RAM, KVM) |
| **Shell (`/bin/sh`)** | ✅ | ❌ | **Deshabilitado** con subtítulo *"Not available in Unikernel"* |
| **Pause / Resume** | ✅ | ❌ | **Deshabilitado** con subtítulo *"Not supported by Unikernel VMM"* |
| **Autoscale (CPU)** | ✅ | ✅ | Habilitado para escalado horizontal por CPU |
| **Autoscale (GPU NVIDIA/CUDA)** | ✅ | ❌ | Deshabilitado en `AutoscaleControlDialog` con badge `ONLY DOCKER` |

---

## 9. Fase 4 — Compose Studio & Gubernator Copilot

### 9.1 Detector Dual-Runtime en Tiempo Real y Selector por Servicio
- [`web-ui/lib/utils/compose_smart_merger.dart`](web-ui/lib/utils/compose_smart_merger.dart):
  - `detectServiceRuntime(yaml, serviceName)`: inspecciona `runtime:`, `x-gbnt-runtime:` y etiquetas `gbnt.runtime` / `gbnt.unikernel.*` del servicio (con herencia del nivel raíz).
  - `detectStackRuntime(yaml)`: recorre todos los servicios declarados en `services:` y clasifica el Compose automáticamente como `docker`, `unikernel` o `hybrid`.
  - `setServiceRuntime(yaml, serviceName, runtime)`: inserta, actualiza o elimina `runtime: unikernel` / `runtime: docker` dentro del bloque YAML del servicio sin corromper otros campos.
- **Cabecera de Compose Studio** ([`compose_studio_page.dart`](web-ui/lib/screens/pages/compose_studio_page.dart)): muestra en vivo el `RuntimeBadge` del stack completo (Azul Docker, Naranja Unikernel o **Dual-Icon `HYBRID`**).
- **Selector por Servicio en Copilot** ([`compose_copilot_part.dart`](web-ui/lib/screens/pages/compose_studio/compose_copilot_part.dart)): cabecera `_buildTargetServiceHeader` con `RuntimeIcon` y `SegmentedButton` (`Docker` / `Unikernel`) para alternar el motor del servicio activo con un clic.

### 9.2 Pestaña Dedicada `Unikernel`, Marcado `SOLO UNIKERNEL` y `SOLO DOCKER`
- **Nueva pestaña naranja `Unikernel` en Copilot** (7.ª pestaña):
  - Catálogo de 12 tarjetas preconfiguradas etiquetadas explícitamente con pill **`SOLO UNIKERNEL`** (Hypervisor `qemu` / `fc`, KVM `auto`/`true`/`--disable-acceleration`, RootFS `cpio`/`erofs`, vCPUs `1`/`2`/`4`, RAM `64M`/`256M`/`512M`, `runtime: unikernel` e Inyección por etiquetas `gbnt.runtime=unikernel`, más affinity `gbnt.node.runtime.unikernel == true` y `gbnt.node.unikernel.kvm == true`).
- **Marcado `SOLO DOCKER` en incompatibilidades** (pestaña `Cluster & Scale`):
  - **Autoscale GPU (`nvidia-smi` / CUDA)** y nodo hardware **`GPU Nodes (NVIDIA CUDA)`** quedan marcados visiblemente con **`SOLO DOCKER`**, diferenciándolos de capacidades universales o exclusivas de Unikernel.
- **Blocks Navigator & Autocompletado YAML** ([`compose_blocks_navigator_part.dart`](web-ui/lib/screens/pages/compose_studio/compose_blocks_navigator_part.dart), [`compose_autocomplete.dart`](web-ui/lib/widgets/compose_autocomplete.dart)):
  - Nuevo segmento de navegación **`Unikernel Only`** (`#F97316`) para saltar al instante a etiquetas/campos Unikernel del YAML.
  - 11 snippets dedicados (`runtime: unikernel`, `x-gbnt-runtime: unikernel`, `gbnt.unikernel.plat`, `.vcpus`, `.memory`, `.kvm`, `.rootfs`, `.arch`, etc.) bajo la categoría `Unikernel Only`.
- **Plantillas de Inicio (`compose_templates_part.dart`)**:
  - `[Unikernel] Unikraft NGINX Edge MicroVM`
  - `[Unikernel] Unikraft Redis Cache MicroVM`
  - `[Hybrid] Unikernel Gateway + Postgres Docker`

---

## 10. Fase 5 — Ansible, Terraform, Node Onboarding & Labs

### 10.1 Rol de Ansible `unikernel` (`ansible/roles/unikernel/` y `ansible-playbooks/roles/unikernel/`)
- **Multi-Distribución:**
  - Debian / Ubuntu (`unikernel_debian.yml`): instala `qemu-system-x86` y `qemu-system-arm` (en `aarch64`/`arm64`, habilitando soporte dual nativo + emulación cruzada `x86_64`), `qemu-utils`, `iproute2`, `bridge-utils`, `curl`, `tar`.
  - RedHat / Rocky / AlmaLinux / Fedora (`unikernel_redhat.yml`): instala `qemu-kvm`, `qemu-img`, `iproute`, `curl`, `tar`.
- **Módulos de Kernel y KVM:** persiste e intenta cargar `kvm`, `tun`, `vhost_net` (+ `kvm_intel`/`kvm_amd` en x86_64) en `/etc/modules-load.d/gubernator-unikernel.conf`, añade los `docker_users` al grupo `kvm` si existe `/dev/kvm`, o informa fallback automático a QEMU TCG (`--disable-acceleration`).
- **CLI Unikraft (`kraft`) y Puente `gbnt-uk0`:** instala `/usr/local/bin/kraft` de forma no interactiva (`HAS_TTY=n ASK_SUDO=n sh -s -- -y` desde `https://get.kraftkit.sh`), crea `/var/lib/gubernator/unikernels/{images,instances,runtime,config,manifests,sources}`, despliega `gbnt-unikernel-net.service` (`gbnt-uk0` `10.200.0.1/24` + `net.ipv4.ip_forward=1`) y abre el interfaz en UFW / Firewalld.
- **Playbook maestro (`ansible/site.yml`) y systemd:** añade el play `2b. Unikernel Engine Installation` con tag `[unikernel]` y exporta `GBNT_UNIKERNEL_ENABLED`, `GBNT_UNIKERNEL_DRIVER`, `GBNT_UNIKERNEL_BRIDGE` y `GBNT_UNIKERNEL_DIR` en `gbnt-manager.service.j2` y `gbnt-worker.service.j2`.

### 10.2 Módulos Multi-Cloud Terraform (`terraform/{aws,digitalocean,gcp,hetzner,proxmox}`)
- Todos los proveedores incorporan las variables `enable_unikernel` (bool, default `true`) y `unikernel_driver` (`"kraft"`, `"firecracker"`), propagándolas automáticamente en `[cluster:vars]` al generar `ansible/inventory.ini`.
- **GCP (`terraform/gcp`):** añade `enable_nested_virtualization` (bool, default `false`) con bloque dinámico `advanced_machine_features` en manager y workers para habilitar KVM hardware en Compute Engine.

### 10.3 Onboarding SSH de Nodos y Scripts de Laboratorio
- **[`internal/api/node_add.go`](internal/api/node_add.go):** `AddNodeRequest.EnableUnikernel` (default `true`) aprovisiona QEMU + `kraft` + `/var/lib/gubernator/unikernels` vía SSH junto a Docker, monta `/var/lib/gubernator/unikernels`, `/usr/local/bin/kraft` y `--device /dev/kvm` en `gbnt-worker`, y exporta `GBNT_UNIKERNEL_*`.
- **Scripts Multipass ([`scripts/recreate-cluster-2nodes.sh`](scripts/recreate-cluster-2nodes.sh), `3nodes.sh`, `4nodes.sh`):** soportan `GBNT_INSTALL_UNIKERNEL=1` (por defecto) para provisionar QEMU + `kraft` automáticamente en entornos locales de pruebas.

---

## 11. Estabilidad de Redespacho, Reconciliación y Streaming en Vivo (`v5.1.0` — PRs #1, #2 y #3 de `Luisbh-dev`)

- **Reconciler Multi-Host y Protección de Stacks Detenidos (PR #2):**
  - `sweepStaleWorkers` solo marca como `dead` tareas activas (`running`, `pending`, `pulling`, `starting`) cuando un Worker pierde latido, respetando stacks pausados o detenidos manualmente.
  - `reconcileStackInternal` mantiene la distribución de stacks `multi-host` (`MultiHostNodeID`) usando `ScheduleSingleReplicaWithSpread` y serializa ciclos mediante `reconcileMu`.
- **Redeploy Atómico *Schedule-Before-Teardown* y Sticky Placement (PR #3):**
  - Tanto `DeployStackWithOptions` (`internal/api/stack.go`) como `deployStackHandler` (`internal/web/server.go`) planifican primero (respetando nodo *sticky*, constraints Unikernel y fallback `hybrid`), y solo tras éxito detienen las instancias anteriores mediante `stopTaskOnNode` / `stopOldTaskContainer` (enrutando Docker y Unikernels `gbnt-uk-*` de forma segura) y ejecutan el swap transaccional en SQLite.
- **Streaming de Logs en Vivo por WebSocket para Docker y Unikernels (PR #1):**
  - `GET /api/task/:id/logs/stream` transmite logs en tiempo real tanto de contenedores (`docker logs -f`) como de consolas serie Unikernel (`kraft logs -f` con fallback a `tail -F console.log`), local y por SSH, con `LogViewerDialog` interactivo (`Follow`, `Pause/Resume`, filtro, fallback REST y encabezado **`Serial Logs`** + icono naranja para Unikernels).
