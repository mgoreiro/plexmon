#!/bin/bash
# plexmon: instala el daemon (historial de tráfico) como LaunchAgent de macOS.
# Se ejecuta como tu usuario; solo pide sudo para copiar el binario a /usr/local/bin.
# Copyright (C) 2026 Miguel Gonzalez Oreiro - GPL-3.0-or-later
set -euo pipefail

LABEL="es.mgoreiro.plexmon"
BIN_DIR="/usr/local/bin"
YES=0; DRY=0; NO_START=0
PLEX_URL="${PLEX_URL:-}"
NAVI_URL="${NAVIDROME_URL:-}"; NAVI_USER="${NAVIDROME_USER:-}"; NAVI_PASS="${NAVIDROME_PASSWORD:-}"
PLEX_TOKEN="${PLEX_TOKEN:-}"

usage() {
  cat <<USAGE
Uso: ./install-daemon.sh [opciones]
  --prefix DIR         directorio del binario (por defecto /usr/local/bin)
  --plex-url URL       URL de Plex (por defecto http://127.0.0.1:32400)
  --navidrome-url URL  activa la monitorización de Navidrome
  --navidrome-user U   usuario de Navidrome (la contraseña, en NAVIDROME_PASSWORD)
  -y, --yes            no preguntar nada (usa las opciones y variables de entorno)
  --no-start           instalar sin arrancar el servicio
  --dry-run            mostrar lo que se haría sin modificar nada
  -h, --help           esta ayuda
Variables: PLEX_TOKEN (si no, se autodetecta), NAVIDROME_URL, NAVIDROME_USER, NAVIDROME_PASSWORD.
USAGE
}
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) BIN_DIR="$2"; shift 2 ;;
    --plex-url) PLEX_URL="$2"; shift 2 ;;
    --navidrome-url) NAVI_URL="$2"; shift 2 ;;
    --navidrome-user) NAVI_USER="$2"; shift 2 ;;
    -y|--yes) YES=1; shift ;;
    --no-start) NO_START=1; shift ;;
    --dry-run) DRY=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Opción desconocida: $1" >&2; usage >&2; exit 2 ;;
  esac
done

say()  { printf '==> %s\n' "$*"; }
warn() { printf 'AVISO: %s\n' "$*" >&2; }
die()  { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
run()  { if [ "$DRY" = 1 ]; then printf '+ %s\n' "$*"; else "$@"; fi; }
jesc() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }
xesc() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
interactive() { [ "$YES" = 0 ] && [ -t 0 ]; }

[ "$(uname -s)" = "Darwin" ] || [ -n "${PLEXMON_FORCE:-}" ] || die "este instalador es para macOS (en Linux use el de contrib/linux)."
[ "$(id -u)" -ne 0 ] || die "ejecútelo como su usuario normal, sin sudo (se instala como LaunchAgent del usuario)."

HERE="$(cd "$(dirname "$0")" && pwd)"
SRC="$HERE/plexmon"
[ -f "$SRC" ] || die "no encuentro el binario 'plexmon' junto a este script ($HERE)."
"$SRC" --version >/dev/null 2>&1 || die "el binario no se puede ejecutar en este Mac ($(uname -m)); ¿descargó el paquete darwin-arm64 / darwin-amd64 correcto?"

CONF_DIR="$HOME/Library/Application Support/plexmon"
CONF="$CONF_DIR/plexmon.json"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/plexmon.log"

# --- Configuración (nunca se sobrescribe una existente) ---
if [ -f "$CONF" ]; then
  say "Configuración existente conservada: $CONF"
else
  if interactive; then
    echo "Configuración (Intro = valor por defecto / omitir)."
    read -r -p "URL de Navidrome (vacío = no monitorizar): " v; NAVI_URL="${v:-$NAVI_URL}"
    if [ -n "$NAVI_URL" ]; then
      read -r -p "  Usuario de Navidrome: " v; NAVI_USER="${v:-$NAVI_USER}"
      if [ -z "$NAVI_PASS" ]; then read -rs -p "  Contraseña de Navidrome: " NAVI_PASS; echo; fi
    fi
  fi
  if [ -n "$NAVI_URL" ] && { [ -z "$NAVI_USER" ] || [ -z "$NAVI_PASS" ]; }; then
    warn "Navidrome sin usuario/contraseña: solo se registrarán sus conexiones TCP."
  fi
  say "Creando $CONF (permisos 600)"
  if [ "$DRY" = 0 ]; then
    mkdir -p "$CONF_DIR"
    ( umask 077
      cat > "$CONF" <<JSON
{
  "plex": { "url": "$(jesc "$PLEX_URL")", "token": "$(jesc "$PLEX_TOKEN")" },
  "navidrome": { "url": "$(jesc "$NAVI_URL")", "user": "$(jesc "$NAVI_USER")", "password": "$(jesc "$NAVI_PASS")" },
  "data_dir": "",
  "retention_days": 365,
  "interval_s": 2
}
JSON
    )
    chmod 600 "$CONF"
  fi
fi
if [ -z "$PLEX_TOKEN" ] && ! grep -q '"token": *"[^"]' "$CONF" 2>/dev/null; then
  defaults read com.plexapp.plexmediaserver PlexOnlineToken >/dev/null 2>&1 \
    || warn "no se detecta el token de Plex en este Mac; ponga plex.token en $CONF (o PLEX_TOKEN al instalar)."
fi

# --- Binario ---
say "Instalando el binario en $BIN_DIR/plexmon"
# ¿Basta con permisos de usuario? Se comprueba el primer directorio existente de la ruta.
probe="$BIN_DIR"; while [ ! -d "$probe" ] && [ "$probe" != "/" ]; do probe="$(dirname "$probe")"; done
if [ -w "$probe" ]; then SUDO=""; else SUDO="sudo"; fi
run $SUDO mkdir -p "$BIN_DIR"
run $SUDO install -m 755 "$SRC" "$BIN_DIR/plexmon"
run $SUDO xattr -d com.apple.quarantine "$BIN_DIR/plexmon" 2>/dev/null || true

# --- LaunchAgent ---
say "Creando $PLIST"
if [ "$DRY" = 0 ]; then
  mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
  cat > "$PLIST" <<PLISTEOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xesc "$BIN_DIR")/plexmon</string>
    <string>daemon</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardErrorPath</key><string>$(xesc "$LOG")</string>
  <key>StandardOutPath</key><string>$(xesc "$LOG")</string>
</dict>
</plist>
PLISTEOF
  plutil -lint "$PLIST" >/dev/null 2>&1 || warn "plutil no valida el plist; revise $PLIST"
fi

# --- Arranque ---
if [ "$NO_START" = 1 ]; then
  say "Instalado sin arrancar (--no-start). Para arrancarlo: launchctl bootstrap gui/$(id -u) \"$PLIST\""
  exit 0
fi
say "Arrancando el servicio"
run launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
if ! run launchctl bootstrap "gui/$(id -u)" "$PLIST" 2>/dev/null; then
  run launchctl load -w "$PLIST"
fi
if [ "$DRY" = 0 ]; then
  sleep 4
  echo "--- launchctl ---"; launchctl list | grep "$LABEL" || warn "el servicio no aparece en launchctl"
  echo "--- $LOG ---"; tail -n 8 "$LOG" 2>/dev/null || true
fi
cat <<DONE

Listo. El daemon arranca con su sesión y se reinicia solo si falla.
  Registro:   $LOG
  Historial:  ~/Library/Application Support/plexmon/data  (la TUI lo lee sola: ventanas de 6 h a 30 d)
  Quitarlo:   ./uninstall-daemon.sh
DONE
