#!/bin/bash
set -e
hex=$(printf %s "$1" | xxd -p | tr -d '\n')
printf 'network={\nssid=%s\npsk="%s"\nkey_mgmt=WPA-PSK\n}\n' "$hex" "$2" > /tmp/sta.conf
ip netns exec sta wpa_supplicant -B -i wlan1 -c /tmp/sta.conf -f /tmp/sta.log
ip netns exec sta busybox udhcpc -i wlan1 -n -q -t 20 -T 1 -s "$(dirname "$0")/dhcp.sh" || { cat /tmp/sta.log; exit 1; }
