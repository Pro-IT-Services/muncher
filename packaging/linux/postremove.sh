#!/bin/sh
# After the package is removed. Muncher's data in /var/lib/muncher (database,
# settings, watch history) is kept; delete it by hand if it is not wanted.
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
fi
case "$1" in
  remove | purge | 0)
    echo "Muncher's data is kept in /var/lib/muncher."
    ;;
esac
