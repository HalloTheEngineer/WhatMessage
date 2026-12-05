#!/usr/bin/env bash
set -euo pipefail

UNIT="${HOME}/.config/systemd/user/whatmessage.service"
BIN="${HOME}/.local/bin/whatmessage"
DESKTOP="${HOME}/.local/share/applications/whatmessage.desktop"
ICON="${HOME}/.local/share/icons/hicolor/256x256/apps/whatmessage.png"
PURGE=0

if [[ "${1:-}" == "--purge" ]]; then
  PURGE=1
fi

systemctl --user stop whatmessage.service 2>/dev/null || true
systemctl --user disable whatmessage.service 2>/dev/null || true
rm -f "${UNIT}" "${DESKTOP}" "${ICON}"
systemctl --user daemon-reload
rm -f "${BIN}"
update-desktop-database "${HOME}/.local/share/applications" 2>/dev/null || true
if command -v kbuildsycoca6 >/dev/null 2>&1; then
  kbuildsycoca6 --noincremental >/dev/null 2>&1 || true
fi

if [[ "${PURGE}" -eq 1 ]]; then
  rm -rf "${HOME}/.local/share/whatmessage"
  rm -rf "${HOME}/.cache/whatmessage"
  rm -rf "${HOME}/.config/whatmessage"
  echo "Removed WhatsApp session, cache, config and binary."
else
  echo "Removed the service and binary. Pairing data was kept."
  echo "Use --purge to also delete the session, cache and config."
fi
