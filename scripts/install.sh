#!/usr/bin/env bash
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${HOME}/.local/bin"
BIN="${BIN_DIR}/whatmessage"
UNIT_DIR="${HOME}/.config/systemd/user"
CONFIG_DIR="${HOME}/.config/whatmessage"
CONFIG="${CONFIG_DIR}/config.json"
APPLICATIONS_DIR="${HOME}/.local/share/applications"
ICON_DIR="${HOME}/.local/share/icons/hicolor/256x256/apps"

if ! command -v go >/dev/null 2>&1; then
  echo "error: Go is required (1.26 or newer)." >&2
  exit 1
fi

if ! command -v gcc >/dev/null 2>&1; then
  echo "error: gcc is required to build the SQLite driver." >&2
  echo "Install a C toolchain (e.g. base-devel on Arch) and retry." >&2
  exit 1
fi

VERSION="$(git -C "${REPO}" describe --tags --always --dirty 2>/dev/null || date +%Y%m%d)"
echo "Building WhatMessage (${VERSION})..."
mkdir -p "${BIN_DIR}"
(
  cd "${REPO}"
  CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "${BIN}" ./cmd/whatmessage
)
chmod 755 "${BIN}"

# Optional native UI: built only when Qt 6 development files are available.
UI_BIN="${BIN_DIR}/whatmessage-ui"
BUILD_UI=0
if command -v pkg-config >/dev/null 2>&1 && pkg-config --exists Qt6Widgets 2>/dev/null; then
  BUILD_UI=1
fi
if [[ "${BUILD_UI}" == "1" ]]; then
  echo "Building whatmessage-ui (Qt 6)..."
  (
    cd "${REPO}"
    CGO_ENABLED=1 go build -tags ui -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "${UI_BIN}" ./cmd/whatmessage-ui
  )
  chmod 755 "${UI_BIN}"
else
  echo "Qt 6 development files not found; skipping whatmessage-ui."
  echo "Notifications will keep using the web fallback for click-to-open."
fi

mkdir -p "${UNIT_DIR}" "${CONFIG_DIR}"
if [[ ! -f "${CONFIG}" ]]; then
  install -m 600 "${REPO}/config.example.json" "${CONFIG}"
  echo "Created ${CONFIG}"
fi
install -m 644 "${REPO}/systemd/whatmessage.service" "${UNIT_DIR}/whatmessage.service"
mkdir -p "${APPLICATIONS_DIR}" "${ICON_DIR}"
install -m 644 "${REPO}/assets/whatmessage.desktop" "${APPLICATIONS_DIR}/whatmessage.desktop"
if [[ "${BUILD_UI}" == "1" ]]; then
  install -m 644 "${REPO}/assets/whatmessage-ui.desktop" "${APPLICATIONS_DIR}/whatmessage-ui.desktop"
fi
install -m 644 "${REPO}/internal/assets/whatsapp.png" "${ICON_DIR}/whatmessage.png"
update-desktop-database "${APPLICATIONS_DIR}" 2>/dev/null || true
if command -v kbuildsycoca6 >/dev/null 2>&1; then
  kbuildsycoca6 --noincremental >/dev/null 2>&1 || true
fi

# Make session variables available to the systemd user manager so that
# click-to-open can launch a browser.
systemctl --user import-environment DISPLAY WAYLAND_DISPLAY XDG_CURRENT_DESKTOP XDG_SESSION_TYPE 2>/dev/null || true
systemctl --user daemon-reload
systemctl --user enable whatmessage.service
systemctl --user restart whatmessage.service

cat <<EOF

WhatMessage is installed and running.

Show the WhatsApp pairing QR code (the -o cat keeps it scannable):
  journalctl --user -u whatmessage -o cat -f

Check the service:
  systemctl --user status whatmessage

Config:
  ${CONFIG}

Native UI (optional, stores messages locally in messages.db):
  Set "ui.enabled": true in ${CONFIG}, then restart the service.
  Launch with: whatmessage-ui

To pair with a phone number instead of a QR code, set "pairingPhone" in the
config to your international number (e.g. "491701234567"), then run:
  systemctl --user restart whatmessage

EOF
