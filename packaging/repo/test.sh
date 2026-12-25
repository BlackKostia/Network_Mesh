#!/bin/sh
# Installs the program with site/pages/install.sh in clean systems and removes
# it again: test.sh <folder with packages> [image...]
# Needs docker and what build.sh needs. Signs with a key made for the test.
# TEST_SETUP is a script to run in each system first, for example for a proxy.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
packages=$(realpath "$1"); shift
[ $# -gt 0 ] || set -- ubuntu:22.04 ubuntu:24.04 debian:13 fedora:43 opensuse/tumbleweed
work=$(mktemp -d)
export GNUPGHOME="$work/gpg"
mkdir -m700 "$GNUPGHOME"
gpg --batch --quiet --passphrase '' --quick-generate-key "Test of packages" rsa3072 sign never
"$here/build.sh" "$packages" "$work/site"
gpgconf --kill all
cp "$here/../../site/pages/install.sh" "$work/site/"
python3 -m http.server 8765 --bind 127.0.0.1 --directory "$work/site" >/dev/null 2>&1 &
server=$!
trap 'kill $server; rm -rf "$work"' EXIT
one() {
  log="$work/log-$(echo "$1" | tr /: --)"
  if docker run --rm --network host -v "$work/site/install.sh:/install.sh:ro" -v "${TEST_SETUP:-/dev/null}:/setup.sh:ro" \
    -e NETWORK_MESH_SITE=http://127.0.0.1:8765 "$1" sh -ec '
    . /setup.sh
    if command -v apt-get; then apt-get update; apt-get install -y curl; fi
    sh /install.sh
    if ldd /usr/bin/network-mesh | grep "not found"; then exit 1; fi
    test -e /usr/share/applications/network-mesh.desktop
    if command -v apt-get; then apt-get remove -y network-mesh
    elif command -v dnf; then dnf remove -y network-mesh
    else zypper --non-interactive remove network-mesh; fi
    ! test -e /usr/bin/network-mesh
  ' > "$log" 2>&1; then echo "ok   $1"; else echo "FAIL $1"; tail -40 "$log"; touch "$work/bad"; fi
}
for image; do one "$image" & jobs="${jobs:-} $!"; done
wait $jobs
[ ! -e "$work/bad" ]
