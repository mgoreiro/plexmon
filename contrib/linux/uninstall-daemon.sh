#!/bin/bash
# plexmon: desinstala el servicio systemd.
# Copyright (C) 2026 Miguel Gonzalez Oreiro - GPL-3.0-or-later
set -euo pipefail

BIN_DIR="/usr/local/bin"
PURGE=0; DRY=0; KEEP_BIN=0
ORIG_ARGS=("$@")
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) BIN_DIR="$2"; shift 2 ;;
    --keep-binary) KEEP_BIN=1; shift ;;
    --purge) PURGE=1; shift ;;
    --dry-run) DRY=1; shift ;;
    -h|--help)
      echo "Uso: ./uninstall-daemon.sh [--keep-binary] [--purge] [--prefix DIR] [--dry-run]"
      echo "  --purge  borra también la configuración, el HISTORIAL de tráfico y el usuario 'plexmon'"
      exit 0 ;;
    *) echo "Opción desconocida: $1" >&2; exit 2 ;;
  esac
done
say() { printf '==> %s\n' "$*"; }
run() { if [ "$DRY" = 1 ]; then printf '+ %s\n' "$*"; else "$@"; fi; }
if [ "$(id -u)" -ne 0 ] && [ "$DRY" = 0 ]; then
  command -v sudo >/dev/null 2>&1 || { echo "ERROR: ejecute como root." >&2; exit 1; }
  exec sudo -E bash "$0" "${ORIG_ARGS[@]+"${ORIG_ARGS[@]}"}"
fi

say "Parando y deshabilitando el servicio"
run systemctl disable --now plexmon.service 2>/dev/null || true
run rm -f /etc/systemd/system/plexmon.service
run systemctl daemon-reload
if [ "$KEEP_BIN" = 0 ]; then say "Borrando $BIN_DIR/plexmon"; run rm -f "$BIN_DIR/plexmon"; fi
if [ "$PURGE" = 1 ]; then
  say "Borrando configuración, historial y usuario de servicio"
  run rm -rf /etc/plexmon /var/lib/plexmon
  id plexmon >/dev/null 2>&1 && run userdel plexmon || true
else
  echo "Se conservan /etc/plexmon y /var/lib/plexmon (use --purge para borrarlos)."
fi
say "Hecho."
