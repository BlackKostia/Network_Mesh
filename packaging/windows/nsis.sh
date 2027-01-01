#!/bin/sh
# Puts NSIS into a folder: nsis.sh <folder>. The compiler is Bin/makensis in it.
#
# An installer is as new as the NSIS that makes it, and Ubuntu 24.04 has an old
# one. Needs curl, g++, python3, scons and zlib1g-dev.
set -eu
version=3.13
out=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
get() {
    curl -fsSL --retry 5 --retry-all-errors --proto '=https' --proto-redir '=https' -o "$work/$1" \
        "https://downloads.sourceforge.net/project/nsis/NSIS%203/$version/$1"
    echo "$2  $work/$1" | sha256sum -c - >/dev/null
}
# The parts for Windows, as NSIS publishes them, and the compiler for this system.
get nsis-$version.zip ba63dffc4410ee89193e1cb5a41989991bd77c61068da17e3156d136b7b0b3d8
get nsis-$version-src.tar.bz2 a8ffe024602d46b6d766f9e1ce30c324ad2a24daeacd3efc2642d436a0c157ac
python3 -I -m zipfile -e "$work/nsis-$version.zip" "$work"
tar -xf "$work/nsis-$version-src.tar.bz2" -C "$work"
mkdir -p "$out"
cp -R "$work/nsis-$version/." "$out/"
(cd "$work/nsis-$version-src" && scons -s SKIPSTUBS=all SKIPPLUGINS=all SKIPUTILS=all SKIPMISC=all \
    VERSION=$version NSIS_CONFIG_CONST_DATA_PATH=no PREFIX="$(realpath "$out")/Bin" install-compiler >/dev/null)
"$out/Bin/makensis" -VERSION
