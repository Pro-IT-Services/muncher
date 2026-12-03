#!/usr/bin/env bash
# package.sh: release downloads that hold Muncher and the FFmpeg it uses.
#
#   scripts/package.sh                 every platform in packaging/ffmpeg/ffmpeg.lock
#   scripts/package.sh linux-amd64     only some
#
# Needs the binaries from "make cross" in bin/. Each download is
# dist/muncher-<platform>.tar.xz (a .zip for Windows), and for Linux also
# dist/muncher-<platform>.deb and .rpm (see
# packaging/linux/nfpm.yaml; needs nfpm). The archives hold
#
#   muncher-<platform>/muncher[.exe], LICENSE.txt
#   muncher-<platform>/ffmpeg/ffmpeg[.exe], ffprobe[.exe], LICENSE.txt, NOTICE.txt
#
# Muncher's own FFmpeg builds (a release of this repository named in the lock
# file) are downloaded once into $FFMPEG_CACHE and every file is checked
# against the SHA-256 pinned in the lock file; a mismatch stops the build.
# While the repository is private, the download needs the GitHub CLI signed
# in (or GH_TOKEN, as in the release workflow).
set -euo pipefail
cd "$(dirname "$0")/.."

LOCK=packaging/ffmpeg/ffmpeg.lock
RELEASE=$(awk '$1 == "release" { print $2 }' "$LOCK")
REPO=${FFMPEG_REPO:-Pro-IT-Services/muncher}
CACHE=${FFMPEG_CACHE:-$HOME/.cache/muncher-ffmpeg}
OUT=dist
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT" "$CACHE"
# The packages' version: the release tag without its "v" (or 0.0.0-dev).
PKG_VERSION=${VERSION_OVERRIDE:-$(git describe --tags --always 2>/dev/null || true)}
PKG_VERSION=${PKG_VERSION#v}
[[ $PKG_VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+ ]] || PKG_VERSION="0.0.0-dev+${PKG_VERSION:-unknown}"
NFPM=${NFPM:-nfpm}
command -v "$NFPM" >/dev/null || { echo "nfpm is needed for the .deb and .rpm packages: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.0" >&2; exit 1; }

wanted() { [ $# -eq 0 ] && return 0; local p; for p in "${@:2}"; do [ "$p" = "$1" ] && return 0; done; return 1; }

made=0
while read -r plat file sum; do
  case "$plat" in "" | \#* | release) continue ;; esac
  if [ $# -gt 0 ] && ! wanted "$plat" "$@"; then continue; fi

  exe=""
  [[ $plat == windows-* ]] && exe=".exe"
  bin="bin/muncher-$plat$exe"
  [ -f "$bin" ] || { echo "missing $bin: run make cross first" >&2; exit 1; }

  # Muncher's FFmpeg build, checked against the pinned checksum.
  archive="$CACHE/$RELEASE-$file"
  if ! echo "$sum  $archive" | sha256sum --check --status 2>/dev/null; then
    echo "downloading $file ($RELEASE)"
    rm -f "$archive.part"
    if command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
      gh release download "$RELEASE" --repo "$REPO" --pattern "$file" --output "$archive.part"
    else
      curl --fail --silent --show-error --location --retry 3 --proto '=https' --tlsv1.2 -o "$archive.part" \
        "https://github.com/$REPO/releases/download/$RELEASE/$file"
    fi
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
  # Muncher's own licence (GNU AGPL v3 or later).
  install -m 0644 LICENSE "$stage/LICENSE.txt"
  # The build's licence, and its notice with where the sources are.
  for doc in LICENSE.txt NOTICE.txt; do
    src=$(find "$unpacked" -type f -name "$doc" | head -n 1)
    [ -n "$src" ] || { echo "$file has no $doc" >&2; exit 1; }
    install -m 0644 "$src" "$stage/ffmpeg/$doc"
  done
  sed "s/@RELEASE@/$RELEASE/g" packaging/ffmpeg/NOTICE.txt >> "$stage/ffmpeg/NOTICE.txt"

  # Linux: .deb and .rpm packages with a systemd service (packaging/linux).
  if [[ $plat == linux-* ]]; then
    arch=${plat#linux-}
    # nfpm expands ${...} only in some fields, so the paths are filled in here.
    sed -e "s|\${STAGE}|$stage|g" -e "s|\${ARCH}|$arch|g" -e "s|\${VERSION}|$PKG_VERSION|g" \
      packaging/linux/nfpm.yaml > "$WORK/nfpm.yaml"
    for fmt in deb rpm; do
      pkg="$OUT/muncher-$plat.$fmt"
      "$NFPM" package --config "$WORK/nfpm.yaml" --packager "$fmt" --target "$pkg" >/dev/null
      echo "packaged $pkg ($(du -h "$pkg" | cut -f1))"
    done
  fi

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
