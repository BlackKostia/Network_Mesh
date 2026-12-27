#!/bin/bash
# Tries WireGuard and ZeroTier from Homebrew, and NetBird from its maker, with the built program:
# check-vpn.sh <program>. For throwaway machines, like check.sh.
set -u
exe=$1
brew=$(brew --prefix)
bad=0
is() { if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1: got '$2', want '$3'"; bad=1; fi; }
helper() { sudo "$exe" helper vpn "$@"; }
list() { NM_VPN_LIST=1 go test ./internal/vpn -run TestList -v -count=1 | sed -n 's/.*VPN: //p'; }

brew install -q wireguard-tools >/dev/null
sudo mkdir -p "$brew/etc/wireguard"
printf '[Interface]\nPrivateKey = %s\nAddress = 10.99.7.1/24\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 10.99.8.0/24\n' \
  "$(wg genkey)" "$(wg genkey | wg pubkey)" | sudo tee "$brew/etc/wireguard/nmtest.conf" >/dev/null
is "scan" "$(helper scan)" "wg:nmtest"
list
is "WireGuard is listed" "$(list | grep -c 'wg:nmtest WireGuard false')" 1
helper up wg:nmtest
is "WireGuard is on" "$(ifconfig | grep -c 'inet 10.99.7.1 ')" 1
sudo ls -la /var/run/wireguard
list
is "WireGuard shows on" "$(list | grep -c 'wg:nmtest WireGuard true')" 1
is "WireGuard is listed once" "$(list | grep -c .)" 1
helper down wg:nmtest
is "WireGuard is off" "$(ifconfig | grep -c 'inet 10.99.7.1 ')" 0
is "WireGuard shows off" "$(list | grep -c 'wg:nmtest WireGuard false')" 1

brew install -q --cask zerotier-one >/dev/null
for i in $(seq 30); do sudo zerotier-cli info >/dev/null 2>&1 && break; sleep 1; done
ls -l /usr/local/bin/zerotier* /Library/LaunchDaemons/*zerotier*
is "ZeroTier shows on" "$(list | grep -c 'zt: ZeroTier true')" 1
is "ZeroTier networks" "$(helper zt)" "[]"
helper zt join 8056c2e21c000001
is "ZeroTier join" "$(helper zt | grep -c 8056c2e21c000001)" 1
helper zt leave 8056c2e21c000001 >/dev/null
is "ZeroTier leave" "$(helper zt)" "[]"
helper down zt:
is "ZeroTier shows off" "$(list | grep -c 'zt: ZeroTier false')" 1
helper up zt:
sleep 3
is "ZeroTier shows on again" "$(list | grep -c 'zt: ZeroTier true')" 1

curl -fsSL "https://pkgs.netbird.io/macos/$(uname -m | sed s/x86_64/amd64/)" -o /tmp/netbird.pkg
sudo installer -pkg /tmp/netbird.pkg -target / >/dev/null
netbird=/Applications/NetBird.app/Contents/MacOS/netbird
runs() { for i in $(seq 20); do pgrep -f 'netbird service run' >/dev/null && { echo yes; return; }; sleep 1; done; echo no; }
is "NetBird runs" "$(runs)" yes
ls /Library/LaunchDaemons/
sudo $netbird service stop
sleep 3
is "NetBird is stopped" "$(pgrep -f 'netbird service run' | wc -l | tr -d ' ')" 0
helper start netbird
is "NetBird runs again" "$(runs)" yes
helper start netbird # it runs already
is "NetBird still runs" "$(runs)" yes
exit $bad
