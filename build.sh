#!/bin/sh
# Builds everything into dist/. Runs on Linux and needs Go, the Wails CLI
# (go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4) and, for the
# Linux window, libgtk-3-dev and libwebkit2gtk-4.1-dev. The installers need
# dpkg-deb, rpmbuild (package rpm) and makensis 3.12 or later, see
# packaging/windows/nsis.sh.
set -eu
cd "$(dirname "$0")"
# CHECK_KEY makes a build for the checks, which also takes updates signed with that
# key. A release must not have it.
check=${CHECK_KEY:+-X network-mesh/internal/update.checkKey=$CHECK_KEY}
# An installer takes parts of the NSIS that makes it.
nsis=$(makensis -VERSION)
[ "$(printf '%s\n' v3.12 "$nsis" | sort -V | head -n1)" = v3.12 ] || { echo "makensis $nsis is too old, see packaging/windows/nsis.sh" >&2; exit 1; }
rm -rf dist build/bin
mkdir -p dist
wails build -s -skipbindings -tags webkit2_41 -ldflags "$check" -platform linux/amd64 -o network-mesh
wails build -s -skipbindings -ldflags "$check" -platform windows/amd64 -o network-mesh.exe
cp build/bin/network-mesh build/bin/network-mesh.exe dist/
version=$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' wails.json)
# "Restore the internet", for when the program itself is broken.
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --out rescue/rsrc --manifest gui --icon build/windows/icon.ico \
  --product-version "$version" --file-version "$version" --product-name Netmost --file-description "Netmost: restore the internet" \
  --copyright "Недбайло Костянтин Геннадійович, GNU GPL v3" --original-filename restore-internet.exe
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o dist/restore-internet.exe ./rescue
rm -f rescue/rsrc_windows_*.syso
packaging/deb/build.sh dist/network-mesh "$version" "dist/network-mesh_${version}_amd64.deb"
packaging/rpm/build.sh "dist/network-mesh_${version}_amd64.deb" "$version" "dist/network-mesh-$version-1.x86_64.rpm"
wails=$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v2)
makensis -V2 -INPUTCHARSET UTF8 -DVERSION="$version" -DPROGRAM="$PWD/dist/network-mesh.exe" -DRESCUE="$PWD/dist/restore-internet.exe" \
  -DWEBVIEW="$wails/internal/webview2runtime/MicrosoftEdgeWebview2Setup.exe" \
  -DOUT="$PWD/dist/network-mesh-setup-$version.exe" packaging/windows/installer.nsi
# Without a window: static, for servers and for the "serve" and "nc" commands.
for t in linux/amd64/ linux/arm64/ windows/amd64/.exe; do
  os=${t%%/*}; rest=${t#*/}; arch=${rest%%/*}; ext=${rest#*/}
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -tags headless -ldflags "-s -w" \
    -o "dist/network-mesh-cli-$os-$arch$ext" .
done
ls -l dist
