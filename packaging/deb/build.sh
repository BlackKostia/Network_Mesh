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

install -Dm755 "$1" "$root/usr/bin/tailscale-many"
install -Dm644 "$here/tailscale-many.desktop" -t "$root/usr/share/applications"
install -Dm644 "$here/tailscale-many.policy" "$root/usr/share/polkit-1/actions/net.tailscale-many.policy"
install -Dm644 "$here/../../icons/app.png" "$root/usr/share/icons/hicolor/256x256/apps/tailscale-many.png"
install -Dm644 "$here/../../icons/app.svg" "$root/usr/share/icons/hicolor/scalable/apps/tailscale-many.svg"
install -Dm644 "$here/../../README.md" -t "$root/usr/share/doc/tailscale-many"
install -d "$root/DEBIAN"
install -m755 "$here/prerm" "$here/postinst" "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<EOT
Package: tailscale-many
Version: $2
Architecture: $arch
Maintainer: Tailscale Many <noreply@localhost>
Installed-Size: $(du -sk "$root/usr" | cut -f1)
Section: net
Priority: optional
Depends: libc6 (>= $libc), libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0, iproute2, procps
Recommends: pkexec | policykit-1, iptables, libayatana-appindicator3-1
Description: several Tailscale networks at once, with bridges between them
 Keeps several Tailscale or Headscale networks connected at the same time,
 opens their devices through a local proxy or local ports, and builds bridges
 between them and the other networks of this computer.
EOT
(cd "$root" && find usr -type f -print0 | sort -z | xargs -0 md5sum > DEBIAN/md5sums)
dpkg-deb --root-owner-group -Zxz --build "$root" "$3" >/dev/null
