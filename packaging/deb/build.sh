#!/bin/sh
# Makes the Debian package: build.sh <program> <version> <output.deb>
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
chmod 755 "$root"
arch=$(dpkg --print-architecture)
# The oldest C library that the program runs with.
libc=$(objdump -T "$1" | grep -oP 'GLIBC_\K[0-9.]+' | sort -uV | tail -1)

install -Dm755 "$1" "$root/usr/bin/network-mesh"
# The first name of the program. SSH settings and services of users may have it.
ln -s network-mesh "$root/usr/bin/tailscale-many"
install -Dm755 "$here/restore-internet" "$root/usr/bin/netmost-restore-internet"
install -Dm644 "$here/network-mesh.desktop" "$here/netmost-restore-internet.desktop" -t "$root/usr/share/applications"
install -Dm644 "$here/network-mesh.policy" "$root/usr/share/polkit-1/actions/net.network-mesh.policy"
# No SVG: a desktop would prefer it, and show nothing if it cannot draw it.
install -Dm644 "$here/../../icons/app.png" "$root/usr/share/icons/hicolor/256x256/apps/network-mesh.png"
install -Dm644 "$here/apparmor" "$root/usr/share/network-mesh/apparmor"
install -Dm644 "$here/../../README.md" "$here/../../README.uk.md" "$here/../../DESIGN.md" "$here/../../DESIGN.uk.md" -t "$root/usr/share/doc/network-mesh"
install -d "$root/DEBIAN"
install -m755 "$here/prerm" "$here/postinst" "$here/postrm" "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<EOT
Package: network-mesh
Version: $2
Architecture: $arch
Maintainer: Недбайло Костянтин Геннадійович <ChessPlayerSedoy@gmail.com>
Homepage: https://github.com/BlackKostia/Network_Mesh
Installed-Size: $(du -sk "$root/usr" | cut -f1)
Section: net
Priority: optional
Depends: libc6 (>= $libc), libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0, iproute2, procps
Conflicts: tailscale-many
Replaces: tailscale-many
Provides: tailscale-many
Recommends: pkexec | policykit-1, iptables, nftables, iputils-ping | inetutils-ping, libayatana-appindicator3-1
Description: manager of Tailscale, WireGuard, OpenVPN, ZeroTier and NetBird networks
 Keeps several Tailscale or Headscale networks connected at the same time,
 turns WireGuard, OpenVPN, ZeroTier and NetBird connections on and off and changes
 them, and builds bridges between any networks of this computer.
EOT
(cd "$root" && find usr -type f -print0 | sort -z | xargs -0 md5sum > DEBIAN/md5sums)
dpkg-deb --root-owner-group -Zxz --build "$root" "$3" >/dev/null
