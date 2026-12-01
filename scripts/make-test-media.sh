#!/bin/bash
# Builds a small, realistic test library for the dev server (about 100 MB).
# Usage: scripts/make-test-media.sh [target folder]   (default ~/muncher-test-media)
# The target folder is deleted and recreated.
set -euo pipefail
ROOT=${1:-$HOME/muncher-test-media}
rm -rf "$ROOT"
mkdir -p "$ROOT/Movies" "$ROOT/TV"

clip() { # out seconds [codec] [extra...]
  local out=$1 secs=$2 codec=${3:-h264}
  shift 3 || shift $#
  mkdir -p "$(dirname "$out")"
  local v=(-c:v libx264 -preset ultrafast -pix_fmt yuv420p -crf 30)
  if [ "$codec" = "hevc-hdr" ]; then
    v=(-c:v libx265 -preset ultrafast -pix_fmt yuv420p10le -x265-params "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc" -color_primaries bt2020 -color_trc smpte2084 -colorspace bt2020nc)
  fi
  ffmpeg -hide_banner -loglevel error -y \
    -f lavfi -i "testsrc2=size=640x360:rate=24:duration=$secs" \
    -f lavfi -i "sine=frequency=330:duration=$secs" \
    -map 0:v -map 1:a "${v[@]}" -c:a aac -b:a 64k -metadata:s:a:0 language=eng "$@" "$out"
}

M="$ROOT/Movies"
clip "$M/Big Buck Fun (2008)/Big Buck Fun (2008).mp4" 90 h264 -movflags +faststart
printf '1\r\n00:00:01,000 --> 00:00:06,000\r\nAhoj! Toto sú slovenské titulky.\r\n\r\n2\r\n00:00:07,000 --> 00:00:12,000\r\nDruhý titulok.\r\n' > "$M/Big Buck Fun (2008)/Big Buck Fun (2008).sk.srt"
clip "$M/Arrival.2016.1080p.BluRay.x264-GRP.mkv" 75 h264
clip "$M/Dune Part Two (2024)/Dune Part Two (2024) - 1080p.mp4" 60 h264 -movflags +faststart
clip "$M/Dune Part Two (2024)/Dune Part Two (2024) - 4K.mkv" 20 hevc-hdr
clip "$M/Heat (1995)/Heat (1995) - cd1.mp4" 40 h264 -movflags +faststart
clip "$M/Heat (1995)/Heat (1995) - cd2.mp4" 40 h264 -movflags +faststart
clip "$M/1917 (2019)/1917 (2019).mp4" 45 h264 -movflags +faststart

T="$ROOT/TV"
for e in 1 2 3; do
  clip "$T/Lost (2004)/Season 01/Lost - S01E0$e.mp4" 60 h264 -movflags +faststart
done
mv "$T/Lost (2004)/Season 01/Lost - S01E01.mp4" "$T/Lost (2004)/Season 01/Lost - S01E01 - Pilot (1).mp4"
mv "$T/Lost (2004)/Season 01/Lost - S01E02.mp4" "$T/Lost (2004)/Season 01/Lost - S01E02 - Pilot (2).mp4"
clip "$T/Lost (2004)/Season 02/Lost - S02E01 - Man of Science, Man of Faith.mp4" 60 h264 -movflags +faststart
clip "$T/Severance/Season 1/Severance - S01E01 - Good News About Hell.mp4" 50 h264 -movflags +faststart
clip "$T/Severance/Season 1/Severance - S01E02 - Half Loop.mp4" 50 h264 -movflags +faststart

find "$ROOT" -type f | sort | sed "s|$ROOT/||"
du -sh "$ROOT"
