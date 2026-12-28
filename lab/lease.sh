#!/bin/sh
n=tv; [ "$1" = other ] && n=pr; [ "$1" = pc ] && n=pc
ip netns exec $n busybox udhcpc -i eth0 -n -q -t 5 -T 1 -s "$(dirname "$0")/dhcp.sh" 2>/dev/null | awk '/via/{print $2,$4,$6}'
