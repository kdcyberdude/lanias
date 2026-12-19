#!/usr/bin/env bash
set -euo pipefail

BINARY_PATH="/usr/local/bin/lanias"
PURGE=0

for arg in "$@"; do
  if [ "${arg}" = "--purge" ]; then
    PURGE=1
  fi
done

info() { printf "\033[1;34m[lanias]\033[0m %s\n" "$*"; }
ok()   { printf "\033[1;32m[lanias]\033[0m %s\n" "$*"; }

SUDO=""
if [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  fi
fi

if [ -x "${BINARY_PATH}" ]; then
  info "Stopping and removing lanias system daemon..."
  ${SUDO} "${BINARY_PATH}" service uninstall || true
else
  # Fallback cleanup if binary was already removed
  if [ "$(uname -s)" = "Darwin" ]; then
    ${SUDO} launchctl bootout system /Library/LaunchDaemons/com.lanias.daemon.plist 2>/dev/null || true
    ${SUDO} rm -f /Library/LaunchDaemons/com.lanias.daemon.plist
  elif [ "$(uname -s)" = "Linux" ]; then
    ${SUDO} systemctl disable --now lanias.service 2>/dev/null || true
    ${SUDO} rm -f /etc/systemd/system/lanias.service
    ${SUDO} systemctl daemon-reload 2>/dev/null || true
  fi
fi

if [ -f "${BINARY_PATH}" ]; then
  ${SUDO} rm -f "${BINARY_PATH}"
  ok "Removed ${BINARY_PATH}"
fi

if [ "${PURGE}" -eq 1 ]; then
  ${SUDO} rm -rf /etc/lanias /var/log/lanias.log
  ok "Removed configuration and logs."
fi

ok "lanias has been uninstalled."
