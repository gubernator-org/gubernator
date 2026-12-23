#!/usr/bin/env bash
# ==============================================================================
# Gubernator v5.3.1 — Demo Lab Helper (Blue-Green, Rollback, Git Volumes & Tar)
# ==============================================================================
set -euo pipefail

ORIGIN="/var/contenedores/demo-git-origin.git"
WORK="/tmp/demo-git-work"

write_page() {
  local VER="$1"
  local TITLE="$2"
  local BG="$3"
  local MSG="$4"
  cat > "$WORK/index.html" << HTML
<!doctype html>
<html lang="es">
<head>
  <meta charset="utf-8" />
  <title>Gubernator Demo Rollout - $VER</title>
  <style>
    body { margin:0; font-family: system-ui, sans-serif; background:$BG; color:#fff; display:flex; align-items:center; justify-content:center; min-height:100vh; }
    .card { background:rgba(0,0,0,0.32); padding:2.5rem 3.5rem; border-radius:16px; text-align:center; backdrop-filter:blur(8px); }
    .ver { font-size:3rem; font-weight:800; letter-spacing:1px; }
    .msg { font-size:1.1rem; opacity:0.9; margin-top:0.5rem; }
    .meta { font-size:0.85rem; opacity:0.75; margin-top:1.5rem; font-family:monospace; }
  </style>
</head>
<body>
  <div class="card">
    <div class="ver">$VER</div>
    <div><strong>$TITLE</strong></div>
    <div class="msg">$MSG</div>
    <div class="meta">Zero-Downtime Caddy Blue-Green + Git release-dir</div>
  </div>
</body>
</html>
HTML
}

commit_version() {
  local VER="$1"
  local TITLE="$2"
  local BG="$3"
  local MSG="$4"
  rm -rf "$WORK"
  git clone "$ORIGIN" "$WORK"
  cd "$WORK"
  git config user.name "Gubernator Lab"
  git config user.email "lab@gbnt.local"
  write_page "$VER" "$TITLE" "$BG" "$MSG"
  git add index.html
  git commit -m "$VER: $TITLE"
  git push origin main
  cd /
  rm -rf "$WORK"
}

CMD="${1:-init}"
case "$CMD" in
  init)
    sudo mkdir -p /var/contenedores/demo-rollout/www
    sudo chmod -R 777 /var/contenedores/demo-rollout
    if [ ! -d "$ORIGIN" ]; then
      sudo mkdir -p "$ORIGIN"
      sudo chown -R "$(id -u):$(id -g)" "$ORIGIN"
      git init --bare -b main "$ORIGIN"
    fi
    rm -rf "$WORK"
    mkdir -p "$WORK"
    cd "$WORK"
    git init -b main
    git config user.name "Gubernator Lab"
    git config user.email "lab@gbnt.local"
    write_page "v1" "Demo Rollout v1 - BLUE" "linear-gradient(135deg,#1d4ed8,#0f172a)" "Version inicial desplegada con Blue-Green y volumen Git inmutable."
    git add index.html
    git commit -m "v1: Demo Rollout v1 BLUE"
    git remote add origin "$ORIGIN"
    git push -u origin main --force
    cd /
    rm -rf "$WORK"
    sudo chmod -R a+rX "$ORIGIN"
    sudo git config --global --add safe.directory "$ORIGIN" || true
    echo "✅ Repo Git inicializado en $ORIGIN (commit v1 BLUE)"
    ;;
  commit-v2)
    commit_version "v2" "Demo Rollout v2 - GREEN" "linear-gradient(135deg,#047857,#0f172a)" "Actualizacion desplegada sin corte (Zero-Downtime). v1 queda en Warm Standby!"
    sudo chmod -R a+rX "$ORIGIN"
    echo "✅ Commit v2 GREEN subido a $ORIGIN"
    ;;
  commit-v3)
    commit_version "v3" "Demo Rollout v3 - ORANGE" "linear-gradient(135deg,#c2410c,#0f172a)" "Nueva version esperando en Git. Usa Check Updates y Sync Git en la UI!"
    sudo chmod -R a+rX "$ORIGIN"
    echo "✅ Commit v3 ORANGE subido a $ORIGIN"
    ;;
  make-tar)
    OUT="${2:-/tmp/demo-nginx-alpine.tar.gz}"
    docker pull nginx:alpine >/dev/null
    docker save nginx:alpine | gzip > "$OUT"
    ls -lh "$OUT"
    echo "✅ Archivo listo para probar Upload .tar en Image Security -> Upload .tar"
    ;;
  *)
    echo "Uso: $0 [init|commit-v2|commit-v3|make-tar]"
    exit 1
    ;;
esac
