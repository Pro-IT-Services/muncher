#!/usr/bin/env bash
# build.sh: Muncher's own FFmpeg, built from the official sources.
#
#   packaging/ffmpeg/build/build.sh TARGET [WORK_DIR]
#
# TARGET is linux-amd64, linux-arm64, windows-amd64 or darwin-arm64.
# linux-arm64 and windows-amd64 are cross-built on an x86-64 Linux machine
# (aarch64-linux-gnu and x86_64-w64-mingw32 toolchains); darwin-arm64 is
# built on a Mac. Every library is built from the source pinned in
# sources.lock and linked statically; FFmpeg and ffprobe only need the C
# library of the system (on Linux, glibc: drivers are loaded at run time).
#
# The result is WORK_DIR/out/muncher-ffmpeg-TARGET.tar.xz (.zip for Windows)
# holding ffmpeg, ffprobe, the licence and a notice. "build.sh sources"
# writes WORK_DIR/out/muncher-ffmpeg-sources.tar instead: every source in
# sources.lock with this script, published next to the builds (GPL).
set -euo pipefail

# No automatic git maintenance: newer git packs fetched repositories in the
# background, which races with removing a checkout once it is archived.
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=maintenance.auto GIT_CONFIG_VALUE_0=false GIT_CONFIG_KEY_1=gc.auto GIT_CONFIG_VALUE_1=0

TARGET=${1:?usage: build.sh linux-amd64|linux-arm64|windows-amd64|darwin-arm64|sources [WORK_DIR]}
HERE=$(cd "$(dirname "$0")" && pwd)
WORK=$(mkdir -p "${2:-$PWD/ffmpeg-work}" && cd "${2:-$PWD/ffmpeg-work}" && pwd)
JOBS=${JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu)}

DL=$WORK/downloads
SRC=$WORK/src/$TARGET
PREFIX=$WORK/prefix/$TARGET
OUT=$WORK/out
mkdir -p "$DL" "$SRC" "$PREFIX"/{bin,include,lib/pkgconfig} "$OUT"

log() { printf '\n=== %s\n' "$*"; }
die() { echo "build.sh: $*" >&2; exit 1; }

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

# ── sources ─────────────────────────────────────────────────────────────
# lock NAME → "version source check"
lock() { awk -v n="$1" '$1 == n { print $2, $3, $4 }' "$HERE/sources.lock"; }
version() { lock "$1" | cut -d' ' -f1; }

# fetch NAME: the source tree of NAME, unpacked once into $SRC/NAME.
fetch() {
	local name=$1 ver url check dir=$SRC/$1
	read -r ver url check <<<"$(lock "$name")"
	[ -n "$url" ] || die "$name is not in sources.lock"
	if [ -f "$dir/.muncher-unpacked" ]; then return; fi
	rm -rf "$dir"
	case $url in
	git+*)
		# The pinned commit only, then kept as an archive for the sources bundle
		# before anything is built in the tree.
		local archive=$DL/$name-$check.tar
		if [ ! -f "$archive" ]; then
			local tmp=$WORK/git/$name
			rm -rf "$tmp"
			mkdir -p "$tmp"
			git -C "$tmp" init --quiet
			git -C "$tmp" remote add origin "${url#git+}"
			git -C "$tmp" fetch --quiet --depth 1 origin "$check"
			git -C "$tmp" -c advice.detachedHead=false checkout --quiet FETCH_HEAD
			[ "$(git -C "$tmp" rev-parse HEAD)" = "$check" ] || die "$name: commit is not $check"
			git -C "$tmp" submodule --quiet update --init --recursive --depth 1
			tar --exclude=.git -cf "$archive.part" -C "$WORK/git" "$name"
			mv "$archive.part" "$archive"
			rm -rf "$tmp"
		fi
		mkdir -p "$dir"
		tar -xf "$archive" -C "$dir" --strip-components=1
		;;
	*)
		local file=$DL/$(basename "$url")
		if [ ! -f "$file" ]; then
			curl -fsSL --retry 3 -o "$file.part" "$url"
			mv "$file.part" "$file"
		fi
		[ "$(sha256 "$file")" = "$check" ] || { rm -f "$file"; die "$name: checksum of $(basename "$url") does not match sources.lock"; }
		mkdir -p "$dir"
		tar -xf "$file" -C "$dir" --strip-components=1
		;;
	esac
	touch "$dir/.muncher-unpacked"
}

# The corresponding sources (GPL): every archive and git tree in
# sources.lock, and this script, as one tar for all targets.
sources_bundle() {
	log "sources"
	local srcdir=$WORK/stage/sources/muncher-ffmpeg-sources name url f
	rm -rf "$srcdir"
	mkdir -p "$srcdir"
	cp "$HERE/build.sh" "$HERE/sources.lock" "$srcdir/"
	while read -r name _ url _; do
		case $name in '' | \#*) continue ;; esac
		fetch "$name"
		case $url in
		git+*) f=$DL/$name-$(lock "$name" | cut -d' ' -f3).tar ;;
		*) f=$DL/$(basename "$url") ;;
		esac
		cp "$f" "$srcdir/"
	done <"$HERE/sources.lock"
	tar -cf "$OUT/muncher-ffmpeg-sources.tar" -C "$WORK/stage/sources" muncher-ffmpeg-sources
	log "done: $OUT/muncher-ffmpeg-sources.tar"
}
if [ "$TARGET" = sources ]; then
	sources_bundle
	exit 0
fi

# ── toolchain ───────────────────────────────────────────────────────────
case $TARGET in
linux-amd64) HOST=x86_64-linux-gnu; CROSS=""; OS=linux; CPU=x86_64 ;;
linux-arm64) HOST=aarch64-linux-gnu; CROSS=aarch64-linux-gnu-; OS=linux; CPU=aarch64 ;;
windows-amd64) HOST=x86_64-w64-mingw32; CROSS=x86_64-w64-mingw32-; OS=windows; CPU=x86_64 ;;
darwin-arm64) HOST=aarch64-apple-darwin; CROSS=""; OS=darwin; CPU=aarch64 ;;
*) die "unknown target $TARGET" ;;
esac

if [ "$OS" = darwin ]; then
	export CC=clang CXX=clang++ AR=ar RANLIB=ranlib STRIP=strip
	export MACOSX_DEPLOYMENT_TARGET=${MACOSX_DEPLOYMENT_TARGET:-12.0}
	export CFLAGS="-O2 -arch arm64" CXXFLAGS="-O2 -arch arm64" LDFLAGS="-arch arm64"
else
	export CC=${CROSS}gcc CXX=${CROSS}g++ AR=${CROSS}ar RANLIB=${CROSS}ranlib STRIP=${CROSS}strip NM=${CROSS}nm
	export CFLAGS="-O2 -fPIC" CXXFLAGS="-O2 -fPIC" LDFLAGS=""
fi
[ "$OS" = windows ] && export WINDRES=${CROSS}windres
export CPPFLAGS="-I$PREFIX/include"
export LDFLAGS="$LDFLAGS -L$PREFIX/lib"
# Only the libraries built here: never the build machine's own.
export PKG_CONFIG_LIBDIR=$PREFIX/lib/pkgconfig
export PKG_CONFIG_PATH=$PREFIX/lib/pkgconfig
export PATH=$PREFIX/bin:$PATH

CROSS_ARGS=()
[ -n "$CROSS" ] && CROSS_ARGS=(--host="$HOST")

# CMake toolchain and Meson cross file for this target.
TOOLCHAIN=$WORK/toolchain-$TARGET.cmake
MESON_CROSS=$WORK/meson-$TARGET.ini
{
	case $OS in linux) echo "set(CMAKE_SYSTEM_NAME Linux)" ;; windows) echo "set(CMAKE_SYSTEM_NAME Windows)" ;; darwin) echo "set(CMAKE_SYSTEM_NAME Darwin)" ;; esac
	echo "set(CMAKE_SYSTEM_PROCESSOR $CPU)"
	echo "set(CMAKE_C_COMPILER $CC)"
	echo "set(CMAKE_CXX_COMPILER $CXX)"
	[ "$OS" = windows ] && echo "set(CMAKE_RC_COMPILER $WINDRES)"
	[ "$OS" = darwin ] && echo "set(CMAKE_OSX_ARCHITECTURES arm64)"
	echo "set(CMAKE_FIND_ROOT_PATH $PREFIX)"
	echo "set(CMAKE_FIND_ROOT_PATH_MODE_PROGRAM NEVER)"
	echo "set(CMAKE_FIND_ROOT_PATH_MODE_LIBRARY ONLY)"
	echo "set(CMAKE_FIND_ROOT_PATH_MODE_INCLUDE ONLY)"
	echo "set(CMAKE_FIND_ROOT_PATH_MODE_PACKAGE ONLY)"
	echo "set(CMAKE_POSITION_INDEPENDENT_CODE ON)"
} >"$TOOLCHAIN"
{
	echo "[binaries]"
	echo "c = '$CC'"
	echo "cpp = '$CXX'"
	echo "ar = '$AR'"
	echo "strip = '$STRIP'"
	echo "pkg-config = 'pkg-config'"
	[ "$OS" = windows ] && echo "windres = '$WINDRES'"
	echo "[host_machine]"
	case $OS in linux) echo "system = 'linux'" ;; windows) echo "system = 'windows'" ;; darwin) echo "system = 'darwin'" ;; esac
	echo "cpu_family = '$CPU'"
	echo "cpu = '$CPU'"
	echo "endian = 'little'"
	echo "[built-in options]"
	echo "c_args = ['-I$PREFIX/include'$( [ "$OS" = darwin ] && echo ", '-arch', 'arm64'" )]"
	echo "cpp_args = ['-I$PREFIX/include'$( [ "$OS" = darwin ] && echo ", '-arch', 'arm64'" )]"
	echo "c_link_args = ['-L$PREFIX/lib'$( [ "$OS" = darwin ] && echo ", '-arch', 'arm64'" )]"
	echo "cpp_link_args = ['-L$PREFIX/lib'$( [ "$OS" = darwin ] && echo ", '-arch', 'arm64'" )]"
} >"$MESON_CROSS"

# ── build helpers ───────────────────────────────────────────────────────
done_mark() { [ -f "$PREFIX/.built-$1" ]; }
mark() { touch "$PREFIX/.built-$1"; }

autotools() { # autotools NAME [configure args…]
	local name=$1; shift
	cd "$SRC/$name"
	[ -x configure ] || autoreconf -fi
	./configure --prefix="$PREFIX" "${CROSS_ARGS[@]}" --enable-static --disable-shared "$@"
	make -j"$JOBS"
	make install
}

cmake_build() { # cmake_build NAME SOURCE_SUBDIR [cmake args…]
	local name=$1 sub=$2; shift 2
	local b=$SRC/$name/_build
	rm -rf "$b"
	cmake -S "$SRC/$name/$sub" -B "$b" -G Ninja -DCMAKE_TOOLCHAIN_FILE="$TOOLCHAIN" -DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX="$PREFIX" -DCMAKE_INSTALL_LIBDIR=lib -DBUILD_SHARED_LIBS=OFF "$@"
	cmake --build "$b" -j"$JOBS"
	cmake --install "$b"
}

meson_build() { # meson_build NAME [meson args…]
	local name=$1; shift
	local b=$SRC/$name/_build
	rm -rf "$b"
	meson setup "$b" "$SRC/$name" --cross-file="$MESON_CROSS" --prefix="$PREFIX" --libdir=lib \
		--buildtype=release --default-library=static --wrap-mode=nodownload "$@"
	meson compile -C "$b" -j "$JOBS"
	meson install -C "$b"
}

step() { # step NAME: fetch and build NAME once
	local name=$1
	done_mark "$name" && return
	log "$name $(version "$name")"
	fetch "$name"
	"build_${name//-/_}"
	mark "$name"
}

# ── libraries ───────────────────────────────────────────────────────────
build_zlib() {
	cd "$SRC/zlib"
	if [ "$OS" = windows ]; then
		make -f win32/Makefile.gcc PREFIX="$CROSS" -j"$JOBS" libz.a
		install -m644 zlib.h zconf.h "$PREFIX/include/"
		install -m644 libz.a "$PREFIX/lib/"
		printf 'prefix=%s\nlibdir=${prefix}/lib\nincludedir=${prefix}/include\nName: zlib\nDescription: zlib\nVersion: %s\nLibs: -L${libdir} -lz\nCflags: -I${includedir}\n' \
			"$PREFIX" "$(version zlib)" >"$PREFIX/lib/pkgconfig/zlib.pc"
	else
		CHOST=${CROSS%-} ./configure --prefix="$PREFIX" --static
		make -j"$JOBS"
		make install
	fi
}

build_x264() {
	cd "$SRC/x264"
	local cross=()
	[ -n "$CROSS" ] && cross=(--host="$HOST" --cross-prefix="$CROSS")
	./configure --prefix="$PREFIX" "${cross[@]}" --enable-static --enable-pic --disable-cli --bit-depth=all \
		--extra-cflags="$CFLAGS" --extra-ldflags="$LDFLAGS"
	make -j"$JOBS"
	make install
}

# x265: the 10-bit library linked into the 8-bit one, so FFmpeg can encode both.
build_x265() {
	local s=$SRC/x265/source common=(-G Ninja -DCMAKE_TOOLCHAIN_FILE="$TOOLCHAIN" -DCMAKE_BUILD_TYPE=Release -DENABLE_SHARED=OFF -DENABLE_CLI=OFF)
	local asm=()
	[ "$CPU" = aarch64 ] && asm=(-DENABLE_ASSEMBLY=OFF) # x265's arm64 assembly does not cross-build cleanly
	rm -rf "$SRC/x265/b10" "$SRC/x265/b8"
	cmake -S "$s" -B "$SRC/x265/b10" "${common[@]}" "${asm[@]}" -DHIGH_BIT_DEPTH=ON -DEXPORT_C_API=OFF
	cmake --build "$SRC/x265/b10" -j"$JOBS"
	cp "$SRC/x265/b10/libx265.a" "$SRC/x265/libx265_main10.a"
	cmake -S "$s" -B "$SRC/x265/b8" "${common[@]}" "${asm[@]}" -DCMAKE_INSTALL_PREFIX="$PREFIX" -DCMAKE_INSTALL_LIBDIR=lib \
		-DEXTRA_LIB="$SRC/x265/libx265_main10.a" -DEXTRA_LINK_FLAGS=-L"$SRC/x265" -DLINKED_10BIT=ON
	cmake --build "$SRC/x265/b8" -j"$JOBS"
	cmake --install "$SRC/x265/b8"
	# One archive holding both.
	local merged=$SRC/x265/merged.a
	rm -f "$merged"
	if [ "$OS" = darwin ]; then
		libtool -static -o "$merged" "$PREFIX/lib/libx265.a" "$SRC/x265/libx265_main10.a"
	else
		printf 'CREATE %s\nADDLIB %s\nADDLIB %s\nSAVE\nEND\n' "$merged" "$PREFIX/lib/libx265.a" "$SRC/x265/libx265_main10.a" | $AR -M
	fi
	mv "$merged" "$PREFIX/lib/libx265.a"
	$RANLIB "$PREFIX/lib/libx265.a"
	# The C++ runtime comes with the static library.
	local cxx=-lstdc++
	[ "$OS" = darwin ] && cxx=-lc++
	sed -i.bak -e "s|^Libs.private:.*|Libs.private: $cxx -lm $( [ "$OS" = windows ] || echo -lpthread)|" "$PREFIX/lib/pkgconfig/x265.pc"
	grep -q '^Libs.private' "$PREFIX/lib/pkgconfig/x265.pc" || echo "Libs.private: $cxx -lm" >>"$PREFIX/lib/pkgconfig/x265.pc"
}

build_svt_av1() {
	cmake_build svt-av1 . -DBUILD_APPS=OFF -DBUILD_TESTING=OFF -DBUILD_DEC=OFF
}

build_dav1d() {
	meson_build dav1d -Denable_tools=false -Denable_tests=false -Denable_examples=false
}

build_opus() {
	autotools opus --disable-doc --disable-extra-programs
}

build_lame() {
	cd "$SRC/lame"
	# lame 3.100 lists a symbol it no longer has; the export list is not used for a static library.
	sed -i.bak '/lame_init_old/d' include/libmp3lame.sym
	local cross=()
	[ -n "$CROSS" ] && cross=(--host="$HOST")
	./configure --prefix="$PREFIX" "${cross[@]}" --enable-static --disable-shared --disable-frontend --disable-decoder \
		$( [ "$CPU" = x86_64 ] && echo --enable-nasm )
	make -j"$JOBS"
	make install
}

build_zimg() {
	cd "$SRC/zimg"
	./autogen.sh
	autotools zimg
}

build_freetype() {
	meson_build freetype -Dharfbuzz=disabled -Dpng=disabled -Dbzip2=disabled -Dbrotli=disabled -Dzlib=enabled -Dtests=disabled
}

build_fribidi() {
	meson_build fribidi -Ddocs=false -Dtests=false -Dbin=false
}

build_harfbuzz() {
	meson_build harfbuzz -Dfreetype=enabled -Dglib=disabled -Dgobject=disabled -Dcairo=disabled -Dchafa=disabled -Dicu=disabled \
		-Dtests=disabled -Ddocs=disabled -Dintrospection=disabled -Dutilities=disabled
}

build_expat() {
	cmake_build expat . -DEXPAT_BUILD_TOOLS=OFF -DEXPAT_BUILD_EXAMPLES=OFF -DEXPAT_BUILD_TESTS=OFF -DEXPAT_BUILD_DOCS=OFF \
		-DEXPAT_SHARED_LIBS=OFF -DEXPAT_BUILD_PKGCONFIG=ON
}

# fontconfig reads the system's own configuration and fonts (/etc/fonts).
build_fontconfig() {
	local b=$SRC/fontconfig/_build dest=$WORK/stage/fontconfig-$TARGET
	rm -rf "$b" "$dest"
	meson setup "$b" "$SRC/fontconfig" --cross-file="$MESON_CROSS" --prefix="$PREFIX" --libdir=lib \
		--buildtype=release --default-library=static --wrap-mode=nodownload \
		-Ddoc=disabled -Dtests=disabled -Dtools=disabled -Dcache-build=disabled -Dnls=disabled \
		-Dxml-backend=expat --sysconfdir=/etc --localstatedir=/var
	meson compile -C "$b" -j "$JOBS"
	# Installed into a staging folder: only the library is wanted, not files for /etc.
	meson install -C "$b" --destdir "$dest"
	cp -a "$dest$PREFIX/." "$PREFIX/"
}

build_libass() {
	local fonts=()
	case $OS in
	linux) fonts=(--enable-fontconfig --disable-directwrite --disable-coretext) ;;
	windows) fonts=(--disable-fontconfig --enable-directwrite --disable-coretext) ;;
	darwin) fonts=(--disable-fontconfig --disable-directwrite --enable-coretext) ;;
	esac
	autotools libass "${fonts[@]}" --disable-require-system-font-provider --disable-libunibreak --disable-test --disable-compare --disable-fuzz --disable-profile
}

build_chromaprint() {
	# Its own copy of KissFFT (outside the prefix, where the toolchain file lets CMake look).
	cmake_build chromaprint . -DBUILD_TOOLS=OFF -DBUILD_TESTS=OFF -DFFT_LIB=kissfft -DKISSFFT_SOURCE_DIR="$SRC/chromaprint/src/3rdparty/kissfft"
	local cxx=-lstdc++
	[ "$OS" = darwin ] && cxx=-lc++
	grep -q '^Libs.private' "$PREFIX/lib/pkgconfig/libchromaprint.pc" ||
		echo "Libs.private: $cxx -lm" >>"$PREFIX/lib/pkgconfig/libchromaprint.pc"
	# A static library: FFmpeg must not import it from a DLL.
	sed -i.bak 's|^Cflags:.*|& -DCHROMAPRINT_NODLL|' "$PREFIX/lib/pkgconfig/libchromaprint.pc"
}

build_nv_codec_headers() {
	make -C "$SRC/nv-codec-headers" PREFIX="$PREFIX" install
}

build_amf_headers() {
	rm -rf "$PREFIX/include/AMF"
	cp -R "$SRC/amf-headers/AMF" "$PREFIX/include/AMF"
}

build_libvpl() {
	cmake_build libvpl . -DBUILD_TOOLS=OFF -DBUILD_EXAMPLES=OFF -DBUILD_TESTS=OFF -DINSTALL_EXAMPLES=OFF -DBUILD_EXPERIMENTAL=OFF
	local cxx=-lstdc++
	sed -i.bak -e "s|^Libs:.*|& $cxx $( [ "$OS" = linux ] && echo -ldl)|" "$PREFIX/lib/pkgconfig/vpl.pc"
}

build_libdrm() {
	meson_build libdrm -Dintel=disabled -Dradeon=disabled -Damdgpu=disabled -Dnouveau=disabled -Dvmwgfx=disabled \
		-Domap=disabled -Dexynos=disabled -Dfreedreno=disabled -Dtegra=disabled -Dvc4=disabled -Detnaviv=disabled \
		-Dvalgrind=disabled -Dtests=false -Dman-pages=disabled -Dcairo-tests=disabled -Dudev=false -Dinstall-test-programs=false
}

# VA-API: drivers are the system's own, found where distributions keep them.
build_libva() {
	local dirs
	case $CPU in
	x86_64) dirs=/usr/lib/x86_64-linux-gnu/dri:/usr/lib64/dri:/usr/lib/dri ;;
	aarch64) dirs=/usr/lib/aarch64-linux-gnu/dri:/usr/lib64/dri:/usr/lib/dri ;;
	esac
	# libva always builds shared libraries; static ones are wanted here.
	sed -i.bak -e 's/^libva = shared_library(/libva = library(/' -e 's/^  libva_drm = shared_library(/  libva_drm = library(/' 		"$SRC/libva/va/meson.build"
	meson_build libva -Ddriverdir="$dirs" -Dwith_x11=no -Dwith_glx=no -Dwith_wayland=no -Denable_docs=false -Ddisable_drm=false
	# libva loads drivers with dlopen.
	sed -i.bak -e "s|^Libs:.*|& -ldl|" "$PREFIX/lib/pkgconfig/libva.pc"
}

# Windows has no iconv of its own (FFmpeg's subtitle charsets, zvbi).
build_libiconv() {
	autotools libiconv --disable-nls
}

# Only the headers: FFmpeg loads the system's Vulkan loader when it runs.
build_vulkan_headers() {
	cmake_build vulkan-headers . -DVULKAN_HEADERS_ENABLE_MODULE=OFF -DVULKAN_HEADERS_ENABLE_TESTS=OFF
	printf 'prefix=%s\nincludedir=${prefix}/include\nName: vulkan\nDescription: Vulkan headers (the loader is loaded at run time)\nVersion: %s\nCflags: -I${includedir}\n' \
		"$PREFIX" "$(version vulkan-headers)" >"$PREFIX/lib/pkgconfig/vulkan.pc"
}

# The shader compiler libplacebo builds its GPU programs with.
build_glslang() {
	cmake_build glslang . -DENABLE_OPT=OFF -DGLSLANG_TESTS=OFF -DENABLE_GLSLANG_BINARIES=OFF -DBUILD_EXTERNAL=OFF \
		-DALLOW_EXTERNAL_SPIRV_TOOLS=OFF -DENABLE_SPVREMAPPER=OFF
}

# GPU tone mapping (HDR and Dolby Vision to SDR), scaling and subtitles on Vulkan.
build_libplacebo() {
	# glslang's static libraries are found through the vulkan-sdk folder (the
	# prefix); one lookup of libplacebo forgets that folder.
	sed -i.bak "s|cxx.find_library('glslang', required: required, static: static)|cxx.find_library('glslang', required: required, static: static, dirs: vulkan_lib_dirs)|" 		"$SRC/libplacebo/src/glsl/meson.build"
	meson_build libplacebo -Dprefer_static=true -Dvulkan-sdk="$PREFIX" -Dvulkan=enabled -Dvk-proc-addr=disabled \
		-Dvulkan-registry="$PREFIX/share/vulkan/registry/vk.xml" \
		-Dglslang=enabled -Dshaderc=disabled -Dopengl=disabled -Dd3d11=disabled -Dlcms=disabled \
		-Ddovi=enabled -Dlibdovi=disabled -Ddemos=false -Dtests=false -Dbench=false -Dfuzz=false \
		-Dunwind=disabled -Dxxhash=disabled
	local cxx=-lstdc++
	[ "$OS" = darwin ] && cxx=-lc++
	# Its static library needs glslang and the C++ runtime after it.
	local gl
	gl=$(cd "$PREFIX/lib" && ls libglslang*.a libSPIRV*.a libGenericCodeGen.a libMachineIndependent.a libOSDependent.a 2>/dev/null |
		sed -e 's/^lib/-l/' -e 's/\.a$//' | tr '\n' ' ')
	sed -i.bak -e "s|^Libs.private:.*|& $gl $cxx|" "$PREFIX/lib/pkgconfig/libplacebo.pc"
	# Meson writes static libraries as file paths, which FFmpeg's configure
	# puts before the objects that need them: -l options instead.
	sed -i.bak -E '/^Libs/ s#(/[^ ]*/)?lib([A-Za-z0-9_+-]+)\.a#-l\2#g' "$PREFIX/lib/pkgconfig/libplacebo.pc"
	grep -q '^Libs.private' "$PREFIX/lib/pkgconfig/libplacebo.pc" || echo "Libs.private: $gl $cxx" >>"$PREFIX/lib/pkgconfig/libplacebo.pc"
}

# TLS for HTTPS and SRT streams.
build_mbedtls() {
	cmake_build mbedtls . -DENABLE_PROGRAMS=OFF -DENABLE_TESTING=OFF -DUSE_SHARED_MBEDTLS_LIBRARY=OFF \
		-DUSE_STATIC_MBEDTLS_LIBRARY=ON -DMBEDTLS_FATAL_WARNINGS=OFF
	if [ "$OS" = windows ]; then
		for pc in mbedcrypto mbedtls; do
			[ -f "$PREFIX/lib/pkgconfig/$pc.pc" ] && sed -i.bak -e "s|^Libs:.*|& -lbcrypt -lws2_32|" "$PREFIX/lib/pkgconfig/$pc.pc"
		done
	fi
}

# SRT, the low-latency streaming protocol (IPTV sources).
build_srt() {
	cmake_build srt . -DENABLE_APPS=OFF -DENABLE_SHARED=OFF -DENABLE_STATIC=ON -DENABLE_UNITTESTS=OFF -DENABLE_CXX_DEPS=OFF \
		-DUSE_ENCLIB=mbedtls -DSSL_INCLUDE_DIRS="$PREFIX/include" \
		-DSSL_LIBRARIES="$PREFIX/lib/libmbedtls.a;$PREFIX/lib/libmbedx509.a;$PREFIX/lib/libmbedcrypto.a"
	local cxx=-lstdc++
	[ "$OS" = darwin ] && cxx=-lc++
	sed -i.bak -e "s|^Libs:.*|& -lmbedtls -lmbedx509 -lmbedcrypto $cxx $( [ "$OS" = windows ] && echo -lws2_32 -lbcrypt)|" "$PREFIX/lib/pkgconfig/srt.pc"
	# Its libraries as -l options (file paths land before the objects needing them).
	sed -i.bak -E '/^Libs/ s#(/[^ ]*/)?lib([A-Za-z0-9_+-]+)\.a#-l\2#g' "$PREFIX/lib/pkgconfig/srt.pc"
}

# Teletext subtitles of TV recordings and streams.
build_zvbi() {
	cd "$SRC/zvbi"
	# Automake before 1.16.2 (Ubuntu 20.04's) wants README, not README.md.
	[ -e README ] || [ ! -f README.md ] || cp README.md README
	[ -x configure ] || ./autogen.sh
	local more=()
	[ "$OS" = windows ] && more=(--with-libiconv-prefix="$PREFIX")
	autotools zvbi --disable-nls --without-x --without-doxygen --disable-proxy --disable-dvb --disable-v4l --disable-bktr \
		--disable-examples --disable-tests "${more[@]}"
}

# Blu-ray folders and ISO images (its own copy of libudfread reads the ISO).
build_libbluray() {
	meson_build libbluray -Dbdj_jar=disabled -Dembed_udfread=true -Dfontconfig=disabled -Dfreetype=disabled -Dlibxml2=disabled \
		-Denable_tools=false -Denable_devtools=false -Denable_examples=false -Denable_docs=false
	# libbluray loads libaacs/libbdplus (if present) with dlopen.
	[ "$OS" = linux ] && sed -i.bak -e "s|^Libs:.*|& -ldl|" "$PREFIX/lib/pkgconfig/libbluray.pc"
	true
}

# ── FFmpeg ──────────────────────────────────────────────────────────────
build_ffmpeg() {
	local b=$SRC/ffmpeg/_build
	rm -rf "$b"
	mkdir -p "$b"
	cd "$b"
	local args=(
		--prefix="$PREFIX"
		--pkg-config=pkg-config --pkg-config-flags=--static
		--enable-gpl --enable-version3 --disable-doc --disable-ffplay --disable-debug --disable-autodetect
		--enable-static --disable-shared
		--enable-zlib --enable-libx264 --enable-libx265 --enable-libsvtav1 --enable-libdav1d
		--enable-libopus --enable-libmp3lame --enable-libzimg
		--enable-libfreetype --enable-libfribidi --enable-libharfbuzz --enable-libass
		--enable-chromaprint
		--enable-iconv --enable-mbedtls --enable-libsrt --enable-libzvbi --enable-libbluray
		--extra-cflags="-I$PREFIX/include" --extra-ldflags="-L$PREFIX/lib"
	)
	case $TARGET in
	linux-*)
		args+=(--enable-pthreads --enable-libfontconfig
			--enable-ffnvcodec --enable-nvenc --enable-nvdec --enable-cuvid --enable-cuda-llvm
			--enable-libvpl --enable-vaapi --enable-libdrm
			--enable-vulkan --enable-libplacebo --enable-v4l2-m2m
			--extra-ldflags="-static-libgcc -static-libstdc++" --extra-libs="-lpthread -lm -ldl")
		[ -n "$CROSS" ] && args+=(--enable-cross-compile --arch=aarch64 --target-os=linux --cross-prefix="$CROSS")
		;;
	windows-amd64)
		args+=(--enable-cross-compile --arch=x86_64 --target-os=mingw32 --cross-prefix="$CROSS"
			--enable-w32threads --enable-d3d11va --enable-dxva2 --enable-mediafoundation
			--enable-ffnvcodec --enable-nvenc --enable-nvdec --enable-cuvid --enable-cuda-llvm
			--enable-libvpl --enable-amf
			--enable-vulkan --enable-libplacebo
			--extra-ldflags="-static -static-libgcc -static-libstdc++" --extra-libs="-lpthread -lm")
		;;
	darwin-arm64)
		args+=(--enable-pthreads --enable-videotoolbox --enable-audiotoolbox --enable-coreimage
			--arch=arm64 --cc=clang --cxx=clang++ --extra-cflags="-arch arm64" --extra-ldflags="-arch arm64" --extra-libs="-lc++")
		;;
	esac
	"$SRC/ffmpeg/configure" "${args[@]}" || { tail -40 ffbuild/config.log; exit 1; }
	make -j"$JOBS"
	make install
}

# ── run ─────────────────────────────────────────────────────────────────
LIBS=(zlib x264 x265 svt-av1 dav1d opus lame zimg freetype fribidi harfbuzz)
case $OS in
linux) LIBS+=(expat fontconfig libass chromaprint nv-codec-headers libvpl libdrm libva vulkan-headers glslang libplacebo) ;;
windows) LIBS+=(libiconv libass chromaprint nv-codec-headers amf-headers libvpl vulkan-headers glslang libplacebo) ;;
darwin) LIBS+=(libass chromaprint) ;;
esac
LIBS+=(mbedtls srt zvbi libbluray)
for l in "${LIBS[@]}"; do step "$l"; done
step ffmpeg

# ── package ─────────────────────────────────────────────────────────────
log "package"
exe=""
[ "$OS" = windows ] && exe=.exe
stage=$WORK/stage/$TARGET/ffmpeg
rm -rf "$stage"
mkdir -p "$stage"
for p in ffmpeg ffprobe; do
	cp "$PREFIX/bin/$p$exe" "$stage/"
	$STRIP "$stage/$p$exe" 2>/dev/null || true
done
cp "$SRC/ffmpeg/COPYING.GPLv3" "$stage/LICENSE.txt"
{
	echo "FFmpeg $(version ffmpeg) for Muncher ($TARGET)"
	echo
	echo "Built by the Muncher project from the official FFmpeg sources (https://ffmpeg.org)"
	echo "and these libraries, linked statically:"
	echo
	for l in "${LIBS[@]}"; do printf '  %-18s %s\n' "$l" "$(version "$l")"; done
	echo
	echo "FFmpeg is licensed under the GNU General Public License version 3 or later"
	echo "(LICENSE.txt), as built here. The complete sources of everything in this"
	echo "build, with the script that builds it, are published next to it as"
	echo "muncher-ffmpeg-sources.tar on the same release page."
} >"$stage/NOTICE.txt"
cd "$WORK/stage/$TARGET"
if [ "$OS" = windows ]; then
	rm -f "$OUT/muncher-ffmpeg-$TARGET.zip"
	(command -v zip >/dev/null && zip -qr "$OUT/muncher-ffmpeg-$TARGET.zip" ffmpeg) ||
		python3 -c "import shutil; shutil.make_archive('$OUT/muncher-ffmpeg-$TARGET', 'zip', '.', 'ffmpeg')"
else
	tar -cJf "$OUT/muncher-ffmpeg-$TARGET.tar.xz" ffmpeg
fi

log "done: $(ls "$OUT")"
