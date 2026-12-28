#!/bin/bash
# Experiment: two WireGuard networks with the same settings in NetworkManager.
cd "$(mktemp -d)"
# Ubuntu Server leaves all adapters to networkd. A desktop does not.
printf '[keyfile]\nunmanaged-devices=interface-name:e*;interface-name:lab*;interface-name:docker*;interface-name:br*\n' > /etc/NetworkManager/conf.d/10-globally-managed-devices.conf
systemctl restart NetworkManager; sleep 3
nmcli general status; nmcli --version; uname -r
for k in c s1 s2; do (umask 077; wg genkey > $k); wg pubkey < $k > $k.pub; done
for i in 1 2; do n=s$i
 ip netns add $n; ip link add lab$i type veth peer name eth0 netns $n
 nmcli device set lab$i managed no 2>/dev/null
 ip addr add 198.51.10$i.1/24 dev lab$i; ip link set lab$i up
 ip -n $n addr add 198.51.10$i.2/24 dev eth0; ip -n $n link set eth0 up; ip -n $n link set lo up; ip -n $n route add default via 198.51.10$i.1
 ip -n $n link add wg0 type wireguard; ip netns exec $n wg set wg0 listen-port 51820 private-key $n peer $(cat c.pub) allowed-ips 10.8.0.2/32,10.8.0.3/32
 ip -n $n addr add 10.8.0.1/24 dev wg0; ip -n $n addr add 192.0.2.9/32 dev wg0; ip -n $n link set wg0 up
 mkdir -p w$i; echo "$n answers" > w$i/index.html; (cd w$i; ip netns exec $n python3 -m http.server 80 >/dev/null 2>&1 &)
done
sysctl -qw net.ipv4.ip_forward=1
conf(){ cat > $1.conf <<C
[Interface]
PrivateKey = $(cat c)
Address = $4
${5:+ListenPort = $5}
[Peer]
PublicKey = $(cat s$2.pub)
AllowedIPs = $3
Endpoint = 198.51.10$2.2:51820
C
}
get(){ curl -s -m 3 "$@" || echo "FAIL($?)"; }
look(){ for d in 10.8.0.1 192.0.2.9; do echo "  $d plain: $(get http://$d/) | a: $(get --interface nma http://$d/) | b: $(get --interface nmb http://$d/)"; done
 echo "  github: $(curl -s -m 5 -o /dev/null -w '%{http_code}' https://api.github.com/zen)"; }
both(){ echo "=== $1"; conf nma 1 "$2" "$3" "$6"; conf nmb 2 "$4" "$5" "$6"
 for x in nma nmb; do nmcli connection import type wireguard file $x.conf | tail -1; nmcli connection modify $x connection.autoconnect no; nmcli connection down $x >/dev/null 2>&1
  [ -n "$7" ] && nmcli connection modify $x $7; done
 [ -n "$8" ] && nmcli connection modify nma $8
 for x in nma nmb; do timeout 30 nmcli --wait 15 connection up $x; echo "  up $x: $?"; wg show $x listen-port; wg show $x fwmark; done
 sleep 2; ip rule; ip route show table all | grep nm; look
 nmcli connection delete nma nmb >/dev/null; sleep 1; }
N=10.8.0.0/24; A=0.0.0.0/0
( timeout 170 bash -c "$(declare -p N A); $(declare -f conf get look both)
both 'same range, same address' $N 10.8.0.2/24 $N 10.8.0.2/24
both 'same range, address /32' $N 10.8.0.2/32 $N 10.8.0.2/32
both 'same port' $N 10.8.0.2/24 $N 10.8.0.2/24 51999
journalctl -u NetworkManager --since -20s --no-pager | grep -iE 'listen|port|wireguard|error' | tail -15
OFF='wireguard.peer-routes no wireguard.ip4-auto-default-route no wireguard.ip6-auto-default-route no ipv4.never-default yes ipv6.never-default yes ipv4.dns-priority 1200'
both 'both whole, both only' $A 10.8.0.2/32 $A 10.8.0.2/32 '' \"\$OFF\"
both 'a whole, b only' $A 10.8.0.2/32 $A 10.8.0.2/32 '' \"\$OFF\" 'wireguard.peer-routes yes wireguard.ip4-auto-default-route -1 ipv4.never-default no'
both 'a whole, b only, one mark' $A 10.8.0.2/32 $A 10.8.0.2/32 '' \"\$OFF wireguard.fwmark 51820\" 'wireguard.peer-routes yes wireguard.ip4-auto-default-route -1 ipv4.never-default no'
both 'both whole' $A 10.8.0.2/32 $A 10.8.0.2/32
" )
nmcli connection delete nma nmb >/dev/null 2>&1; true
