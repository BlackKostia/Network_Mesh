#!/bin/sh
# Makes the RPM package for Fedora and openSUSE: build.sh <program> <version> <output.rpm>
# The files and the steps of installing are those of the Debian package.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
program=$(realpath "$1")
top=$(mktemp -d)
trap 'rm -rf "$top"' EXIT
body() { sed '1,/^set -e$/d' "$here/../deb/$1"; }
cat > "$top/network-mesh.spec" <<EOT
Name: network-mesh
Version: $2
Release: 1
Summary: Manager of Tailscale, WireGuard, OpenVPN and ZeroTier networks
License: GPL-3.0-only
URL: https://github.com/BlackKostia/Network_Mesh
Requires: (iproute or iproute2), /usr/bin/pkill
Recommends: polkit, pkexec, iptables, libayatana-appindicator-gtk3, libayatana-appindicator3-1
%global __strip /bin/true
%global debug_package %{nil}
%global _build_id_links none

%description
Keeps several Tailscale or Headscale networks connected at the same time,
turns WireGuard, OpenVPN and ZeroTier connections on and off and changes
them, and builds bridges between any networks of this computer.

%install
install -Dm755 "$program" "%{buildroot}/usr/bin/network-mesh"
install -Dm644 "$here/../deb/network-mesh.desktop" -t "%{buildroot}/usr/share/applications"
install -Dm644 "$here/../deb/network-mesh.policy" "%{buildroot}/usr/share/polkit-1/actions/net.network-mesh.policy"
install -Dm644 "$here/../../icons/app.png" "%{buildroot}/usr/share/icons/hicolor/256x256/apps/network-mesh.png"
install -Dm644 "$here/../../icons/app.svg" "%{buildroot}/usr/share/icons/hicolor/scalable/apps/network-mesh.svg"
install -Dm644 "$here/../../LICENSE" -t "%{buildroot}/usr/share/licenses/network-mesh"

%files
/usr/bin/network-mesh
/usr/share/applications/network-mesh.desktop
/usr/share/polkit-1/actions/net.network-mesh.policy
/usr/share/icons/hicolor/256x256/apps/network-mesh.png
/usr/share/icons/hicolor/scalable/apps/network-mesh.svg
%license /usr/share/licenses/network-mesh/LICENSE

%post
set -- configure
$(body postinst)
%preun
[ "\$1" = 0 ] || exit 0 # an update
set -- remove
$(body prerm)
EOT
rpmbuild -bb --quiet --target x86_64 --define "_topdir $top" --define "_rpmdir $top/out" "$top/network-mesh.spec"
cp "$top"/out/x86_64/network-mesh-*.rpm "$3"
