#!/usr/bin/env bash
set -euo pipefail

UNIT="${HOME}/.config/systemd/user/whatmessage.service"
BIN="${HOME}/.local/bin/whatmessage"
PURGE=0

if [[ "${1:-}" == "--purge" ]]; then
  PURGE=1
fi

systemctl --user stop whatmessage.service 2>/dev/null || true
systemctl --user disable whatmessage.service 2>/dev/null || true
rm -f "${UNIT}"
systemctl --user daemon-reload
rm -f "${BIN}"

if [[ "${PURGE}" -eq 1 ]]; then
  rm -rf "${HOME}/.local/share/whatmessage"
  rm -rf "${HOME}/.cache/whatmessage"
  rm -rf "${HOME}/.config/whatmessage"
  echo "Removed WhatsApp session, cache, config and binary."
else
  echo "Removed the service and binary. Pairing data was kept."
  echo "Use --purge to also delete the session, cache and config."
fi
