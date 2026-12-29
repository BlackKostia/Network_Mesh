#!/bin/sh
# Removes Netmost. Run it as an ordinary user; it asks for the password.
# Networks and settings stay in ~/Library/Application Support/network-mesh.
app=/Applications/Network_Mesh.app
exe=$app/Contents/MacOS/network-mesh
if [ "$(id -u)" = 0 ]; then
    echo "Run this without sudo." >&2
    exit 1
fi
sudo -v || exit 1
sudo pkill -x network-mesh
# Browsers must not look for the proxy of a program that is gone.
networksetup -listallnetworkservices | sed '1d;s/^\*//' | while read -r service; do
    case $(networksetup -getautoproxyurl "$service" 2>/dev/null) in
    *"URL: http://127.0.0.1:"*"/proxy.pac"*) networksetup -setautoproxystate "$service" off ;;
    esac
done
sudo "$exe" helper net remove
sudo "$exe" service remove
# The key of saved passwords that the system held for the service. The user's own
# Keychain keeps it.
sudo "$exe" helper vault clear
rm -f "$HOME/Library/LaunchAgents/com.blackkostia.networkmesh.login.plist"
rm -rf "$HOME/Library/Caches/network-mesh"
[ "$(readlink /usr/local/bin/network-mesh)" = "$exe" ] && sudo rm -f /usr/local/bin/network-mesh
sudo rm -rf "$app"
sudo pkgutil --forget com.blackkostia.networkmesh >/dev/null
echo "Netmost has been removed."
