#!/bin/bash
# The published files. That of 0.27.0 is the one that is known to be blocked.
set -eu
mkdir -p "$1"
for a in arm64 arm32; do gh release download v0.28.0 -p "*-android-$a.apk" -O "$1/published-0.28.0-$a.apk"; done
gh release download v0.27.0 -p "*-android-arm64.apk" -O "$1/published-0.27.0-arm64.apk"
sha256sum "$1"/*
