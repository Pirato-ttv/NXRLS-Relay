#!/usr/bin/env bash
# NXRLS Relay – Verwaltungsskript für Ubuntu/Debian
#   ./relay.sh install    einrichten und starten
#   ./relay.sh update     neueste Version holen und neu starten
#   ./relay.sh password   Admin-Passwort anzeigen
#   ./relay.sh logs       Live-Log anzeigen
#   ./relay.sh restart | stop | status
set -euo pipefail
cd "$(dirname "$0")"

green() { printf '\033[32m%s\033[0m\n' "$*"; }
yellow() { printf '\033[33m%s\033[0m\n' "$*"; }
die() { printf '\033[31m%s\033[0m\n' "$*" >&2; exit 1; }

SUDO=""
[ "$(id -u)" -ne 0 ] && SUDO="sudo"

ask() { # yes/no question, default yes; the auto installer answers with yes
  [ "${RELAY_ASSUME_YES:-}" = 1 ] && return 0
  local a
  read -r -p "$1 [J/n] " a
  case "${a:-j}" in [JjYy]*) return 0 ;; *) return 1 ;; esac
}

compose() { $SUDO docker compose "$@"; }

envval() { # value from .env or default
  local v
  v=$(grep -E "^$1=" .env 2>/dev/null | tail -1 | cut -d= -f2- | tr -d '"' || true)
  echo "${v:-$2}"
}

need_docker() {
  if command -v docker >/dev/null 2>&1 && $SUDO docker compose version >/dev/null 2>&1; then
    return
  fi
  yellow "Docker (mit Compose) ist nicht installiert."
  ask "Jetzt über get.docker.com installieren?" || die "Ohne Docker geht es nicht. Abbruch."
  curl -fsSL https://get.docker.com | $SUDO sh
}

show_access() {
  local ip port
  ip=$(hostname -I 2>/dev/null | awk '{print $1}')
  port=$(envval RELAY_HTTP_PORT 3000)
  echo
  green "NXRLS Relay läuft."
  echo "  Weboberfläche:  http://${ip:-<server-ip>}:${port}"
  if [ -z "$(envval RELAY_ADMIN_PASSWORD '')" ]; then
    echo "  Passwort:       $(password_value)"
  else
    echo "  Passwort:       (wie in .env gesetzt)"
  fi
  echo
  echo "  Freizugebende Ports:"
  echo "    $(envval RELAY_SRTLA_PORT 5000)/udp  SRTla (Moblin, BELABOX)"
  echo "    $(envval RELAY_SRT_PUBLISH_PORT 4001)/udp  SRT senden"
  echo "    $(envval RELAY_SRT_PLAY_PORT 4000)/udp  SRT abspielen (OBS)"
  echo "    ${port}/tcp  Weboberfläche"
  echo "    $(envval RELAY_STATS_PORT 8080)/tcp  NOALBS-Statistik"
}

password_value() {
  local i
  for i in $(seq 1 20); do
    if compose exec -T relay cat /data/admin-password.txt 2>/dev/null; then return; fi
    sleep 1
  done
  echo "(noch nicht verfügbar – ./relay.sh password)"
}

open_firewall() {
  command -v ufw >/dev/null 2>&1 || return 0
  $SUDO ufw status 2>/dev/null | grep -q "Status: active" || return 0
  ask "Die Firewall (ufw) ist aktiv. Ports jetzt freigeben?" || return 0
  $SUDO ufw allow "$(envval RELAY_SRTLA_PORT 5000)/udp"
  $SUDO ufw allow "$(envval RELAY_SRT_PUBLISH_PORT 4001)/udp"
  $SUDO ufw allow "$(envval RELAY_SRT_PLAY_PORT 4000)/udp"
  $SUDO ufw allow "$(envval RELAY_HTTP_PORT 3000)/tcp"
  $SUDO ufw allow "$(envval RELAY_STATS_PORT 8080)/tcp"
}

case "${1:-}" in
  install)
    need_docker
    [ -f .env ] || cp .env.example .env
    compose up -d --build
    open_firewall
    show_access
    ;;
  update)
    if [ -d .git ]; then git pull --ff-only; fi
    compose up -d --build
    green "Aktualisiert."
    ;;
  password) password_value ;;
  logs) compose logs -f --tail=100 ;;
  restart) compose restart && green "Neu gestartet." ;;
  stop) compose down && green "Gestoppt." ;;
  status) compose ps; show_access ;;
  *)
    sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
    ;;
esac
