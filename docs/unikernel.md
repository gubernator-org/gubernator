# Guía de Unikernels y Stacks Híbridos (Gubernator v5.0.0)

Gubernator `v5.0.0` permite ejecutar **contenedores Docker** y **Unikernels** simultáneamente en los mismos servidores Centurion, gestionándolos desde un único `docker-compose.yml`, una misma tabla de Stacks y una misma red de servicios con **CoreDNS** y **Caddy Ingress**.

---

## 1. ¿Qué es un Stack Docker, Unikernel o Híbrido en Gubernator?

| Tipo de Stack | Icono en Dashboard | Descripción |
| :--- | :--- | :--- |
| **Docker** | Icono **azul** | Todos los servicios del Compose corren como contenedores Docker estándar (`runc`). |
| **Unikernel** | Icono **naranja** | Todos los servicios corren como MicroVMs Unikernel aisladas mediante Unikraft (`kraft` + QEMU/KVM o Firecracker). |
| **Híbrido (`hybrid`)** | **Ambos iconos** (azul + naranja) | El mismo `docker-compose.yml` combina servicios Docker (p. ej. bases de datos o GPU) con servicios Unikernel (p. ej. edge proxy o microservicios ultra-ligeros). |

---

## 2. Cómo declarar el Runtime en `docker-compose.yml`

### Opción A — Estándar Compose por servicio (`runtime:`) — *Recomendada*

Es la forma más limpia y permite **Stacks Híbridos** sin esfuerzo:

```yaml
name: web-hybrid

services:
  proxy:
    image: unikraft.org/nginx:1.15
    runtime: unikernel
    command: "/nginx -c /nginx/conf/nginx.conf"
    ports:
      - "8080:80"
    labels:
      - "ingress.host=web-hybrid.gbnt.local"
      - "gbnt.caddy.port=8080"
      - "gbnt.unikernel.plat=qemu"
      - "gbnt.unikernel.vcpus=1"
      - "gbnt.unikernel.memory=256M"

  backend:
    image: python:3.11-alpine
    runtime: docker
    command: python3 -m http.server 9000
    ports:
      - "9000:9000"
```

### Opción B — Extensión raíz `x-gbnt-runtime` (para Stacks 100% Unikernel)

```yaml
name: pure-unikernel-api
x-gbnt-runtime: unikernel

services:
  api:
    image: unikraft.org/helloworld:latest
    ports:
      - "8080:8080"
    labels:
      - "gbnt.unikernel.vcpus=2"
      - "gbnt.unikernel.memory=128M"
      - "gbnt.unikernel.kvm=auto"
```

### Opción C — Etiquetas *Labels-First* (`gbnt.runtime` y `gbnt.unikernel.*`)

Si un servicio incluye `gbnt.runtime=unikernel` o cualquier etiqueta `gbnt.unikernel.*`, Gubernator lo detecta automáticamente como Unikernel aunque no hayas especificado `runtime:`:

```yaml
services:
  cache:
    image: unikraft.org/redis:7.0
    labels:
      - "gbnt.runtime=unikernel"
      - "gbnt.unikernel.memory=512M"
      - "gbnt.unikernel.rootfs=initrd"
```

---

## 3. Gestión desde el Dashboard Web y CLI

### En la Web UI
- **Legions (Stacks):** La nueva columna **`RUNTIME`** muestra el icono azul (Docker), naranja (Unikernel) o ambos (`HYBRID`). Al expandir un stack híbrido (`>`), cada instancia hija muestra su propio icono de runtime. Además dispones de filtros rápidos (`All Runtimes`, `Docker`, `Unikernel`, `Hybrid`).
- **Containers / Workloads (`TasksPage`):**
  - Los Unikernels aparecen con su icono naranja y sus menús adaptados automáticamente:
  - **Shell** y **Pause/Resume** aparecen deshabilitados con explicación (*"Not available in Unikernel"* / *"Not supported by Unikernel VMM"*), ya que un Unikernel no tiene shell ni espacio de usuario Linux tradicional.
  - **Logs** pasa a mostrarse como **`Serial Logs`** para consultar la salida de consola serie del Unikernel.
  - **Autoscale:** los Unikernels soportan escalado horizontal por **CPU**; el modo **GPU NVIDIA/CUDA** queda bloqueado como exclusivo de Docker.
- **Centurions:** La columna **`RUNTIMES`** muestra qué motores soporta cada servidor y si dispone de aceleración hardware **`KVM`** o emulación **`QEMU`** TCG.

### En la CLI (`gbnt`)

```bash
# Desplegar forzando runtime desde CLI (opcional)
gbnt stack deploy -c app.yml --runtime unikernel

# Ver stacks con su columna RUNTIME (docker / unikernel / hybrid)
gbnt stack ls

# Ver instancias con su RUNTIME
gbnt task ls

# Ver capacidades de los Centurions (docker,unikernel(kvm))
gbnt node ls
```

---

## 4. Solución de Problemas (KVM vs QEMU TCG y Multi-Arquitectura)

- **El servidor no tiene `/dev/kvm`:** Con `gbnt.unikernel.kvm=auto` (valor por defecto), Gubernator añade `--disable-acceleration` automáticamente al lanzar `kraft run` para usar emulación QEMU TCG sin fallos.
- **Imágenes `x86_64`-only en hosts ARM64 (p. ej. `unikraft.org/nginx:1.25`):** Gubernator detecta si la imagen OCI solo existe para `x86_64`, descarga esa variante automáticamente y arranca `qemu-system-x86_64` con `--disable-acceleration`. Asegúrate de tener instalado `qemu-system-x86` además de `qemu-system-arm`.
- **Directorios unificados de KraftKit:** Gubernator almacena toda la caché, runtime, manifiestos y logs serie bajo `/var/lib/gubernator/unikernels/{runtime,config,manifests,sources,<instance>}` evitando colisiones de permisos `sudo`/usuario.
- **Exigir aceleración hardware:** Si necesitas rendimiento nativo KVM, añade `- "gbnt.unikernel.kvm=true"`. El planificador solo colocará esa instancia en Centurions con `gbnt.node.unikernel.kvm=true`.
- **Error `Shell is not supported for unikernel workloads`:** Es el comportamiento esperado por seguridad y arquitectura; utiliza **`Serial Logs`** o **`View Details`** para diagnosticar el Unikernel.

---

## 5. Autoría en Compose Studio y Gubernator Copilot

1. Abre **Compose Studio** en el dashboard (`http://<MANAGER_IP>:4001/`):
   - En la barra superior verás en tiempo real el indicador **`DOCKER`**, **`UNIKERNEL`** o **dual-icon `HYBRID`** según los servicios del archivo YAML.
   - En el panel derecho (**Gubernator Copilot**), usa el conmutador **`Docker` / `Unikernel`** en la cabecera del servicio seleccionado para cambiar su runtime.
2. Usa la **pestaña naranja `Unikernel`** del Copilot:
   - Todos los ajustes específicos (`VMM QEMU/Firecracker`, `KVM Auto / Required / TCG`, `Memory`, `vCPUs`, `RootFS`, `Placement Affinity`) muestran la insignia **`SOLO UNIKERNEL`** e insertan las etiquetas `gbnt.unikernel.*` o `gbnt.node.runtime.unikernel` en el bloque exacto.
   - En la pestaña **`Cluster & Scale`**, las opciones incompatibles con Unikernel (escalado y afinidad **GPU NVIDIA / CUDA**) muestran la insignia **`SOLO DOCKER`**.
3. En el **Navigator de Bloques** usa el filtro **`Unikernel Only`** para localizar rápido configuraciones de microVM, o importa una de las 3 plantillas listas para usar (**NGINX Edge MicroVM**, **Redis Cache MicroVM**, o **Hybrid Gateway Unikernel + Postgres Docker**).

---

## 6. Aprovisionamiento de Infraestructura (Ansible, Terraform y Alta de Nodos)

### Ansible (`site.yml --tags unikernel`)
El playbook maestro `ansible/site.yml` (y su espejo `ansible-playbooks/site.yml`) ejecuta el rol `roles/unikernel/` justo después de instalar Docker CE:
- Instala QEMU multi-arquitectura (`x86_64` / `arm64`), herramientas bridge, carga módulos KVM (`kvm`, `tun`, `vhost_net`), instala `/usr/local/bin/kraft` y activa el puente `gbnt-uk0` (`10.200.0.1/24`) mediante `gbnt-unikernel-net.service`.
- Configura `GBNT_UNIKERNEL_ENABLED`, `GBNT_UNIKERNEL_DRIVER`, `GBNT_UNIKERNEL_BRIDGE` y `GBNT_UNIKERNEL_DIR` directamente en `gbnt-manager.service` y `gbnt-worker.service`.

### Terraform (`enable_unikernel`, `unikernel_driver`)
Todos los módulos de nube (`aws`, `digitalocean`, `gcp`, `hetzner`, `proxmox`) propagan `enable_unikernel = true` y `unikernel_driver = "kraft"` a `ansible/inventory.ini`. En GCP puedes activar además `enable_nested_virtualization = true` en `terraform.tfvars` para exponer `/dev/kvm` dentro de instancias Compute Engine.

### Alta de Nodos por SSH (`POST /api/node/add`) y Lab Multipass
Al añadir un Centurion desde la UI o con `scripts/recreate-cluster-{2,3,4}nodes.sh`, Gubernator aprovisiona QEMU + `kraft` y monta `/var/lib/gubernator/unikernels` y `/dev/kvm` (si está disponible) en el contenedor `gbnt-worker`.
