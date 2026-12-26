#!/bin/sh
# Builds the Go part for every processor into app/src/main/jniLibs. Needs Go and
# the Android NDK in ANDROID_NDK_HOME. ABIS chooses the processors. CHECK_KEY and
# CHECK_URL make a build for the checks, which takes updates with that key from
# there. Never publish it.
set -eu
cd "$(dirname "$0")"
here=$(pwd)
bin=$(echo "$ANDROID_NDK_HOME"/toolchains/llvm/prebuilt/*/bin)
api=26
check=${CHECK_KEY:+-X network-mesh/internal/update.checkKey=$CHECK_KEY -X network-mesh/internal/update.latestURL=$CHECK_URL}
for abi in ${ABIS:-arm64-v8a armeabi-v7a x86_64}; do
  case $abi in
    arm64-v8a) arch=arm64 triple=aarch64-linux-android more="-DZT_ARCH_ARM_HAS_NEON -march=armv8-a+crypto" ;;
    armeabi-v7a) arch=arm triple=armv7a-linux-androideabi more="" ;;
    x86_64) arch=amd64 triple=x86_64-linux-android more="-msse4.1 -maes -mpclmul" ;;
  esac
  lib=$here/build/ztcore/$abi
  [ -f "$lib/libztcore.a" ] || ./zerotier.sh "$lib" "$bin/$triple$api-clang++" "$bin/llvm-ar" $more
  CGO_ENABLED=1 GOOS=android GOARCH=$arch GOARM=7 \
    CC=$bin/$triple$api-clang CXX=$bin/$triple$api-clang++ \
    CGO_CFLAGS="-O2 -I$here/build/zerotier/include" \
    CGO_LDFLAGS="-L$lib -lztcore -lc++_static -lc++abi -lm -Wl,--no-undefined -Wl,-z,max-page-size=16384" \
    go build -trimpath -tags zerotier -buildmode=c-shared -ldflags "-s -w $check" \
    -o "app/src/main/jniLibs/$abi/libmesh.so" ./core
done
ls -l app/src/main/jniLibs/*
