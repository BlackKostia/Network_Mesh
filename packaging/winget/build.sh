#!/bin/sh
# Writes the manifests for winget: build.sh <version> <installer.exe> <output folder>
# The output has the folders that github.com/microsoft/winget-pkgs expects.
set -eu
version=$1
sum=$(sha256sum "$2" | cut -d' ' -f1 | tr a-f A-F)
id=BlackKostia.NetworkMesh
dir=$3/manifests/b/BlackKostia/NetworkMesh/$version
repo=https://github.com/BlackKostia/Network_Mesh
mkdir -p "$dir"
# Every file begins and ends in the same way.
manifest() {
  { echo "# yaml-language-server: \$schema=https://aka.ms/winget-manifest.$1.1.12.0.schema.json"
    echo "PackageIdentifier: $id"
    echo "PackageVersion: $version"
    cat
    echo "ManifestType: $1"
    echo "ManifestVersion: 1.12.0"; } > "$dir/$2"
}
manifest version "$id.yaml" <<EOT
DefaultLocale: en-US
EOT
# The key in "Programs" of Windows is still the first name of the program.
manifest installer "$id.installer.yaml" <<EOT
InstallerType: nullsoft
Scope: machine
MinimumOSVersion: 10.0.0.0
ElevationRequirement: elevatesSelf
UpgradeBehavior: install
ProductCode: TailscaleMany
Installers:
- Architecture: x64
  InstallerUrl: $repo/releases/download/v$version/network-mesh-setup-$version.exe
  InstallerSha256: $sum
EOT
manifest defaultLocale "$id.locale.en-US.yaml" <<EOT
PackageLocale: en-US
Publisher: Недбайло Костянтин Геннадійович
PublisherUrl: https://github.com/BlackKostia
PublisherSupportUrl: $repo/issues
Author: Недбайло Костянтин Геннадійович
PackageName: Network_Mesh
PackageUrl: $repo
License: GPL-3.0
LicenseUrl: $repo/blob/main/LICENSE
ShortDescription: Connects several Tailscale and Headscale networks at once, controls WireGuard, OpenVPN, ZeroTier and NetBird, and builds bridges between them.
Moniker: network-mesh
Tags:
- bridge
- headscale
- openvpn
- tailscale
- vpn
- wireguard
- zerotier
- netbird
ReleaseNotesUrl: $repo/releases/tag/v$version
EOT
manifest locale "$id.locale.uk-UA.yaml" <<EOT
PackageLocale: uk-UA
Publisher: Недбайло Костянтин Геннадійович
PackageName: Network_Mesh
License: GPL-3.0
ShortDescription: Тримає підключеними кілька мереж Tailscale і Headscale, керує WireGuard, OpenVPN, ZeroTier і NetBird та будує мости між ними.
EOT
echo "$dir"
