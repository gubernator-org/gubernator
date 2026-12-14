# Gubernator Unikernel & Hybrid Stack Examples (`v5.0.0+`)

Esta colección reúne ejemplos progresivos para desplegar **Unikernels puros** (motor Unikraft / QEMU / KVM o TCG) y **Stacks Híbridos** que combinan microVMs Unikernel con contenedores Docker dentro de un mismo archivo Compose.

---

## Iconografía y Clasificación en Gubernator

* **Unikernel puro (`runtime: unikernel`):** En **Legions (Stacks)** y **Containers (Tasks)** aparece identificado con el **icono naranja**. Opciones exclusivas de Linux/Docker como `Shell` o `Pause/Resume` quedan deshabilitadas de forma segura; dispones de **`Serial Logs`** y **`View Details`** para inspeccionar la microVM.
* **Stack Híbrido (`hybrid`):** En **Legions (Stacks)** muestra **ambos iconos juntos** (azul Docker + naranja Unikernel) con el distintivo `HYBRID`, mientras que al desplegar la fila cada servicio e instancia muestra el icono de su propio motor.

---

## Catálogo de Ejemplos

| Archivo | Stack / Tipo | Sintaxis Compose | Servicios y Motores |
| :--- | :--- | :--- | :--- |
| [`01-unikernel-nginx-edge.yml`](01-unikernel-nginx-edge.yml) | **Unikernel** (`unikernel`) | Estándar `runtime: unikernel` | `edge` (`unikraft.org/nginx:1.15`, Unikernel + Caddy Ingress `edge-uk.gbnt.local`) |
| [`02-unikernel-redis-cache.yml`](02-unikernel-redis-cache.yml) | **Unikernel** (`unikernel`) | Extensión raíz `x-gbnt-runtime: unikernel` | `cache` (`unikraft.org/redis:7.0`, Unikernel 2 vCPU / 256M) |
| [`03-unikernel-labels-helloworld.yml`](03-unikernel-labels-helloworld.yml) | **Unikernel** (`unikernel`) | *Labels-First* (`gbnt.runtime=unikernel` + `gbnt.unikernel.*`) | `helloworld` (`unikraft.org/nginx:1.15` daemon vía labels + Caddy `hello-uk.gbnt.local`) |
| [`04-hybrid-gateway-postgres.yml`](04-hybrid-gateway-postgres.yml) | **Híbrido** (`hybrid`) | `runtime:` mixto por servicio | `gateway` (**Unikernel** NGINX `1.15`) + `database` (**Docker** PostgreSQL 16) |
| [`05-hybrid-edge-redis-api.yml`](05-hybrid-edge-redis-api.yml) | **Híbrido Multi-Servicio** (`hybrid`) | `runtime:` mixto + Sloth SLO | `edge-proxy` (**Unikernel** NGINX `1.15`) + `session-cache` (**Unikernel** Redis) + `orders-api` (**Docker** + Sloth SLO) |

---

## Despliegue Rápido por CLI (`gbnt`)

```bash
# 1. Verifica qué Centurions tienen habilitado el motor Unikernel
gbnt node ls

# 2. Despliega un Unikernel puro (icono naranja)
gbnt stack deploy -c examples/example-unikernels/01-unikernel-nginx-edge.yml

# 3. Despliega un Stack Híbrido (Unikernel + Docker, doble icono HYBRID)
gbnt stack deploy -c examples/example-unikernels/04-hybrid-gateway-postgres.yml

# 4. Comprueba el runtime de stacks, servicios e instancias
gbnt stack ls
gbnt task ls
```

También puedes desplegar las plantillas integradas directamente desde el Dashboard Web (**POC Examples ➔ Unikernels & Hybrid**) o por CLI:

```bash
gbnt examples deploy unikernel-nginx-edge
gbnt examples deploy hybrid-gateway-postgres
```

---

## Notas sobre KVM vs QEMU TCG (`--no-kvm`)

* Todos los ejemplos usan `gbnt.unikernel.kvm=auto` por defecto.
* En servidores *bare-metal* o VMs con virtualización anidada (`/dev/kvm` accesible), `kraft` arranca la microVM con aceleración hardware KVM.
* En nodos cloud o VMs locales (como Multipass en Apple Silicon) sin `/dev/kvm`, Gubernator añade `--disable-acceleration` automáticamente para ejecutar la microVM en modo emulación **QEMU TCG** sin intervención manual.
* Nota: `unikraft.org/helloworld:latest` es un binario de demostración *one-shot* que imprime su mensaje y termina tras ~1s; por eso los ejemplos de servidor HTTP utilizan `unikraft.org/nginx:1.15` (nativo tanto en `arm64` como en `x86_64`), mientras que los hosts ARM64 instalan también `qemu-system-x86` para emular imágenes `x86_64` como `nginx:1.25`.
