#!/bin/bash
# The published files. That of 0.27.0 is the one that is known to be blocked.
set -eu
mkdir -p "$1"
for v in 0.27.0 0.28.0 0.29.0; do gh release download v$v -p "*-android-arm64.apk" -O "$1/published-$v-arm64.apk"; done
gh release download v0.29.0 -p "*-android-arm32.apk" -O "$1/published-0.29.0-arm32.apk"
sha256sum "$1"/*
