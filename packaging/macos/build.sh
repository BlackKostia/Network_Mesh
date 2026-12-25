#!/bin/sh
# Makes the installer for macOS, for Apple silicon and Intel alike:
# packaging/macos/build.sh [output.pkg]. Runs only on a Mac and needs Go, the
# Xcode command line tools and the Wails CLI.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../.."
version=$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' wails.json)
out=${1:-dist/network-mesh-$version-macos.pkg}
id=com.blackkostia.networkmesh
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT

# The oldest macOS that Go supports, so that the linker agrees with Info.plist.
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_CFLAGS="-mmacosx-version-min=13.0" CGO_LDFLAGS="-mmacosx-version-min=13.0"
rm -rf build/bin/*.app
# CHECK_KEY makes a build for the checks, which also takes updates signed with that
# key. A release must not have it.
check=${CHECK_KEY:+-X network-mesh/internal/update.checkKey=$CHECK_KEY}
wails build -s -skipbindings -ldflags "$check" -platform darwin/universal

app="$root/files/Applications/Network_Mesh.app"
mkdir -p "$root/files/Applications" "$(dirname "$out")"
mv build/bin/*.app "$app"
install -m755 "$here/uninstall.sh" "$app/Contents/Resources/"
# Without an identity of Apple, but Apple silicon runs nothing unsigned.
codesign --force --deep --sign - --identifier "$id" "$app"
codesign --verify --deep --strict "$app"

pkgbuild --analyze --root "$root/files" "$root/parts.plist" >/dev/null
# Always into Applications, not where another copy happens to be.
plutil -replace 0.BundleIsRelocatable -bool NO "$root/parts.plist"
plutil -replace 0.BundleIsVersionChecked -bool NO "$root/parts.plist"
pkgbuild --root "$root/files" --component-plist "$root/parts.plist" --identifier "$id" --version "$version" \
  --install-location / --ownership recommended --scripts "$here/scripts" "$root/program.pkg"
cat > "$root/distribution.xml" <<EOT
<?xml version="1.0" encoding="utf-8"?>
<installer-gui-script minSpecVersion="2">
  <title>Network_Mesh $version</title>
  <options customize="never" require-scripts="false" hostArchitectures="arm64,x86_64"/>
  <domains enable_localSystem="true" enable_currentUserHome="false" enable_anywhere="false"/>
  <volume-check><allowed-os-versions><os-version min="13.0"/></allowed-os-versions></volume-check>
  <choices-outline><line choice="program"/></choices-outline>
  <choice id="program" title="Network_Mesh"><pkg-ref id="$id"/></choice>
  <pkg-ref id="$id" version="$version">program.pkg</pkg-ref>
</installer-gui-script>
EOT
productbuild --distribution "$root/distribution.xml" --package-path "$root" "$out"
ls -l "$out"
