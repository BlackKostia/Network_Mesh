#!/bin/sh
# Builds everything into dist/. Runs on Linux and needs Go, the Wails CLI
# (go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4) and, for the
# Linux window, libgtk-3-dev and libwebkit2gtk-4.1-dev.
set -eu
cd "$(dirname "$0")"
rm -rf dist build/bin
mkdir -p dist
wails build -s -skipbindings -tags webkit2_41 -platform linux/amd64 -o tailscale-many
wails build -s -skipbindings -platform windows/amd64 -o tailscale-many.exe
cp build/bin/tailscale-many build/bin/tailscale-many.exe dist/
# Without a window: static, for servers and for the "serve" and "nc" commands.
for t in linux/amd64/ linux/arm64/ windows/amd64/.exe; do
  os=${t%%/*}; rest=${t#*/}; arch=${rest%%/*}; ext=${rest#*/}
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -tags headless -ldflags "-s -w" \
    -o "dist/tailscale-many-cli-$os-$arch$ext" .
done
ls -l dist
