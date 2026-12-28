#!/bin/bash
# Runs a command as root with a network and a NetworkManager of its own, so that
# VPNs that take the whole internet do not cut this machine off.
set -e
systemctl stop NetworkManager 2>/dev/null || true
ip netns add nmbox
ip -n nmbox link set lo up
exec ip netns exec nmbox unshare -m bash -c '
mount -t tmpfs none /run
mkdir -p /run/dbus /run/NetworkManager /run/netplan
printf "[main]\ndns=none\n[keyfile]\nunmanaged-devices=interface-name:lab*;interface-name:nmlab*;interface-name:veth*;interface-name:eth*\n" > /tmp/nm.conf
rm -f /etc/NetworkManager/conf.d/* /usr/lib/NetworkManager/conf.d/10-globally-managed-devices.conf
dbus-daemon --system --fork
NetworkManager --config=/tmp/nm.conf --log-level=INFO > /tmp/nm.log 2>&1; mkdir -p /dev/net; [ -e /dev/net/tun ] || mknod /dev/net/tun c 10 200; sleep 3
# OpenVPN in NetworkManager wants a usual connection under it.
[ -z "$BOX_NET" ] || { nmcli connection add type dummy ifname usual0 con-name usual ipv4.method manual ipv4.addresses 198.51.100.5/24 ipv4.gateway 198.51.100.1 ipv6.method disabled; nmcli connection up usual; ip route; }
nmcli general status
"$@"' box "$@"
