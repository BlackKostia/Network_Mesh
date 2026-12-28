#!/bin/bash
# Two computers in network namespaces: nmcli has a NetworkManager of its own,
# nmsrv an OpenVPN server. Usage: lab.sh <folder> up|server|noserver|down
set -e
cd "$1"
stop() { [ ! -f "$1.pid" ] || kill "$(cat "$1.pid")" 2> /dev/null || true; rm -f "$1.pid"; }
server() {
  ip netns exec nmsrv openvpn --cd "$PWD" --config server.conf --writepid "$PWD/server.pid" --daemon --log-append server.log
}
case $2 in
server) server; exit ;;
noserver) stop server; exit ;;
esac
stop nm; stop bus; stop server
ip netns del nmcli 2> /dev/null || true
ip netns del nmsrv 2> /dev/null || true
[ "$2" = up ] || exit 0

ip netns add nmcli
ip netns add nmsrv
ip link add up0 netns nmcli type veth peer name down0 netns nmsrv
ip -n nmsrv addr add 10.9.0.1/24 dev down0
ip -n nmsrv link set down0 up
ip -n nmsrv link set lo up
ip -n nmcli link set lo up

key=(-newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes)
openssl req -x509 "${key[@]}" -days 9 -subj /CN=ca -keyout ca.key -out ca.crt 2> /dev/null
for n in server client; do
  openssl req "${key[@]}" -subj /CN=$n -keyout $n.key -out $n.csr 2> /dev/null
  openssl x509 -req -in $n.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 9 -out $n.crt \
    -extfile <(echo "extendedKeyUsage=${n}Auth"; echo keyUsage=digitalSignature) 2> /dev/null
done
printf '%s\n' 'dev tun' 'topology subnet' 'server 10.68.0.0 255.255.255.0' 'proto udp' 'port 1194' 'dh none' \
  'ca ca.crt' 'cert server.crt' 'key server.key' 'keepalive 2 10' > server.conf
printf '%s\n' client 'dev tun' 'proto udp' 'remote 10.9.0.1 1194' nobind 'remote-cert-tls server' \
  "ca $PWD/ca.crt" "cert $PWD/client.crt" "key $PWD/client.key" > lab.ovpn
server

cat > bus.conf <<X
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>system</type><listen>unix:path=$PWD/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow user="*"/><allow own="*"/><allow send_destination="*" eavesdrop="true"/><allow receive_sender="*"/>
<allow send_type="signal"/><allow send_type="method_call"/><allow send_requested_reply="false" send_type="method_return"/><allow send_requested_reply="false" send_type="error"/></policy></busconfig>
X
dbus-daemon --config-file=bus.conf --fork --print-pid > bus.pid
chmod 777 bus
mkdir -p conf conn
printf '%s\n' '[main]' plugins=keyfile dns=none rc-manager=unmanaged auth-polkit=false 'no-auto-default=*' \
  '[keyfile]' "path=$PWD/conn" '[connectivity]' enabled=false > NM.conf
# The settings of the real computer are out of sight, and so is its bus. With a
# writable /sys, NetworkManager waits for udev, which knows nothing of up0.
export DBUS_SYSTEM_BUS_ADDRESS=unix:path=$PWD/bus
ip netns exec nmcli sh -c '
  mount -o remount,ro /sys
  mount -t tmpfs none /usr/lib/NetworkManager/conf.d
  mount -t tmpfs none /run/dbus
  ln -s "$0" /run/dbus/system_bus_socket
  exec NetworkManager --config=NM.conf --config-dir=conf --system-config-dir=conf --state-file=state --debug' "$PWD/bus" > nm.log 2>&1 &
echo $! > nm.pid
nm() { ip netns exec nmcli nmcli "$@"; }
for _ in $(seq 40); do nm general > /dev/null 2>&1 && break; sleep 0.5; done
nm device set up0 managed yes
nm connection add type ethernet ifname up0 con-name base ip4 10.9.0.2/24 gw4 10.9.0.1
nm connection up base
nm connection import type openvpn file lab.ovpn
nm connection up lab
