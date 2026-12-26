#!/bin/sh
# Builds and signs the app as in a release, with the key in $SIGNING_KEY:
# release.sh DIR. The Go part has to be built already (build-core.sh).
#
# Android takes an update only with the certificate of the installed app, so it
# comes from the key that signs everything else, always the same one.
set -eu
mkdir -p "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")/.."
version=$(sed -n 's/.*"productVersion": "\([0-9.]*\)".*/\1/p' wails.json)
(unset SIGNING_KEY; cd android; ./gradlew --no-daemon -q assembleRelease)
key=$(mktemp -d)
trap 'rm -r "$key"' EXIT
go run ./packaging/sign/release android "$key"
tools=$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)
for f in android/app/build/outputs/apk/release/*-unsigned.apk; do
  case $f in
    *arm64-v8a*) arch=arm64 abi=arm64-v8a ;;
    *armeabi-v7a*) arch=arm32 abi=armeabi-v7a ;;
    *x86_64*) arch=amd64 abi=x86_64 ;;
  esac
  [ -f android/app/src/main/jniLibs/$abi/libmesh.so ] || continue
  apk=$out/network-mesh-$version-android-$arch.apk
  "$tools/apksigner" sign --key "$key/key.pk8" --cert "$key/cert.pem" --v4-signing-enabled false --out "$apk" "$f"
  "$tools/apksigner" verify --print-certs "$apk" | grep 'certificate SHA-256'
done
