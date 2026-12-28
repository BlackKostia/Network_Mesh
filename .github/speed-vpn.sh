ns="ip netns exec"
for n in t p v; do ip netns add $n; ip -n $n link set lo up; done
ip link add e0 netns t type veth peer name e0 netns p; ip link add e1 netns p type veth peer name e1 netns v
ip -n t addr add 10.1.0.2/24 dev e0; ip -n p addr add 10.1.0.1/24 dev e0; ip -n p addr add 10.2.0.1/24 dev e1; ip -n v addr add 10.2.0.2/24 dev e1
for x in "t e0" "p e0" "p e1" "v e1"; do set -- $x; ip -n $1 link set $2 up; $ns $1 ethtool -K $2 tso off gso off gro off; done
wg genkey > /tmp/a; wg genkey > /tmp/b
ip -n p link add wg0 type wireguard; ip -n v link add wg0 type wireguard
$ns p wg set wg0 private-key /tmp/a listen-port 1000 peer $(wg pubkey < /tmp/b) allowed-ips 0.0.0.0/0 endpoint 10.2.0.2:1000
$ns v wg set wg0 private-key /tmp/b listen-port 1000 peer $(wg pubkey < /tmp/a) allowed-ips 0.0.0.0/0
ip -n p addr add 10.3.0.1/24 dev wg0; ip -n v addr add 10.3.0.2/24 dev wg0; ip -n p link set wg0 up mtu 1420; ip -n v link set wg0 up mtu 1420
$ns p sysctl -qw net.ipv4.ip_forward=1; $ns p iptables -t nat -A POSTROUTING -o wg0 -j MASQUERADE; $ns p iptables -t mangle -A FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
$ns p iptables -t nat -A POSTROUTING -o e1 -j MASQUERADE; ip -n t route add default via 10.1.0.1
$ns v python3 $GITHUB_WORKSPACE/.github/pace.py serve & sleep 1
cpu(){ awk '/^cpu /{print $2+$3+$4+$6+$7+$8+$9}' /proc/stat; }
run(){ for r in 100 500; do echo "RESULT $1 | $($ns t python3 $GITHUB_WORKSPACE/.github/pace.py get $2 $r 6)"; done; }
run "same machine, no VPN" 10.2.0.2
run "same machine, WireGuard (both ends' encryption counted)" 10.3.0.2
kill %1
