# Laboratorio de pruebas: Zero-Downtime, Rollback/Rollforward, Volúmenes Git y Registries

Este directorio incluye un escenario listo para probar todas las funciones de **`v5.2.0` – `v5.3.1`** sobre el stack `demo-rollout`.

## Archivos incluidos
- `docker-compose.v1.yml`: **Blue-Green automático** con *Warm Standby* (`keep_standby=true`) y volumen Git `release-dir`.
- `docker-compose.v2-preview.yml`: Igual que v1 pero con `auto_promote=false` para probar **Preview URL** (`blue.`/`green.demo-rollout.gbnt.local`) y promoción manual.
- `docker-compose.v3-rolling.yml`: **Rolling Update** con 2 réplicas, lotes de 1 y `failure_action=rollback`.
- `setup-live-demo.sh`: Crea/actualiza el repositorio Git local `/var/contenedores/demo-git-origin.git` con páginas HTML visuales (`v1` Azul, `v2` Verde, `v3` Naranja) y genera un `.tar.gz` para probar subidas de imagen.

## Dónde encontrar cada función en el Dashboard (`http://192.168.252.48:4001`)
1. **Legions [Stacks] → `Rollouts & Revisions`**: tarjetas de cada stack con botones **Rollout / Redeploy**, **History & Diff**, **Rollback**, **Rollforward**, **Check Updates**, **Sync Git**, **Promote Preview / Abort** y **Prune Standby**.
2. **Legions [Stacks] → `Managed Stacks`**: chip clickeable `vN · BLUE/GREEN` al lado del nombre + botones rápidos al principio de la columna de acciones.
3. **Compose Studio / Edit YAML**: pestañas **Rollout** y **Git Volumes** en el panel Copilot.
4. **Image Security & SBOM**: botones superiores **Registries**, **Upload .tar** y **Pull**; en cada fila de imagen, **Push** y **Export `.tar.gz`**.
5. **Security & Directory → `Git Credentials`**: gestión cifrada AES-256-GCM de tokens PAT y claves SSH.

## Pruebas rápidas paso a paso

### 1. Ver la versión activa (`demo-rollout.gbnt.local`)
```bash
curl -sS -H "Host: demo-rollout.gbnt.local" http://192.168.252.48/ | grep "Demo Rollout"
```

### 2. Rollback y Rollforward instantáneo (<1s)
- En **Legions → Rollouts & Revisions**, pulsa **Rollback** para volver de `v2 GREEN` a `v1 BLUE` al instante usando el slot en *Warm Standby*.
- Pulsa **Rollforward** para volver a `v2 GREEN`.
- Desde CLI:
  ```bash
  gbnt stack history demo-rollout
  gbnt stack rollback demo-rollout
  gbnt stack rollforward demo-rollout
  ```

### 3. Detectar y aplicar una actualización desde Git (`v3 ORANGE`)
- Pulsa **Check Updates**: detectará que hay un nuevo commit en `file:///var/contenedores/demo-git-origin.git`.
- Pulsa **Sync Git**: creará una nueva revisión con Blue-Green `release-dir` sin corte de servicio.
- Desde CLI:
  ```bash
  gbnt stack updates demo-rollout
  gbnt stack git-sync demo-rollout
  ```

### 4. Probar Preview URL (aprobación manual)
- Edita el stack `demo-rollout` (o sube `docker-compose.v2-preview.yml`) poniendo `gbnt.deploy.auto_promote=false`.
- Al redeployar, quedará en **`PREVIEW`** accesible en `green.demo-rollout.gbnt.local` / `blue.demo-rollout.gbnt.local` hasta que pulses **Promote Preview** o **Abort**.

### 5. Probar Control de Imágenes (Upload `.tar.gz` y Registry local)
```bash
./setup-live-demo.sh make-tar /tmp/demo-nginx-alpine.tar.gz
```
- En **Image Security & SBOM → `Upload .tar`**, sube `/tmp/demo-nginx-alpine.tar.gz`.
- En **Image Security & SBOM → `Registries`**, pulsa **`Deploy Local Registry`** para levantar `registry:2` detrás de Caddy (`registry.gbnt.local`) y luego usa **Push** / **Pull**.
