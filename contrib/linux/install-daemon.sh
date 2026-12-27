#!/bin/bash
# plexmon: instala el daemon (historial de tráfico) como servicio systemd.
# Necesita root (se re-ejecuta con sudo si hace falta).
# Copyright (C) 2026 Miguel Gonzalez Oreiro - GPL-3.0-or-later
set -euo pipefail

SVC_USER="plexmon"
BIN_DIR="/usr/local/bin"
CONF_DIR="/etc/plexmon"
DATA_DIR="/var/lib/plexmon"
UNIT="/etc/systemd/system/plexmon.service"
YES=0; DRY=0; NO_START=0
PLEX_URL="${PLEX_URL:-}"; PLEX_TOKEN="${PLEX_TOKEN:-}"
NAVI_URL="${NAVIDROME_URL:-}"; NAVI_USER="${NAVIDROME_USER:-}"; NAVI_PASS="${NAVIDROME_PASSWORD:-}"
ORIG_ARGS=("$@")

usage() {
  cat <<USAGE
Uso: ./install-daemon.sh [opciones]
  --prefix DIR         directorio del binario (por defecto /usr/local/bin)
  --plex-url URL       URL de Plex (por defecto http://127.0.0.1:32400)
  --navidrome-url URL  activa la monitorización de Navidrome
  --navidrome-user U   usuario de Navidrome (la contraseña, en NAVIDROME_PASSWORD)
  -y, --yes            no preguntar nada (usa las opciones y variables de entorno)
  --no-start           instalar y habilitar sin arrancar
  --dry-run            mostrar lo que se haría sin modificar nada
  -h, --help           esta ayuda
Variables: PLEX_TOKEN (si no, se intenta leer del servidor local), NAVIDROME_URL, NAVIDROME_USER, NAVIDROME_PASSWORD.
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
interactive() { [ "$YES" = 0 ] && [ -t 0 ]; }

[ "$(uname -s)" = "Linux" ] || [ -n "${PLEXMON_FORCE:-}" ] || die "este instalador es para Linux (en macOS use el de contrib/macos)."
if [ "$(id -u)" -ne 0 ] && [ "$DRY" = 0 ]; then
  command -v sudo >/dev/null 2>&1 || die "ejecute este script como root."
  say "Se necesitan privilegios de root: re-ejecutando con sudo"
  exec sudo -E bash "$0" "${ORIG_ARGS[@]+"${ORIG_ARGS[@]}"}"
fi
if [ -z "${PLEXMON_FORCE:-}" ]; then
  command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] \
    || die "no se detecta systemd. Ejecute 'plexmon daemon' con su gestor de servicios (ver contrib/plexmon.service)."
fi

HERE="$(cd "$(dirname "$0")" && pwd)"
SRC="$HERE/plexmon"
[ -f "$SRC" ] || die "no encuentro el binario 'plexmon' junto a este script ($HERE)."
"$SRC" --version >/dev/null 2>&1 || die "el binario no se puede ejecutar en esta máquina ($(uname -m)); ¿descargó el paquete linux-amd64 / linux-arm64 correcto?"

# --- Usuario de servicio ---
if id "$SVC_USER" >/dev/null 2>&1; then
  say "Usuario de servicio '$SVC_USER' ya existe"
else
  say "Creando el usuario de sistema '$SVC_USER'"
  NOLOGIN="$(command -v nologin || echo /usr/sbin/nologin)"
  run useradd --system --no-create-home --shell "$NOLOGIN" "$SVC_USER"
fi

# --- Configuración (nunca se sobrescribe una existente) ---
detect_token() {
  local f
  for f in \
    "${PLEX_MEDIA_SERVER_APPLICATION_SUPPORT_DIR:-/nonexistent}/Plex Media Server/Preferences.xml" \
    "/var/lib/plexmediaserver/Library/Application Support/Plex Media Server/Preferences.xml" \
    "/var/snap/plexmediaserver/common/Library/Application Support/Plex Media Server/Preferences.xml"; do
    if [ -r "$f" ]; then
      sed -n 's/.*PlexOnlineToken="\([^"]*\)".*/\1/p' "$f" | head -n1
      return
    fi
  done
}
CONF="$CONF_DIR/plexmon.json"
if [ -f "$CONF" ]; then
  say "Configuración existente conservada: $CONF"
else
  if [ -z "$PLEX_TOKEN" ]; then
    T="$(detect_token || true)"
    if [ -n "$T" ]; then
      ans="s"
      if interactive; then read -r -p "Token de Plex encontrado en el servidor local. ¿Copiarlo a $CONF? [S/n] " ans; ans="${ans:-s}"; fi
      case "$ans" in [sSyY]*) PLEX_TOKEN="$T" ;; esac
    fi
  fi
  if interactive; then
    echo "Configuración (Intro = valor por defecto / omitir)."
    if [ -z "$PLEX_TOKEN" ]; then read -rs -p "Token de Plex (vacío = poner luego en $CONF): " PLEX_TOKEN; echo; fi
    read -r -p "URL de Navidrome (vacío = no monitorizar): " v; NAVI_URL="${v:-$NAVI_URL}"
    if [ -n "$NAVI_URL" ]; then
      read -r -p "  Usuario de Navidrome: " v; NAVI_USER="${v:-$NAVI_USER}"
      if [ -z "$NAVI_PASS" ]; then read -rs -p "  Contraseña de Navidrome: " NAVI_PASS; echo; fi
    fi
  fi
  [ -n "$PLEX_TOKEN" ] || warn "sin token de Plex: el daemon no podrá leer Plex hasta que lo ponga en $CONF."
  if [ -n "$NAVI_URL" ] && { [ -z "$NAVI_USER" ] || [ -z "$NAVI_PASS" ]; }; then
    warn "Navidrome sin usuario/contraseña: solo se registrarán sus conexiones TCP."
  fi
  say "Creando $CONF (root:$SVC_USER, 640)"
  if [ "$DRY" = 0 ]; then
    install -d -m 750 -o root -g "$SVC_USER" "$CONF_DIR"
    ( umask 027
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
    chown root:"$SVC_USER" "$CONF"; chmod 640 "$CONF"
  fi
fi

# --- Binario y unidad systemd ---
say "Instalando el binario en $BIN_DIR/plexmon"
run install -d -m 755 "$BIN_DIR"
run install -m 755 "$SRC" "$BIN_DIR/plexmon"

say "Creando $UNIT"
if [ "$DRY" = 0 ]; then
  cat > "$UNIT" <<UNITEOF
[Unit]
Description=Plex Monitor - historial de trafico de Plex y Navidrome
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$SVC_USER
ExecStart=$BIN_DIR/plexmon daemon
Restart=on-failure
RestartSec=10
Environment=PLEXMON_CONFIG=$CONF
Environment=PLEXMON_DATA=$DATA_DIR
# $DATA_DIR legible por cualquier usuario: la TUI lee de ahi el historial
StateDirectory=plexmon
StateDirectoryMode=0755
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
UNITEOF
  chmod 644 "$UNIT"
fi
run systemctl daemon-reload

if [ "$NO_START" = 1 ]; then
  run systemctl enable plexmon.service
  say "Instalado y habilitado sin arrancar (--no-start). Arranque con: systemctl start plexmon"
  exit 0
fi
say "Habilitando y arrancando el servicio"
run systemctl enable plexmon.service
run systemctl restart plexmon.service
if [ "$DRY" = 0 ]; then
  sleep 4
  systemctl is-active --quiet plexmon.service && say "plexmon está activo" || warn "plexmon no está activo"
  journalctl -u plexmon.service -n 8 --no-pager 2>/dev/null || true
fi
cat <<DONE

Listo. El daemon arranca con el sistema y se reinicia solo si falla.
  Registro:   journalctl -u plexmon -f
  Config:     $CONF
  Historial:  $DATA_DIR  (la TUI lo lee sola: ventanas de 6 h a 30 d)
  Quitarlo:   ./uninstall-daemon.sh
DONE
