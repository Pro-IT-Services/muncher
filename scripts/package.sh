#!/usr/bin/env bash
# package.sh: release downloads that hold Muncher and the FFmpeg it uses.
#
#   scripts/package.sh                 every platform in packaging/ffmpeg/ffmpeg.lock
#   scripts/package.sh linux-amd64     only some
#
# Needs the binaries from "make cross" in bin/. Each download is
# dist/muncher-<platform>.tar.xz (a .zip for Windows) holding
#
#   muncher-<platform>/muncher[.exe]
#   muncher-<platform>/ffmpeg/ffmpeg[.exe], ffprobe[.exe], COPYING.GPLv3, NOTICE.txt
#
# jellyfin-ffmpeg's archives are downloaded once into $FFMPEG_CACHE and every
# file is checked against the SHA-256 pinned in the lock file; a mismatch
# stops the build.
set -euo pipefail
cd "$(dirname "$0")/.."

LOCK=packaging/ffmpeg/ffmpeg.lock
VERSION=$(awk '$1 == "version" { print $2 }' "$LOCK")
CACHE=${FFMPEG_CACHE:-$HOME/.cache/muncher-ffmpeg}
OUT=dist
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT" "$CACHE"

wanted() { [ $# -eq 0 ] && return 0; local p; for p in "${@:2}"; do [ "$p" = "$1" ] && return 0; done; return 1; }

made=0
while read -r plat file sum; do
  case "$plat" in "" | \#* | version) continue ;; esac
  if [ $# -gt 0 ] && ! wanted "$plat" "$@"; then continue; fi

  exe=""
  [[ $plat == windows-* ]] && exe=".exe"
  bin="bin/muncher-$plat$exe"
  [ -f "$bin" ] || { echo "missing $bin: run make cross first" >&2; exit 1; }

  # jellyfin-ffmpeg's archive, checked against the pinned checksum.
  archive="$CACHE/$file"
  if ! echo "$sum  $archive" | sha256sum --check --status 2>/dev/null; then
    echo "downloading $file"
    curl --fail --silent --show-error --location --retry 3 --proto '=https' --tlsv1.2 -o "$archive.part" \
      "https://github.com/jellyfin/jellyfin-ffmpeg/releases/download/v$VERSION/$file"
    if ! echo "$sum  $archive.part" | sha256sum --check --status; then
      rm -f "$archive.part"
      echo "checksum mismatch for $file: refusing it" >&2
      exit 1
    fi
    mv "$archive.part" "$archive"
  fi

  name="muncher-$plat"
  stage="$WORK/$name"
  unpacked="$WORK/unpacked-$plat"
  mkdir -p "$stage/ffmpeg" "$unpacked"
  case "$file" in
    *.zip) python3 -m zipfile -e "$archive" "$unpacked" ;;
    *) tar -xJf "$archive" -C "$unpacked" ;;
  esac
  for tool in ffmpeg ffprobe; do
    src=$(find "$unpacked" -type f -name "$tool$exe" | head -n 1)
    [ -n "$src" ] || { echo "$file has no $tool$exe" >&2; exit 1; }
    install -m 0755 "$src" "$stage/ffmpeg/$tool$exe"
  done
  install -m 0755 "$bin" "$stage/muncher$exe"
  install -m 0644 packaging/ffmpeg/COPYING.GPLv3 "$stage/ffmpeg/COPYING.GPLv3"
  sed "s/@VERSION@/$VERSION/g" packaging/ffmpeg/NOTICE.txt > "$stage/ffmpeg/NOTICE.txt"
  chmod 0644 "$stage/ffmpeg/NOTICE.txt"

  if [ -n "$exe" ]; then
    rm -f "$OUT/$name.zip"
    (cd "$WORK" && python3 -m zipfile -c "$OLDPWD/$OUT/$name.zip" "$name")
    out="$OUT/$name.zip"
  else
    XZ_OPT="-6 -T0" tar -C "$WORK" -cJf "$OUT/$name.tar.xz" "$name"
    out="$OUT/$name.tar.xz"
  fi
  rm -rf "$stage" "$unpacked"
  echo "packaged $out ($(du -h "$out" | cut -f1))"
  made=$((made + 1))
done < "$LOCK"

[ "$made" -gt 0 ] || { echo "no platform packaged (check the names: $*)" >&2; exit 1; }
