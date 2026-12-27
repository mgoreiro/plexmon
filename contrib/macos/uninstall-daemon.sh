#!/bin/bash
# plexmon: desinstala el daemon (LaunchAgent) de macOS.
# Copyright (C) 2026 Miguel Gonzalez Oreiro - GPL-3.0-or-later
set -euo pipefail

LABEL="es.mgoreiro.plexmon"
BIN_DIR="/usr/local/bin"
PURGE=0; DRY=0; KEEP_BIN=0
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) BIN_DIR="$2"; shift 2 ;;
    --keep-binary) KEEP_BIN=1; shift ;;
    --purge) PURGE=1; shift ;;
    --dry-run) DRY=1; shift ;;
    -h|--help)
      echo "Uso: ./uninstall-daemon.sh [--keep-binary] [--purge] [--prefix DIR] [--dry-run]"
      echo "  --purge  borra también la configuración y el HISTORIAL de tráfico"
      exit 0 ;;
    *) echo "Opción desconocida: $1" >&2; exit 2 ;;
  esac
done
say() { printf '==> %s\n' "$*"; }
run() { if [ "$DRY" = 1 ]; then printf '+ %s\n' "$*"; else "$@"; fi; }
[ "$(id -u)" -ne 0 ] || { echo "ERROR: ejecútelo sin sudo." >&2; exit 1; }

PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
say "Parando el servicio"
run launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || run launchctl unload "$PLIST" 2>/dev/null || true
[ -f "$PLIST" ] && { say "Borrando $PLIST"; run rm -f "$PLIST"; }
if [ "$KEEP_BIN" = 0 ] && [ -f "$BIN_DIR/plexmon" ]; then
  say "Borrando $BIN_DIR/plexmon"
  if [ -w "$BIN_DIR" ]; then run rm -f "$BIN_DIR/plexmon"; else run sudo rm -f "$BIN_DIR/plexmon"; fi
fi
run rm -f "$HOME/Library/Logs/plexmon.log"
if [ "$PURGE" = 1 ]; then
  say "Borrando configuración e historial"
  run rm -rf "$HOME/Library/Application Support/plexmon"
else
  echo "Se conservan la configuración y el historial en ~/Library/Application Support/plexmon (use --purge para borrarlos)."
fi
say "Hecho."
