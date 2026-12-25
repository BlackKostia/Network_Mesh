#!/bin/sh
# Builds everything into dist/. Runs on Linux and needs Go, the Wails CLI
# (go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4) and, for the
# Linux window, libgtk-3-dev and libwebkit2gtk-4.1-dev. The installers need
# dpkg-deb, rpmbuild (package rpm) and makensis (package nsis).
set -eu
cd "$(dirname "$0")"
# CHECK_KEY makes a build for the checks, which also takes updates signed with that
# key. A release must not have it.
check=${CHECK_KEY:+-X network-mesh/internal/update.checkKey=$CHECK_KEY}
rm -rf dist build/bin
mkdir -p dist
wails build -s -skipbindings -tags webkit2_41 -ldflags "$check" -platform linux/amd64 -o network-mesh
wails build -s -skipbindings -ldflags "$check" -platform windows/amd64 -o network-mesh.exe
cp build/bin/network-mesh build/bin/network-mesh.exe dist/
version=$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' wails.json)
packaging/deb/build.sh dist/network-mesh "$version" "dist/network-mesh_${version}_amd64.deb"
packaging/rpm/build.sh "dist/network-mesh_${version}_amd64.deb" "$version" "dist/network-mesh-$version-1.x86_64.rpm"
wails=$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v2)
makensis -V2 -INPUTCHARSET UTF8 -DVERSION="$version" -DPROGRAM="$PWD/dist/network-mesh.exe" \
  -DWEBVIEW="$wails/internal/webview2runtime/MicrosoftEdgeWebview2Setup.exe" \
  -DOUT="$PWD/dist/network-mesh-setup-$version.exe" packaging/windows/installer.nsi
# Without a window: static, for servers and for the "serve" and "nc" commands.
for t in linux/amd64/ linux/arm64/ windows/amd64/.exe; do
  os=${t%%/*}; rest=${t#*/}; arch=${rest%%/*}; ext=${rest#*/}
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -tags headless -ldflags "-s -w" \
    -o "dist/network-mesh-cli-$os-$arch$ext" .
done
ls -l dist
