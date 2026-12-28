#!/usr/bin/env bash
set -euo pipefail

# Installs tgbalancer on Linux with a systemd service.
# Usage: sudo ./install-linux.sh [path-to-tgbalancer-binary]

if [[ "${EUID}" -ne 0 ]]; then
  echo "Please run as root (e.g. sudo ./install-linux.sh)" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_SRC="${1:-}"

if [[ -z "${BIN_SRC}" ]]; then
  if [[ -f "${SCRIPT_DIR}/tgbalancer" ]]; then
    BIN_SRC="${SCRIPT_DIR}/tgbalancer"
  elif [[ -f "${SCRIPT_DIR}/../tgbalancer" ]]; then
    BIN_SRC="${SCRIPT_DIR}/../tgbalancer"
  else
    echo "Binary not found. Pass path: sudo $0 /path/to/tgbalancer" >&2
    exit 1
  fi
fi

install -Dm755 "${BIN_SRC}" /usr/local/bin/tgbalancer
install -dm755 /etc/tgbalancer

if [[ ! -f /etc/tgbalancer/config.json ]]; then
  if [[ -f "${SCRIPT_DIR}/config.example.json" ]]; then
    install -Dm600 "${SCRIPT_DIR}/config.example.json" /etc/tgbalancer/config.json
  elif [[ -f "${SCRIPT_DIR}/../config.example.json" ]]; then
    install -Dm600 "${SCRIPT_DIR}/../config.example.json" /etc/tgbalancer/config.json
  fi
fi

if [[ ! -f /etc/tgbalancer/proxies.txt ]]; then
  touch /etc/tgbalancer/proxies.txt
  chmod 600 /etc/tgbalancer/proxies.txt
fi

SERVICE_SRC="${SCRIPT_DIR}/tgbalancer.service"
if [[ -f "${SERVICE_SRC}" ]]; then
  install -Dm644 "${SERVICE_SRC}" /etc/systemd/system/tgbalancer.service
  systemctl daemon-reload
  systemctl enable --now tgbalancer
  echo "Installed and started systemd service: tgbalancer"
  echo "  SOCKS5:    127.0.0.1:1080"
  echo "  Dashboard: http://127.0.0.1:9090"
  echo "  Logs:      journalctl -u tgbalancer -f"
else
  echo "Installed binary to /usr/local/bin/tgbalancer"
fi
