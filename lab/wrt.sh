#!/bin/bash
# A whole OpenWrt in a virtual machine, with a television, another device and a
# computer behind it and an "internet" with a WireGuard server in front.
# Run as root: wrt.sh VERSION
set -ex
V=$1; D=/tmp/wrt; L=$(cd "$(dirname "$0")" && pwd); mkdir -p $D; cd $D
[ -f img ] || { curl -sSfL https://downloads.openwrt.org/releases/$V/targets/x86/64/openwrt-$V-x86-64-generic-ext4-combined.img.gz | gunzip > img || [ -s img ]; }
systemctl stop dnsmasq 2>/dev/null || true
iptables -P FORWARD ACCEPT; sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1; sysctl -qw net.bridge.bridge-nf-call-iptables=0 net.bridge.bridge-nf-call-ip6tables=0 2>/dev/null || true
ip link add lab0 type bridge; ip link set lab0 up; ip addr add 192.168.1.250/24 dev lab0
ip tuntap add lan0 mode tap; ip link set lan0 master lab0 up
ip tuntap add wan0 mode tap; ip addr add 203.0.113.1/24 dev wan0; ip -6 addr add 2001:db8:1::1/64 dev wan0 nodad; ip link set wan0 up
iptables -t nat -A POSTROUTING -s 203.0.113.0/24 ! -d 203.0.113.0/24 -o "$(ip route show default | awk '{print $5; exit}')" -j MASQUERADE
ip -6 route add 2001:db8:2::/48 via 2001:db8:1::2; ip -6 route add unreachable 2000::/3 metric 9999; ip netns list
ip link add inet0 type dummy; ip addr add 198.51.100.1/32 dev inet0; ip -6 addr add 2001:db8:ffff::1/128 dev inet0 nodad; ip link set inet0 up
i=1; for n in tv pr pc; do
  ip netns add $n; ip link add v$n type veth peer name p$n; ip link set v$n master lab0 up; ip link set p$n netns $n name eth0
  ip netns exec $n sh -c "ip link set lo up; ip link set eth0 address 02:00:00:00:00:0$i up; sysctl -qw net.ipv6.conf.eth0.accept_ra=2"; i=$((i+1))
done
qemu-system-x86_64 -enable-kvm -m 256 -nographic -drive file=img,format=raw -netdev tap,id=a,ifname=lan0,script=no,downscript=no -device virtio-net,netdev=a,mac=02:00:00:00:01:01 \
  -netdev tap,id=b,ifname=wan0,script=no,downscript=no -device virtio-net,netdev=b,mac=02:00:00:00:01:02 > console.log 2>&1 < /dev/null &
S="ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -o LogLevel=ERROR root@192.168.1.1"
for i in $(seq 60); do $S true 2>/dev/null && break; sleep 2; done
ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/id_ed25519 <<< y || true
$S 'cat > /etc/dropbear/authorized_keys' < /root/.ssh/id_ed25519.pub
$S 'cat /etc/openwrt_release; printf "test\ntest\n" | passwd
uci set network.wan.proto=static; uci set network.wan.ipaddr=203.0.113.2; uci set network.wan.netmask=255.255.255.0; uci set network.wan.gateway=203.0.113.1; uci add_list network.wan.dns=8.8.8.8
uci set network.wan6.proto=static; uci set network.wan6.ip6addr=2001:db8:1::2/64; uci set network.lab6=route6; uci set network.lab6.interface=wan6; uci set network.lab6.target=2001:db8::/32; uci set network.lab6.gateway=2001:db8:1::1; uci set dhcp.lan.ra_default=2; uci set network.wan6.ip6prefix=2001:db8:2::/48
uci commit; /etc/init.d/network restart; /etc/init.d/odhcpd restart' || true
sleep 12
umask 077; for k in s c; do wg genkey > $k.key; wg pubkey < $k.key > $k.pub; done
printf '[Interface]\nPrivateKey = %s\nAddress = 10.2.0.2/32\nDNS = 10.2.0.1\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = 203.0.113.1:51820\n' "$(cat c.key)" "$(cat s.pub)" > client.conf
ip link add wg0 type wireguard; wg set wg0 private-key s.key listen-port 51820 peer "$(cat c.pub)" allowed-ips 10.2.0.2/32
ip addr add 10.2.0.1/24 dev wg0; ip link set wg0 up
setsid python3 $L/serve.py > serve.log 2>&1 < /dev/null &
sleep 2
for n in tv other pc; do [ -n "$(sh $L/lease.sh $n | tee /dev/stderr)" ]; done
for i in 1 2 3 4 5 6 7 8; do sleep 10; ip netns exec tv curl -s -m 5 "http://[2001:db8:ffff::1]:8080/" && break; ip netns exec tv ip -6 a; ip netns exec tv ip -6 r; $S "logread | grep odhcpd | tail -5; ip -6 a show br-lan"; [ $i != 3 ] || $S "/etc/init.d/odhcpd restart"; done; sleep 5; echo "IPv6 of the television: $(ip netns exec tv curl -s -m 5 "http://[2001:db8:ffff::1]:8080/")"
$S 'ip -4 r; ip -6 r; uci show network; nslookup downloads.openwrt.org; (command -v apk && apk update || opkg update) 2>&1 | tail -30; date'
sh $L/stream.sh serve; sleep 1; cat stream.log
$S 'uci set firewall.@defaults[0].flow_offloading=1; uci commit firewall; fw4 reload; nft list flowtables; uname -r'
