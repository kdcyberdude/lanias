#!/usr/bin/env bash
set -euo pipefail

REPO="kdcyberdude/lanias"
INSTALL_DIR="/usr/local/bin"
BINARY_PATH="${INSTALL_DIR}/lanias"

info()  { printf "\033[1;34m[lanias]\033[0m %s\n" "$*"; }
ok()    { printf "\033[1;32m[lanias]\033[0m %s\n" "$*"; }
warn()  { printf "\033[1;33m[lanias]\033[0m %s\n" "$*"; }
error() { printf "\033[1;31m[lanias]\033[0m %s\n" "$*" >&2; exit 1; }

SUDO=""
if [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  else
    error "Root privileges or sudo are required to install lanias."
  fi
fi

UNAME_S="$(uname -s)"
UNAME_M="$(uname -m)"

case "${UNAME_S}" in
  Darwin) OS="darwin" ;;
  Linux)  OS="linux" ;;
  *)      error "Unsupported operating system: ${UNAME_S} (supported: macOS, Linux)" ;;
esac

case "${UNAME_M}" in
  x86_64|amd64)  ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *)             error "Unsupported CPU architecture: ${UNAME_M} (supported: amd64, arm64)" ;;
esac

info "Detected platform: ${OS}/${ARCH}"

install_linux_mdns_deps() {
  local need_install=0
  if ! command -v avahi-daemon >/dev/null 2>&1; then
    need_install=1
  fi
  if ! command -v avahi-publish >/dev/null 2>&1; then
    need_install=1
  fi
  if ! grep -q "mdns" /etc/nsswitch.conf 2>/dev/null; then
    need_install=1
  fi

  if [ "${need_install}" -eq 1 ]; then
    info "Installing mDNS dependencies (avahi-daemon, avahi-utils, nss-mdns)..."
    if command -v apt-get >/dev/null 2>&1; then
      ${SUDO} apt-get update -qq
      ${SUDO} DEBIAN_FRONTEND=noninteractive apt-get install -y -qq avahi-daemon avahi-utils libnss-mdns
    elif command -v dnf >/dev/null 2>&1; then
      ${SUDO} dnf install -y -q avahi avahi-tools nss-mdns
    elif command -v pacman >/dev/null 2>&1; then
      ${SUDO} pacman -Sy --noconfirm --needed avahi nss-mdns
    elif command -v apk >/dev/null 2>&1; then
      ${SUDO} apk add --no-cache avahi avahi-tools nss-mdns
    else
      warn "Unknown package manager; skipping automatic Avahi install (lanias will use its built-in Go mDNS fallback)."
    fi
  fi

  if command -v systemctl >/dev/null 2>&1 && systemctl list-unit-files 2>/dev/null | grep -q "avahi-daemon"; then
    ${SUDO} systemctl enable --now avahi-daemon >/dev/null 2>&1 || true
  elif command -v rc-service >/dev/null 2>&1; then
    ${SUDO} rc-update add avahi-daemon default >/dev/null 2>&1 || true
    ${SUDO} rc-service avahi-daemon start >/dev/null 2>&1 || true
  fi

  # Open UDP 5353 (mDNS) and TCP 80/7319 ONLY if ufw is installed and active.
  if command -v ufw >/dev/null 2>&1; then
    if ${SUDO} ufw status 2>/dev/null | grep -qi "Status: active"; then
      info "Active UFW firewall detected — allowing mDNS (5353/udp) and lanias (80/tcp, 7319/tcp)..."
      ${SUDO} ufw allow 5353/udp comment "lanias mDNS" >/dev/null || true
      ${SUDO} ufw allow 80/tcp comment "lanias HTTP proxy" >/dev/null || true
      ${SUDO} ufw allow 7319/tcp comment "lanias peer sync" >/dev/null || true
    fi
  fi
}

if [ "${OS}" = "linux" ]; then
  install_linux_mdns_deps
fi

TMP_DIR="$(mktemp -d)"
cleanup() { rm -rf "${TMP_DIR}"; }
trap cleanup EXIT

TARBALL="lanias-${OS}-${ARCH}.tar.gz"
DOWNLOAD_URL="https://github.com/${REPO}/releases/latest/download/${TARBALL}"

download_binary() {
  info "Downloading ${DOWNLOAD_URL}..."
  if curl -fsSL --retry 3 --connect-timeout 10 "${DOWNLOAD_URL}" -o "${TMP_DIR}/${TARBALL}"; then
    tar -xzf "${TMP_DIR}/${TARBALL}" -C "${TMP_DIR}"
    if [ -f "${TMP_DIR}/lanias" ]; then
      return 0
    fi
  fi
  return 1
}

build_from_source() {
  if ! command -v go >/dev/null 2>&1; then
    return 1
  fi
  warn "Release binary unavailable; building from source using Go..."
  if command -v git >/dev/null 2>&1; then
    git clone --depth 1 "https://github.com/${REPO}.git" "${TMP_DIR}/src" >/dev/null 2>&1
    (cd "${TMP_DIR}/src" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "${TMP_DIR}/lanias" ./cmd/lanias)
    return 0
  fi
  return 1
}

if ! download_binary; then
  if ! build_from_source; then
    error "Failed to download precompiled binary from ${DOWNLOAD_URL} and Go is not available for source fallback."
  fi
fi

${SUDO} mkdir -p "${INSTALL_DIR}"
${SUDO} install -m 0755 "${TMP_DIR}/lanias" "${BINARY_PATH}"
ok "Installed binary to ${BINARY_PATH}"

info "Installing and starting lanias background daemon..."
${SUDO} "${BINARY_PATH}" service install

cat <<'EOF'

  ┌──────────────────────────────────────────────────────────────┐
  │  lanias is installed and running on system boot!             │
  │                                                              │
  │  Live LAN Hub:   http://hub.local                            │
  │  List URLs:      lanias ls                                   │
  │                                                              │
  │  Start any dev server or dashboard — its .local URL will     │
  │  appear automatically within 2-3 seconds across your LAN.    │
  └──────────────────────────────────────────────────────────────┘

EOF
