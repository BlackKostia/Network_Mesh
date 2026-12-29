#!/bin/sh
# open: the television opens connections anew. ways: prints where their packets
# came out in three seconds, "direct" and "vpn" with the kinds.
d=$(dirname "$0")
case $1 in
serve) : > /tmp/wrt/wan.txt; setsid tcpdump -v -l -n -i wan0 'dst port 9000 and dst host 198.51.100.1 and tcp' >>/tmp/wrt/wan.txt 2>/dev/null </dev/null &
	setsid python3 "$d/stream.py" serve >/tmp/wrt/stream.log 2>&1 </dev/null &
	nft -f - <<X
table inet lab { chain c { type filter hook prerouting priority -300;
iifname wan0 ip daddr 198.51.100.1 tcp dport 9000 tcp flags & rst == rst ip ttl 64 ip length 40 counter return comment "reset of the router"
iifname wan0 ip daddr 198.51.100.1 tcp dport 9000 tcp flags & rst == rst counter comment "other reset"
$(for i in wan0 wg0; do echo "iifname $i ip daddr 198.51.100.1 tcp dport 9000 counter comment \"$i tcp\""; echo "iifname $i ip daddr 198.51.100.1 udp dport 9000 counter comment \"$i udp\""; echo "iifname $i ip6 daddr 2001:db8:ffff::1 tcp dport 9000 counter comment \"$i tcp6\""; done)
iifname wan0 tcp dport 9000 return
iifname wan0 ip6 saddr 2001:db8:2::/48 ip6 daddr 2001:db8:ffff::/64 counter comment "six"
iifname wan0 ip daddr 198.51.100.1 tcp dport 9001 counter comment "quiet"
}
}
X
;;
open) pkill -f 'stream.py keep'; setsid ip netns exec tv python3 "$d/stream.py" keep >/tmp/wrt/keep.log 2>&1 </dev/null & sleep 3;;
six) c() { nft list table inet lab | sed -n 's/.*packets \([0-9]*\) .*comment "six".*/\1/p'; }
	a=$(c); w=$(ip netns exec tv python3 "$d/six.py"); [ "$(c)" != "$a" ] && echo out || echo "shut$w";;
quiet) pkill -f 'stream.py'; sleep 1; rm -f /tmp/wrt/poke; setsid python3 "$d/quiet.py" serve >/tmp/wrt/quiet.log 2>&1 </dev/null & sleep 1
	setsid ip netns exec tv python3 "$d/quiet.py" keep >>/tmp/wrt/quiet.log 2>&1 </dev/null & sleep 2;;
poke) c() { nft list table inet lab | sed -n 's/.*packets \([0-9]*\) .*comment "quiet".*/\1/p'; }
	a=$(c); touch /tmp/wrt/poke; sleep 4; [ "$(c)" != "$a" ] && echo out || echo shut; pkill -f quiet.py;;
close) pkill -f 'stream.py keep'; true;;
ways) echo "LOOK $(date +%T.%N)" >> /tmp/wrt/wan.txt; nft reset counters >/dev/null 2>&1; nft reset rules table inet lab >/dev/null 2>&1; a=$(nft list table inet lab); sleep 3; b=$(nft list table inet lab)
	for i in "wan0 tcp" "wan0 udp" "wan0 tcp6" "wg0 tcp" "wg0 udp" "wg0 tcp6"; do
		x=$(echo "$a" | sed -n "s/.*packets \([0-9]*\) .*comment \"$i\".*/\1/p"); y=$(echo "$b" | sed -n "s/.*packets \([0-9]*\) .*comment \"$i\".*/\1/p")
		[ "$x" = "$y" ] || printf '%s ' "$(echo $i | tr ' ' :)"
	done | tee /tmp/wrt/last; echo "MARK $(date +%T) $(cat /tmp/wrt/last)" >> /tmp/wrt/wan.txt
	ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@192.168.1.1 'echo "== $(date +%T)"; grep -E "tcp .*dport=9000" /proc/net/nf_conntrack' >> /tmp/wrt/odd.log </dev/null 2>&1;;
esac
