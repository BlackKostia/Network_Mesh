#!/bin/sh
[ "$1" = bound ] || [ "$1" = renew ] || exit 0
ip addr flush -4 dev $interface 2>/dev/null || ip -4 addr flush dev $interface
ip addr add $ip/$mask dev $interface; ip route replace default via $router
echo "$interface $ip via $router dns $dns"
