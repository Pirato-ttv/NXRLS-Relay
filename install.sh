#!/usr/bin/env bash
# NXRLS Relay – Auto-Installer für leere Ubuntu-Server (24.04, 26.04) und Debian
#
#   curl -fsSL https://raw.githubusercontent.com/Pirato-ttv/NXRLS-Relay/main/install.sh | sudo bash
#
# Installiert Git und Docker (falls sie fehlen), lädt NXRLS Relay nach
# /opt/nxrls-relay, startet es und zeigt Adresse und Passwort an.
# Ein zweiter Aufruf aktualisiert die vorhandene Installation.
#
# Optional: NXRLS_DIR (Zielordner), NXRLS_REPO, NXRLS_BRANCH
set -euo pipefail

REPO="${NXRLS_REPO:-https://github.com/Pirato-ttv/NXRLS-Relay.git}"
BRANCH="${NXRLS_BRANCH:-main}"
DIR="${NXRLS_DIR:-/opt/nxrls-relay}"
CMD="${NXRLS_CMD:-/usr/local/bin/nxrls-relay}"
OS_RELEASE="${NXRLS_OS_RELEASE:-/etc/os-release}"

step() { printf '\n\033[36m==> %s\033[0m\n' "$*"; }
yellow() { printf '\033[33m%s\033[0m\n' "$*"; }
die() { printf '\n\033[31mFehler: %s\033[0m\n' "$*" >&2; exit 1; }

# A fresh server often still runs its own updates, so wait for the apt lock.
apt_get() {
  DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a \
    apt-get -o DPkg::Lock::Timeout=300 -qq "$@"
}

check_system() {
  [ "$(id -u)" -eq 0 ] || die "Bitte als root ausführen, also mit sudo."
  [ -r "$OS_RELEASE" ] || die "Unbekanntes System. Unterstützt werden Ubuntu und Debian."
  local id version name
  # shellcheck disable=SC1090
  id=$(. "$OS_RELEASE"; echo "${ID:-}")
  # shellcheck disable=SC1090
  version=$(. "$OS_RELEASE"; echo "${VERSION_ID:-}")
  # shellcheck disable=SC1090
  name=$(. "$OS_RELEASE"; echo "${PRETTY_NAME:-$ID}")
  case "$id" in
    ubuntu | debian) ;;
    *) die "$name wird nicht unterstützt, nur Ubuntu und Debian." ;;
  esac
  echo "System: $name"
  case "$id-$version" in
    ubuntu-24.04 | ubuntu-26.04) ;;
    *) yellow "Getestet sind Ubuntu 24.04 und 26.04. Ich versuche es trotzdem." ;;
  esac
}

have_compose() { command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; }

install_packages() {
  if ! command -v git >/dev/null 2>&1 || ! command -v curl >/dev/null 2>&1; then
    step "Git und curl installieren"
    apt_get update
    apt_get install -y ca-certificates curl git >/dev/null
  fi
  if ! have_compose; then
    step "Docker installieren (dauert ein bis zwei Minuten)"
    if command -v docker >/dev/null 2>&1; then
      # Docker is there but Compose is missing: do not replace the existing Docker
      apt_get update
      apt_get install -y docker-compose-v2 >/dev/null 2>&1 \
        || apt_get install -y docker-compose-plugin >/dev/null 2>&1 \
        || die "Docker ist da, aber Docker Compose fehlt und ließ sich nicht installieren."
    else
      local script
      script=$(mktemp)
      curl -fsSL https://get.docker.com -o "$script" || die "get.docker.com ist nicht erreichbar."
      sh "$script" || die "Docker ließ sich nicht installieren."
      rm -f "$script"
    fi
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now docker >/dev/null 2>&1 || true
  fi
  docker info >/dev/null 2>&1 || die "Docker läuft nicht. Prüfe: systemctl status docker"
}

# An installation made by hand (e.g. ~/NXRLS-Relay) is updated where it is.
find_existing() {
  local d
  d=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project.working_dir" }}' nxrls-relay 2>/dev/null || true)
  if [ -n "$d" ] && [ -f "$d/relay.sh" ]; then DIR="$d"; fi
}

port_of() { # value from an existing .env or default
  local v
  v=$(grep -E "^$1=" "$DIR/.env" 2>/dev/null | tail -1 | cut -d= -f2- | tr -d '"' || true)
  echo "${v:-$2}"
}

check_ports() {
  # our own running container holds the ports, that is fine
  [ -z "$(docker ps -q -f name='^nxrls-relay$')" ] || return 0
  command -v ss >/dev/null 2>&1 || return 0
  local busy="" p
  for p in "$(port_of RELAY_HTTP_PORT 3000)" "$(port_of RELAY_STATS_PORT 8080)"; do
    [ -z "$(ss -Hltn "sport = :$p")" ] || busy="$busy $p/tcp"
  done
  for p in "$(port_of RELAY_SRTLA_PORT 5000)" "$(port_of RELAY_SRT_PUBLISH_PORT 4001)" "$(port_of RELAY_SRT_PLAY_PORT 4000)"; do
    [ -z "$(ss -Hlun "sport = :$p")" ] || busy="$busy $p/udp"
  done
  [ -z "$busy" ] || die "Diese Ports sind schon belegt:$busy
Läuft noch ein anderer Relay (z. B. OpenIRL)? Mit 'docker ps' nachsehen, dort stoppen und den Installer neu starten."
}

fetch() {
  if [ -d "$DIR/.git" ]; then
    step "Vorhandene Installation in $DIR aktualisieren"
    git -c safe.directory="$DIR" -C "$DIR" pull -q --ff-only \
      || die "Aktualisieren ging nicht. Wurden Dateien in $DIR von Hand geändert?"
  elif [ -e "$DIR" ] && [ -n "$(ls -A "$DIR")" ]; then
    die "$DIR gibt es schon, ist aber keine NXRLS-Relay-Installation."
  else
    step "NXRLS Relay nach $DIR laden"
    git clone -q --branch "$BRANCH" "$REPO" "$DIR"
  fi
}

# "nxrls-relay update" from any directory instead of "cd … && ./relay.sh update"
install_command() {
  if [ -e "$CMD" ] && ! grep -q '^# nxrls-relay wrapper' "$CMD" 2>/dev/null; then
    yellow "$CMD gibt es schon und bleibt unverändert."
    return 0
  fi
  printf '#!/bin/sh\n# nxrls-relay wrapper\nexec "%s/relay.sh" "$@"\n' "$DIR" >"$CMD"
  chmod 755 "$CMD"
}

main() {
  echo "NXRLS Relay – Installation"
  check_system
  install_packages
  find_existing
  check_ports
  fetch
  install_command
  step "NXRLS Relay bauen und starten (beim ersten Mal ein paar Minuten)"
  RELAY_ASSUME_YES=1 bash "$DIR/relay.sh" install
  echo
  echo "Später von überall:  sudo nxrls-relay update | password | logs | status"
  echo "Bei einem Hoster mit eigener Firewall die Ports oben auch dort freigeben."
}

# Called at the very end so that a download that breaks off runs nothing.
# stdin is this script when piped into bash, so commands must not read from it.
main "$@" </dev/null
