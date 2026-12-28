#!/bin/bash
# Two simulated Wi-Fi adapters: one for NetworkManager, one in the namespace "sta".
set -ex
uname -r; find /lib/modules -name "mac80211_hwsim*"; modprobe mac80211_hwsim radios=2
printf '[main]\nplugins=keyfile\n[keyfile]\nunmanaged-devices=except:interface-name:wlan0\n' > /etc/NetworkManager/conf.d/99-lab.conf
rm -f /usr/lib/NetworkManager/conf.d/10-globally-managed-devices.conf
systemctl restart NetworkManager; sleep 3
ip netns add sta; ip -n sta link set lo up
iw phy "$(cat /sys/class/net/wlan1/phy80211/name)" set netns name sta
nmcli device
