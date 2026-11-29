#!/bin/bash
# launcher/mac-videos.sh - build what the Wine that the launcher runs in on a Mac needs to play videos: Wine's
# GStreamer module, winegstreamer. plutonium-mac-aio builds its Wine without it (its build/build.sh), and Black Ops III
# plays its videos through it (docs/development.md: "Black Ops III on a Mac"). The launcher installs it beside itself
# on a Mac and registers it in the prefix (launcher/boiii_mac.go: haveVideos).
#
#   bash launcher/mac-videos.sh       build build/mac-videos/wine-videos.tar.gz, and print its checksum
#
# The module is built from what plutonium-mac-aio builds its Wine from, at the commit that mac.sh names (aio_commit):
# CodeWeavers' CrossOver source, with plutonium-mac-aio's patches, configured as its build.sh configures it, but with
# GStreamer. One patch of this build's own, mac-videos.patch, takes out a hack of CrossOver's that gave Black Ops III
# its videos in the wrong colours. Only the module is built, and only the 64-bit one: Black Ops III is a 64-bit
# program, and the 32-bit games, Black Ops II's among them, find no more of Wine's video than before.
#
# The module links against GStreamer's libraries as plutonium-mac-aio's wrapper has them, which is where Wine finds
# them on the Mac (mac.sh: wine_env), from the wrapper's template that plutonium-mac-aio's manifest names. GStreamer
# has no headers there, so they come from GStreamer's own package for developers, of the same version.
#
# It needs a Mac with Xcode's command line tools, and Homebrew's mingw-w64, bison and flex, as plutonium-mac-aio's
# build does. A Mac with Apple Silicon also needs Rosetta: Wine's build runs tools that it builds for Intel.
# .github/workflows/mac-videos.yml runs it for a release. MAC_VIDEOS_CACHE is the folder of its downloads (by default
# build/mac-videos/cache).
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$repo/build/mac-videos
cache=${MAC_VIDEOS_CACHE:-$work/cache}
out=$work/wine-videos.tar.gz # gzip, which the launcher unpacks with Go's own packages

# plutonium-mac-aio at the commit of mac.sh, whose patches and manifest the build goes by.
aio_repo=$(sed -n 's/^aio_repo=//p' "$repo/launcher/mac.sh")
aio_commit=$(sed -n 's/^aio_commit=//p' "$repo/launcher/mac.sh")
# GStreamer's package for developers, of the series that the wrapper's GStreamer is of: it says that it is 1.28.1
# from GStreamer's git, and its libraries have the version of 1.28.2 (2802). Only the package's headers are used.
gst_version=1.28.2
gst_pkg=gstreamer-1.0-devel-$gst_version-universal.pkg
gst_url=https://gstreamer.freedesktop.org/data/pkg/osx/$gst_version/$gst_pkg
gst_sha=810ad1b7fb25cb90aab00d1c0469a46119f5ede9d7df2b746a102895832b27d6

say() { echo "mac-videos: $*"; }
die() { echo "mac-videos: $*" >&2; exit 1; }

# fetch <url> <file> [<sha256>] downloads url to file, unless the file is there with that checksum already. A download
# that stopped goes on from where it stopped.
fetch() {
    local url=$1 file=$2 sha=${3:-}
    if [ -f "$file" ] && { [ -z "$sha" ] || [ "$(shasum -a 256 "$file" | cut -d ' ' -f 1)" = "$sha" ]; }; then
        return 0
    fi
    mkdir -p "$(dirname "$file")"
    say "downloading $url"
    curl -fL --retry 2 --connect-timeout 20 -s -C - -o "$file.part" "$url" || die "the download failed: $url"
    if [ -n "$sha" ] && [ "$(shasum -a 256 "$file.part" | cut -d ' ' -f 1)" != "$sha" ]; then
        rm -f "$file.part"
        die "$url is not the file that the build expects (its SHA-256 is not $sha)"
    fi
    mv -f "$file.part" "$file"
}

# manifest <name> sets url and sha to the URL and SHA-256 of a file in plutonium-mac-aio's manifest.txt.
manifest() {
    local line
    line=$(awk -v name="$1" '$1 == name && NF == 3 { print $2, $3; exit }' "$aio/manifest.txt")
    [ -n "$line" ] || die "plutonium-mac-aio's manifest.txt has no $1"
    url=${line% *} sha=${line#* }
}

case "$work" in *" "*) die "Wine's build can't be in a folder whose path has a space: $work" ;; esac
[ -n "$aio_commit" ] || die "launcher/mac.sh names no aio_commit"
[ "$(uname -s)" = Darwin ] || die "this builds on a Mac"
sdk=$(xcrun --sdk macosx --show-sdk-path) || die "Xcode's command line tools are not installed: xcode-select --install"
brew=$(brew --prefix 2> /dev/null) || die "Homebrew is not installed"
for tool in x86_64-w64-mingw32-gcc i686-w64-mingw32-gcc; do
    command -v "$tool" > /dev/null || die "$tool is not installed: brew install mingw-w64"
done
[ -x "$brew/opt/bison/bin/bison" ] && [ -x "$brew/opt/flex/bin/flex" ] || die "bison or flex is missing: brew install bison flex"
arch -x86_64 /usr/bin/true 2> /dev/null || die "Rosetta is not installed: softwareupdate --install-rosetta"

# plutonium-mac-aio, at the commit.
aio=$work/aio-$aio_commit
if [ ! -f "$aio/manifest.txt" ]; then
    fetch "$aio_repo/archive/$aio_commit.tar.gz" "$cache/aio-$aio_commit.tar.gz"
    rm -rf "$aio"
    mkdir -p "$aio"
    tar -xzf "$cache/aio-$aio_commit.tar.gz" -C "$aio" --strip-components 1 || die "plutonium-mac-aio's archive is damaged"
fi

# Wine's source: the CrossOver source that the manifest names, with plutonium-mac-aio's patches, in order, and then
# the one patch of this build's own, mac-videos.patch beside this script, which says why.
cx_name=$(awk '$1 ~ /^crossover-sources-/ { print $1; exit }' "$aio/manifest.txt")
[ -n "$cx_name" ] || die "plutonium-mac-aio's manifest.txt names no CrossOver source"
manifest "$cx_name"
cx_url=$url cx_sha=$sha
fetch "$cx_url" "$cache/$cx_name" "$cx_sha"
own=$repo/launcher/mac-videos.patch
wine=$work/wine
from="$cx_sha $aio_commit $(shasum -a 256 "$own" | cut -d ' ' -f 1)"
if [ "$(cat "$wine/.from" 2>/dev/null || true)" != "$from" ]; then
    say "unpacking Wine's source, and applying plutonium-mac-aio's patches and this build's own"
    rm -rf "$wine" "$work/sources"
    tar -xzf "$cache/$cx_name" -C "$work" sources/wine || die "$cx_name is damaged"
    mv "$work/sources/wine" "$wine"
    rmdir "$work/sources"
    git -C "$wine" init -q
    for patch in "$aio"/patches/wine/0*.patch "$own"; do
        git -C "$wine" apply --whitespace=nowarn "$patch" || die "$(basename "$patch") does not apply"
    done
    echo "$from" > "$wine/.from"
    rm -rf "$work/obj"
fi

# GStreamer: its headers from the package for developers, and the wrapper's libraries.
gst=$work/gstreamer
if [ ! -f "$gst/.done" ]; then
    fetch "$gst_url" "$cache/$gst_pkg" "$gst_sha"
    manifest Sikarugir-Template.tar.xz
    fetch "$url" "$cache/Sikarugir-Template.tar.xz" "$sha"
    say "unpacking GStreamer's headers, and the wrapper's GStreamer"
    rm -rf "$gst"
    mkdir -p "$gst/pkg" "$gst/tpl" "$gst/lib"
    # The package has a package of its own for each part of GStreamer, each with the headers of that part.
    # glibconfig.h, which differs between Intel and Apple Silicon, is apart from GLib's other headers.
    pkgutil --expand-full "$cache/$gst_pkg" "$gst/pkg/x" > /dev/null || die "$gst_pkg is damaged"
    for inc in "$gst"/pkg/x/*.pkg/Payload/include; do
        ditto "$inc" "$gst/include"
    done
    glibconfig=$(find "$gst/pkg/x" -type d -path '*/Payload/lib/glib-2.0/include' | head -1)
    [ -f "$gst/include/gstreamer-1.0/gst/gst.h" ] && [ -f "$gst/include/glib-2.0/glib.h" ] && [ -n "$glibconfig" ] ||
        die "$gst_pkg has not the headers of GStreamer and GLib where the build looks for them"
    ditto "$glibconfig" "$gst/include/glibconfig"
    rm -rf "$gst/pkg"
    tar -xJf "$cache/Sikarugir-Template.tar.xz" -C "$gst/tpl" || die "Sikarugir-Template.tar.xz is damaged"
    libs=$(find "$gst/tpl" -type d -path '*/GStreamer.framework/Versions/1.0/lib' | head -1)
    [ -n "$libs" ] || die "the wrapper's template has no GStreamer"
    cp -a "$libs"/*.dylib "$gst/lib/"
    rm -rf "$gst/tpl"
    touch "$gst/.done"
fi

# Wine's build, as plutonium-mac-aio's build.sh configures it for its ntdll alone (build_legacy_ntdll), with
# GStreamer. The files' paths in the module name /build instead of this folder.
obj=$work/obj
export SDKROOT=$sdk MACOSX_DEPLOYMENT_TARGET=15.0 CC='clang -arch x86_64' CXX='clang++ -arch x86_64' ac_cv_func_pipe2=no
export PATH="$brew/opt/bison/bin:$brew/opt/flex/bin:$brew/bin:$PATH"
map="-ffile-prefix-map=$work=/build"
if [ ! -f "$obj/Makefile" ]; then
    say "configuring Wine"
    mkdir -p "$obj"
    (cd "$obj" && "$wine/configure" --host=x86_64-apple-darwin24 --enable-archs=i386,x86_64 --prefix=/ \
        --disable-tests --without-x --without-wayland --with-gstreamer --without-ffmpeg \
        --without-freetype --without-gnutls --without-vulkan --without-sdl --without-oss --without-alsa \
        --without-pulse --without-sane --without-usb --without-v4l2 --without-pcap \
        --without-capi --without-opencl --without-cups \
        CFLAGS="-g -O2 $map" \
        GSTREAMER_CFLAGS="-I$gst/include/gstreamer-1.0 -I$gst/include/glib-2.0 -I$gst/include/glibconfig -I$gst/include" \
        GSTREAMER_LIBS="-L$gst/lib -lgstreamer-1.0 -lgstvideo-1.0 -lgstaudio-1.0 -lgsttag-1.0 -lgstbase-1.0 -lgobject-2.0 -lglib-2.0" \
        > configure.log 2>&1) || die "Wine's configure failed: see $obj/configure.log"
fi
grep -q '^dlls/winegstreamer/winegstreamer\.so:' "$obj/Makefile" ||
    die "Wine's configure found no GStreamer: see $obj/configure.log"
say "building Wine's GStreamer module (log: $obj/make.log)"
dll=dlls/winegstreamer/x86_64-windows/winegstreamer.dll so=dlls/winegstreamer/winegstreamer.so
make -C "$obj" -j"$(sysctl -n hw.ncpu)" x86_64_CFLAGS="-g -O2 $map" "$dll" "$so" > "$obj/make.log" 2>&1 ||
    die "Wine's build failed: see $obj/make.log"

# The archive: the module, as Wine's own folders have it, with no debug information, the Mac's half signed for this
# Mac and any other (ad hoc), and what it is and where its source is.
pack=$work/pack
rm -rf "$pack"
mkdir -p "$pack/x86_64-windows" "$pack/x86_64-unix"
x86_64-w64-mingw32-strip --strip-debug -o "$pack/x86_64-windows/winegstreamer.dll" "$obj/$dll"
strip -S -o "$pack/x86_64-unix/winegstreamer.so" "$obj/$so"
codesign -fs - "$pack/x86_64-unix/winegstreamer.so" 2> /dev/null || die "the module could not be signed"
cp "$wine/COPYING.LIB" "$pack/"
cat > "$pack/README.txt" << EOF
Wine's GStreamer module (winegstreamer), for the Wine of plutonium-mac-aio, which is built without it. Zombies
Launcher installs it on a Mac and registers it in that Wine's prefix, for the videos of Black Ops III.

It is Wine's code, under the GNU Lesser General Public License (COPYING.LIB), built by launcher/mac-videos.sh of
https://github.com/gimme/zombies-hub from:
  - CodeWeavers' CrossOver source, $cx_url (SHA-256 $cx_sha)
  - with the patches of plutonium-mac-aio, $aio_repo at $aio_commit (patches/wine)
  - and with launcher/mac-videos.patch of zombies-hub, which says what it changes
  - against GStreamer $gst_version
EOF
if grep -r -l -a -F -e "$HOME/" -e "$work" "$pack" > /dev/null; then
    die "the module names this Mac's folders: $(grep -r -l -a -F -e "$HOME/" -e "$work" "$pack" | head -3)"
fi
COPYFILE_DISABLE=1 tar -czf "$out.part" --uid 0 --gid 0 --uname root --gname wheel -C "$pack" . && mv -f "$out.part" "$out" ||
    die "could not write $out"
say "$out ($(du -h "$out" | cut -f 1))"
echo "SHA-256 $(shasum -a 256 "$out" | cut -d ' ' -f 1)"
