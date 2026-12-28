#!/bin/sh
# Makes the RPM package for Fedora and openSUSE from the Debian one, with the
# same files and steps of installing: build.sh <package.deb> <version> <output.rpm>
set -eu
deb=$(realpath "$1")
top=$(mktemp -d)
trap 'rm -rf "$top"' EXIT
dpkg-deb -R "$deb" "$top/deb"
body() { sed '1,/^set -e$/d' "$top/deb/DEBIAN/$1"; }
cat > "$top/network-mesh.spec" <<EOT
Name: network-mesh
Version: $2
Release: 1
Summary: Manager of Tailscale, WireGuard, OpenVPN, ZeroTier and NetBird networks
License: GPL-3.0-only
URL: https://github.com/BlackKostia/Network_Mesh
Requires: (iproute or iproute2), /usr/bin/pkill
Recommends: polkit, pkexec, iptables, nftables, iputils, libayatana-appindicator-gtk3, libayatana-appindicator3-1
%global __strip /bin/true
%global debug_package %{nil}
%global _build_id_links none

%description
Keeps several Tailscale or Headscale networks connected at the same time,
turns WireGuard, OpenVPN, ZeroTier and NetBird connections on and off and changes
them, and builds bridges between any networks of this computer.

%install
cp -a "$top/deb/usr" "%{buildroot}/"

%files
$(cd "$top/deb" && find usr ! -type d -printf '/%p\n')

%post
set -- configure
$(body postinst)
%preun
[ "\$1" = 0 ] || exit 0 # an update
set -- remove
$(body prerm)
%postun
[ "\$1" = 0 ] || exit 0 # an update
set -- purge # rpm has no removal that keeps something
$(body postrm)
EOT
rpmbuild -bb --quiet --target x86_64 --define "_topdir $top" --define "_rpmdir $top/out" "$top/network-mesh.spec"
cp "$top"/out/x86_64/network-mesh-*.rpm "$3"
