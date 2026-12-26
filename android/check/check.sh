#!/bin/sh
# Starts servers of all kinds on this computer and tries the app on the Android
# that adb reaches: check.sh APK [FOLDER], where the folder has a newer version
# (new.apk), the key that the APK takes updates from (key), and the app as it is
# in a release (release.apk). Needs sudo for an address of its own, and the
# library of ZeroTier for this computer (see .github/workflows/android.yml).
set -eu
apk=$(realpath "$1")
more=${2:+$(realpath "$2")}
cd "$(dirname "$0")/../.."
lab=$(mktemp -d)
# An address that both the emulator and the servers use, in no network of the check.
export LAB=$lab LAB_IP=172.29.0.1
ip addr show dev lab0 >/dev/null 2>&1 || { sudo ip link add lab0 type dummy; sudo ip addr add $LAB_IP/24 dev lab0; sudo ip link set lab0 up; }
go test -tags zerotier -c -o "$lab/lab.test" ./internal/pocket
"$lab/lab.test" -test.run '^TestLab$' -test.timeout 45m >"$lab/log" 2>&1 &
if [ "$more" ]; then
  cp "$more/new.apk" "$lab/network-mesh-999.0.0-android-amd64.apk"
  go run ./packaging/sign/check sign "$more/key" "$lab/network-mesh-999.0.0-android-amd64.apk" >"$lab/sig"
fi
code=0
node android/check/check.mjs "$lab" "$apk" "$more" || code=$?
touch "$lab/done"
[ $code = 0 ] || tail -c 6000 "$lab/log"
exit $code
