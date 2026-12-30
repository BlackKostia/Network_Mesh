#!/bin/bash
# Restarts a real computer (a virtual one) that has "No internet without a VPN"
# on and a broken Netmost, and opens the internet with "Restore the internet":
# check-reboot.sh <package.deb> <empty folder>
# Needs qemu-system-x86, qemu-utils and cloud-image-utils, and is quick only with /dev/kvm.
set -euo pipefail
deb=$(realpath "$1")
cd "$2"
image=https://cloud-images.ubuntu.com/releases/noble/release
[ -e base.img ] || {
  curl -sSfo base.img "$image/ubuntu-24.04-server-cloudimg-amd64.img"
  echo "$(curl -sSf "$image/SHA256SUMS" | awk '/server-cloudimg-amd64.img$/{print $1}')  base.img" | sha256sum -c
}
qemu-img create -q -f qcow2 -F qcow2 -b base.img disk.img 12G
ssh-keygen -q -t ed25519 -N '' -f key <<< y > /dev/null
cat > user <<X
#cloud-config
users: [{name: tester, shell: /bin/bash, sudo: "ALL=(ALL) NOPASSWD:ALL", ssh_authorized_keys: ["$(cat key.pub)"]}]
X
cloud-localds seed.img user
fast=(-cpu max); [ -w /dev/kvm ] && fast=(-enable-kvm -cpu host)
qemu-system-x86_64 "${fast[@]}" -smp 2 -m 3G -display none -serial file:console.txt \
  -drive file=disk.img,if=virtio -drive file=seed.img,if=virtio,format=raw \
  -nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:2222-:22 & vm=$!
trap 'kill $vm' EXIT

run() { ssh -q -i key -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 tester@127.0.0.1 "$@"; }
start_id() { run cat /proc/sys/kernel/random/boot_id; }
up() { # waits for a start other than $1
  local id
  for _ in $(seq 180); do
    kill -0 $vm
    if id=$(start_id) && [ "$id" != "$1" ]; then return; fi
    sleep 3
  done
  tail -30 console.txt; echo "FAIL the computer does not start"; exit 1
}
restart() { local id; id=$(start_id); run sudo systemctl reboot || true; up "$id"; echo "-- restarted"; }
check() { # what, "open" or "closed"
  local got=closed
  # Closed has to stay so, and right after a start the network may need a moment.
  for _ in 1 2 3 4; do
    if run 'curl -s -o /dev/null -m 5 http://1.1.1.1/ || curl -s -o /dev/null -m 5 https://github.com/'; then got=open; break; fi
    sleep 2
  done
  echo "$1: $got"
  [ "$got" = "$2" ] || { echo "FAIL $1: want $2"; run 'sudo nft list ruleset; systemctl --no-pager status network-mesh-lock'; exit 1; }
}

up none
run cloud-init status --wait > /dev/null || true
scp -q -i key -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$deb" tester@127.0.0.1:netmost.deb # not in /tmp, which a restart clears
run 'sudo apt-get update -qq; sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ./netmost.deb wireguard-tools pkexec polkitd > /dev/null 2>&1; dpkg -s network-mesh | grep Status'
check "at first" open
run 'bash -e -o pipefail' <<'X'
printf '[Interface]\nPrivateKey = %s\nAddress = 10.74.0.1/24\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = 192.0.2.1:51820\n' "$(wg genkey)" "$(wg genkey | wg pubkey)" | sudo install -m 600 /dev/stdin /etc/wireguard/nm-way.conf
sudo network-mesh helper lock set wg:nm-way ''
X
check "the protection is on" closed
restart
check "after a restart" closed

# Now the program is broken in all its parts.
run 'printf "#!/bin/sh\nexit 1\n" | sudo tee /usr/bin/network-mesh.new > /dev/null; sudo chmod 755 /usr/bin/network-mesh.new; sudo mv /usr/bin/network-mesh.new /usr/bin/network-mesh; ! network-mesh version'
restart
check "after a restart with a broken program" closed

# Without the administrator nothing opens.
if run netmost-restore-internet < /dev/null; then echo "FAIL it worked without the administrator"; exit 1; fi
check "without the administrator" closed
# The administrator says yes to this one question, and to no other.
run 'sudo tee /etc/polkit-1/rules.d/00-check.rules > /dev/null' <<'X'
polkit.addRule(function(a, s) { if (a.id == "net.network-mesh.restore" && s.user == "tester") return polkit.Result.YES; });
X
sleep 3
run 'LANG=uk_UA.UTF-8 netmost-restore-internet' | tee said.txt
grep -q 'Готово' said.txt
check "with Restore the internet" open
restart
check "after one more restart" open
left=$(run 'sudo nft list tables | grep network_mesh_lock; ls /etc/network-mesh/lock* /run/network-mesh-lock /etc/systemd/system/network-mesh-lock.service /etc/systemd/system/*/network-mesh-lock.service 2> /dev/null; true')
[ -z "$left" ] || { echo "FAIL left in the system: $left"; exit 1; }
run 'netmost-restore-internet' | tee said.txt
grep -q 'nothing to turn off' said.txt

# Removing the broken program has to open the internet too.
run 'bash -e -o pipefail' <<'X'
sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --reinstall ./netmost.deb 2>&1 | tail -3
sudo network-mesh helper lock set wg:nm-way ''
X
check "on again" closed
run 'printf "#!/bin/sh\nexit 1\n" | sudo tee /usr/bin/network-mesh > /dev/null; sudo DEBIAN_FRONTEND=noninteractive apt-get remove -y -qq network-mesh > /dev/null 2>&1; dpkg -s network-mesh 2> /dev/null | grep Status || true'
check "without the broken program" open
echo ok
