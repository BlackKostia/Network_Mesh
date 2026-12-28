#!/bin/sh
# Prints vpn or direct, "dns" if the names came through the VPN, and "SIX" if
# the device got out over IPv6.
n=tv; [ "$1" = other ] && n=pr
case $1 in break) ip link set wg0 down; exit;; mend) ip link set wg0 up; exit;; esac
six=$(ip netns exec $n curl -s -m 2 'http://[2001:db8:ffff::1]:8080/')
a=$(ip netns exec $n curl -s -m 3 http://198.51.100.1:8080/)
[ "$1" = other ] && six=
case "$a" in 10.2.0.2) a=vpn;; "") a=;; *) a=direct; six=;; esac
: > /tmp/wrt/dns.log
[ -z "$a" ] || ip netns exec $n python3 -c 'import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.settimeout(1.5);s.sendto(b"\x12\x34\x01\0\0\x01\0\0\0\0\0\0\x04test\x07example\0\0\x01\0\x01",("192.168.1.1",53))
try: s.recv(500)
except Exception: pass'
sleep .3; grep -q 10.2.0.2 /tmp/wrt/dns.log && a="$a dns"
echo $a ${six:+SIX}
