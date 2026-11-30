#!/bin/sh
set -e
# Only stop system service on full package removal (deb: remove/purge, rpm: $1 = 0).
if [ "${1:-}" = "remove" ] || [ "${1:-}" = "purge" ] || [ "${1:-}" = "0" ]; then
  if command -v systemctl >/dev/null 2>&1; then
    systemctl stop hs-prx.service >/dev/null 2>&1 || true
    systemctl disable hs-prx.service >/dev/null 2>&1 || true
  fi
fi
exit 0
