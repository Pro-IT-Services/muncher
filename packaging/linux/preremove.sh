#!/bin/sh
# Before the package is removed (not on upgrade): stop the service.
# deb passes "remove" or "upgrade"; rpm passes 0 (remove) or 1 (upgrade).
set -e
case "$1" in
  remove | 0)
    if [ -d /run/systemd/system ]; then
      systemctl disable --now muncher.service || true
    fi
    ;;
esac
