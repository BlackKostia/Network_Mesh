#!/bin/sh
# open: the television opens connections anew. ways: prints where their packets
# came out in three seconds, "direct" and "vpn" with the kinds.
d=$(dirname "$0")
case $1 in
serve) setsid python3 "$d/stream.py" serve >/tmp/wrt/stream.log 2>&1 </dev/null &
	nft -f - <<X
table inet lab { chain c { type filter hook prerouting priority -300;
$(for i in wan0 wg0; do echo "iifname $i ip daddr 198.51.100.1 tcp dport 9000 counter comment \"$i tcp\""; echo "iifname $i ip daddr 198.51.100.1 udp dport 9000 counter comment \"$i udp\""; echo "iifname $i ip6 daddr 2001:db8:ffff::1 tcp dport 9000 counter comment \"$i tcp6\""; done)
} }
X
;;
open) pkill -f 'stream.py keep'; setsid ip netns exec tv python3 "$d/stream.py" keep >/tmp/wrt/keep.log 2>&1 </dev/null & sleep 3;;
close) pkill -f 'stream.py keep'; true;;
ways) nft reset counters >/dev/null 2>&1; nft reset rules table inet lab >/dev/null 2>&1; a=$(nft list table inet lab); sleep 3; b=$(nft list table inet lab)
	for i in "wan0 tcp" "wan0 udp" "wan0 tcp6" "wg0 tcp" "wg0 udp" "wg0 tcp6"; do
		x=$(echo "$a" | sed -n "s/.*packets \([0-9]*\) .*comment \"$i\".*/\1/p"); y=$(echo "$b" | sed -n "s/.*packets \([0-9]*\) .*comment \"$i\".*/\1/p")
		[ "$x" = "$y" ] || printf '%s ' "$(echo $i | tr ' ' :)"
	done;;
esac
