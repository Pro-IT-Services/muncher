#!/bin/sh
# After installing or upgrading the package: the muncher user, its data
# directory and the service. deb passes "configure" [old version]; rpm passes
# 1 (install) or 2 (upgrade).
set -e

if ! getent passwd muncher >/dev/null; then
  useradd --system --user-group --home-dir /var/lib/muncher --no-create-home \
    --shell /usr/sbin/nologin --comment "Muncher media server" muncher
fi
# Hardware video encoding (VA-API, Quick Sync, NVENC) needs the GPU's device nodes.
for g in video render; do
  if getent group "$g" >/dev/null; then usermod --append --groups "$g" muncher; fi
done

mkdir -p /var/lib/muncher
chown muncher:muncher /var/lib/muncher
chmod 0750 /var/lib/muncher

upgrade=0
case "$1" in
  configure) [ -n "$2" ] && upgrade=1 ;;
  2) upgrade=1 ;;
esac

if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
  if [ "$upgrade" = 1 ]; then
    systemctl try-restart muncher.service || true
  else
    systemctl enable --now muncher.service || true
    echo "Muncher is running. Open http://$(hostname):8585 to set it up."
  fi
fi
