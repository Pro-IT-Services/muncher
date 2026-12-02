#!/usr/bin/env bash
# check.sh: tests a build from build.sh on the machine it runs on.
#
#   packaging/ffmpeg/build/check.sh muncher-ffmpeg-TARGET.tar.xz
#
# Everything Muncher asks of FFmpeg must be there (encoders, filters,
# hardware paths, the chromaprint muxer) and work: real test encodes in
# software, subtitles burnt in, HDR tone mapping and audio fingerprints.
# The programs may only need the system's C library.
set -euo pipefail

archive=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
tar -xf "$archive" -C "$dir"
ff=$dir/ffmpeg/ffmpeg
fp=$dir/ffmpeg/ffprobe
fail() { echo "check.sh: $*" >&2; exit 1; }

"$ff" -hide_banner -version | head -3
"$fp" -hide_banner -version | head -1 >/dev/null

# Only the system's own libraries.
case $(uname -s) in
Linux)
	# libmvec is glibc's own vector maths library (x86-64); libgcc_s is GCC's
	# runtime, which glibc itself needs (every glibc system has it).
	bad=$(ldd "$ff" | grep -vE 'linux-vdso|ld-linux|lib(c|m|mvec|dl|pthread|rt|gcc_s)\.so' || true)
	[ -z "$bad" ] || fail "linked to libraries a system may not have: $bad"
	echo "glibc needed: $(objdump -T "$ff" | grep -oE 'GLIBC_[0-9.]+' | sort -Vu | tail -1)"
	;;
Darwin)
	bad=$(otool -L "$ff" | tail -n +2 | grep -vE '/usr/lib/|/System/Library/' || true)
	[ -z "$bad" ] || fail "linked to libraries a Mac may not have: $bad"
	;;
esac

have() { # have LIST NAME…: every NAME is in "ffmpeg -LIST"
	local list=$1 out
	shift
	out=$("$ff" -hide_banner "-$list" 2>/dev/null)
	for n in "$@"; do grep -qE "^ *[A-Z.|]* +$n( |$)" <<<"$out" || fail "$list: $n is missing"; done
}

have encoders libx264 libx265 libsvtav1 libopus libmp3lame aac ac3 mjpeg png
have decoders libdav1d h264 hevc libzvbi_teletextdec

# Inputs: Blu-ray folders and ISO images, HTTPS and SRT streams.
protocols=$("$ff" -hide_banner -protocols 2>/dev/null)
for p in bluray https srt file; do grep -qE "^ +$p\$" <<<"$protocols" || fail "protocol $p is missing"; done
have filters zscale tonemap subtitles ass thumbnail scale
have muxers chromaprint hls mp4 matroska
case $(uname -s) in
Linux)
	have encoders h264_nvenc hevc_nvenc av1_nvenc h264_qsv hevc_qsv h264_vaapi hevc_vaapi h264_v4l2m2m
	have filters scale_cuda hwupload_cuda scale_vaapi tonemap_vaapi vpp_qsv hwupload libplacebo hwmap
	;;
Darwin)
	have encoders h264_videotoolbox hevc_videotoolbox
	;;
esac

t=$dir/t
mkdir -p "$t"
src=(-f lavfi -i testsrc2=size=640x360:rate=25:duration=2)
run() { "$ff" -hide_banner -loglevel error -y "$@" || fail "failed: ffmpeg $*"; }

echo "software encodes"
run "${src[@]}" -c:v libx264 -pix_fmt yuv420p "$t/h264.mp4"
run "${src[@]}" -c:v libx265 -pix_fmt yuv420p -x265-params log-level=error "$t/hevc.mp4"
run "${src[@]}" -c:v libx265 -pix_fmt yuv420p10le -x265-params log-level=error "$t/hevc10.mp4"
run "${src[@]}" -c:v libsvtav1 -pix_fmt yuv420p10le -svtav1-params preset=12 "$t/av1.mp4"
run -i "$t/av1.mp4" -f null -
"$fp" -v error -select_streams v:0 -show_entries stream=pix_fmt -of csv=p=0 "$t/hevc10.mp4" | grep -q yuv420p10le || fail "10-bit HEVC is not 10-bit"

echo "subtitles burnt in"
cat >"$t/s.ass" <<'EOF'
[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Sans,28,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,Žluťoučký kůň — 字幕
EOF
run "${src[@]}" -vf "subtitles=$t/s.ass" -c:v libx264 "$t/subs.mp4"

echo "HDR to SDR"
run "${src[@]}" -vf "zscale=tin=bt709:min=bt709:pin=bt709:rin=tv:t=smpte2084:m=bt2020nc:p=bt2020:r=tv,format=yuv420p10le" -c:v libx265 -pix_fmt yuv420p10le \
	-x265-params "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc" "$t/hdr.mp4"
run -i "$t/hdr.mp4" -vf "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p" \
	-c:v libx264 "$t/sdr.mp4"

echo "audio"
run -f lavfi -i sine=frequency=440:duration=3 -c:a libopus "$t/a.opus"
run -f lavfi -i sine=frequency=440:duration=3 -c:a libmp3lame "$t/a.mp3"
run -f lavfi -i sine=frequency=440:duration=3 -ac 2 -f chromaprint -fp_format raw "$t/a.fp"
[ -s "$t/a.fp" ] || fail "chromaprint wrote nothing"

echo "thumbnails"
run -i "$t/h264.mp4" -frames:v 1 -vf thumbnail "$t/thumb.jpg"

echo "check.sh: all good"
