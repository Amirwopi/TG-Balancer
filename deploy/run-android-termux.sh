#!/usr/bin/env sh
set -eu

# Helper launcher for Android (Termux / Root Shell / ADB)
# Usage: sh run-android-termux.sh [extra tgbalancer flags...]

DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
BIN="${DIR}/tgbalancer"

if [ ! -f "${BIN}" ]; then
  if [ -f "${DIR}/tgbalancer-android-arm64" ]; then
    BIN="${DIR}/tgbalancer-android-arm64"
  elif [ -f "${DIR}/tgbalancer-android-armv7" ]; then
    BIN="${DIR}/tgbalancer-android-armv7"
  else
    echo "tgbalancer binary not found in ${DIR}" >&2
    exit 1
  fi
fi

chmod +x "${BIN}"

# Acquire Termux wake-lock if available so Android does not sleep the balancer.
if command -v termux-wake-lock >/dev/null 2>&1; then
  termux-wake-lock || true
  trap 'termux-wake-unlock >/dev/null 2>&1 || true' INT TERM EXIT
fi

echo "==============================================="
echo " TG-Balancer Android Launcher"
echo " SOCKS5 Proxy : 127.0.0.1:1080"
echo " Web Dashboard: http://127.0.0.1:9090"
echo " Telegram Link: tg://socks?server=127.0.0.1&port=1080"
echo "==============================================="

exec "${BIN}" -config "${DIR}/config.json" -proxies "${DIR}/proxies.txt" "$@"
