#!/bin/sh
# Starts servers of all kinds on this computer and tries the app on the Android
# that adb reaches: check.sh APK. Needs sudo for an address of its own, and the
# library of ZeroTier for this computer (see .github/workflows/android.yml).
set -eu
apk=$(realpath "$1")
cd "$(dirname "$0")/../.."
lab=$(mktemp -d)
# An address that both the emulator and the servers use, in no network of the check.
export LAB=$lab LAB_IP=172.29.0.1
ip addr show dev lab0 >/dev/null 2>&1 || { sudo ip link add lab0 type dummy; sudo ip addr add $LAB_IP/24 dev lab0; sudo ip link set lab0 up; }
go test -tags zerotier -c -o "$lab/lab.test" ./internal/pocket
"$lab/lab.test" -test.run '^TestLab$' -test.timeout 45m >"$lab/log" 2>&1 &
code=0
node android/check/check.mjs "$lab" "$apk" || code=$?
touch "$lab/done"
[ $code = 0 ] || tail -c 6000 "$lab/log"
exit $code
