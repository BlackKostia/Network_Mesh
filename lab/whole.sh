#!/bin/bash
# The installed program makes the Wi-Fi network as root and takes it back.
set -x
U=a7e4c0de-6e65-4d65-8073-686f6d650001
install -m755 "$1" /usr/bin/network-mesh
umask 077; mkdir -p /etc/wireguard; K=$(wg genkey); P=$(wg genkey | wg pubkey)
printf '[Interface]\nPrivateKey = %s\nAddress = 10.88.0.2/32\nTable = off\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = 192.0.2.1:51820\n' "$K" "$P" > /etc/wireguard/nm-lab.conf
printf '[connection]\nid=Network_Mesh Wi-Fi\nuuid=%s\ntype=wifi\ninterface-name=wlan0\nautoconnect=false\n[wifi]\nmode=ap\nband=bg\nssid=Lab\n[wifi-security]\nkey-mgmt=wpa-psk\nproto=rsn;\npairwise=ccmp;\ngroup=ccmp;\npsk=12345678\n[ipv4]\nmethod=shared\naddress1=192.168.177.1/24\n[ipv6]\nmethod=disabled\n' $U > /etc/NetworkManager/system-connections/nm.nmconnection
umask 022
bad=0; no() { echo "WRONG: $*"; bad=1; }
nmcli connection reload; echo 0 > /proc/sys/net/ipv4/ip_forward
up() { nmcli -g GENERAL.STATE connection show $U 2>/dev/null | grep -q activated; }
network-mesh helper home set wg:nm-lab wlan0 && no "without the VPN"
up && no "started without the VPN"
wg-quick up nm-lab
network-mesh helper home set wg:nm-lab lo && no "lo is no Wi-Fi"
network-mesh helper home set wg:nm-lab wlan0 || no "it does not work"
up || no "not up"
[ "$(nmcli -g connection.autoconnect connection show $U)" = yes ] || no autoconnect
[ "$(nmcli -s -g 802-11-wireless-security.psk connection show $U)" = 12345678 ] || no "the password is lost"
systemctl is-active network-mesh-home || no service
sleep 3; cat /run/network-mesh-home/state.json; cat /etc/network-mesh/home.json; nft list table ip network_mesh_home; [ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] || no "NetworkManager"
nft list table ip network_mesh_home | grep -q 'iifname "eth0" ct state new drop' || no "the computer has become a router"
systemctl restart NetworkManager; sleep 8; up || no "not up again"
network-mesh helper home off || no off
nmcli connection show $U && no "the network is left"
[ "$(cat /proc/sys/net/ipv4/ip_forward)" = 0 ] || no "forwarding is left"
nft list table ip network_mesh_home && no "the table is left"
ls /etc/network-mesh /etc/systemd/system/network-mesh-home.service
exit $bad
