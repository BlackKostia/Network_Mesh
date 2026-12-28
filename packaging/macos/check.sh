#!/bin/bash
# Installs the package and tries the parts that need a real macOS: check.sh
# <package> <file that signs it, see packaging/sign/check>. For throwaway machines: sudo must not ask, and the settings of the
# system change. Pictures of the screen go to $SHOTS.
set -u
pkg=$1
proof=$(cat "$2")
app=/Applications/Network_Mesh.app
exe=$app/Contents/MacOS/network-mesh
data="$HOME/Library/Application Support/network-mesh"
bad=0
ok() { echo "ok    $1"; }
fail() { echo "FAIL  $1"; bad=1; }
check() { local what=$1; shift; if "$@" >/tmp/check.out 2>&1; then ok "$what"; else fail "$what"; tail -20 /tmp/check.out; fi; }
until_ok() { local n=0; until "$@" >/dev/null 2>&1; do n=$((n+1)); [ $n -gt 60 ] && return 1; sleep 0.5; done; }
not() { ! "$@"; }
running() { pgrep -x network-mesh; }
shot() {
  [ -n "${SHOTS:-}" ] || return
  mkdir -p "$SHOTS"
  screencapture -x "$SHOTS/$1.png" || { echo "no picture $1"; return; }
  # A small copy in the log, for those who can read nothing but that.
  sips -Z 1400 -s format jpeg -s formatOptions 45 "$SHOTS/$1.png" --out /tmp/shot.jpg >/dev/null
  base64 -i /tmp/shot.jpg | fold -w 4000 | sed "s/^/SHOT $1 /"
}

check "install" sudo installer -pkg "$pkg" -target /
check "version" test "$("$exe" version)" = "$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' wails.json)"
check "both processors" lipo "$exe" -verify_arch arm64 x86_64
check "signature" codesign --verify --deep --strict "$app"
check "owned by root" test "$(stat -f %Su "$exe")" = root
check "command" test "$(/usr/local/bin/network-mesh version)" = "$("$exe" version)"

# The window
open -a "$app"
check "window: process" until_ok running
check "window: data" until_ok test -d "$data"
sleep 8
shot window
check "window: still runs" running
open -a "$app"
sleep 2
check "window: one copy" test "$(pgrep -x network-mesh | wc -l | tr -d ' ')" = 1
osascript -e 'tell application "Network_Mesh" to quit' >/dev/null 2>&1 &
check "window: quits when macOS asks" until_ok not running
running && sudo pkill -9 -x network-mesh
check "window: closed properly" test ! -e "$HOME/Library/Logs/DiagnosticReports/network-mesh"*

# Started at login: hidden, and SIGTERM ends it
"$exe" -hidden & 
sleep 6
shot hidden
check "hidden: runs" running
pkill -x network-mesh
check "hidden: ends" until_ok not running

# The service
check "service: install" sudo "$exe" -dir "$data" service install
check "service: answers" until_ok "$exe" url
check "service: runs as the user" test "$(ps -o user= -p "$(pgrep -x network-mesh | head -1)" | tr -d ' ')" = "$(id -un)"
check "service: page" curl -fsS -o /dev/null "$("$exe" url)"
old=$(pgrep -x network-mesh)
# The way the button "Update" does it, after the password.
(cat "$pkg"; echo x) > /tmp/changed.pkg
check "update: refuses a changed file" not sudo "$exe" install-update /tmp/changed.pkg "$proof"
check "update: refuses what is not signed" not sudo "$exe" install-update "$pkg" "$(printf %s "sha256:$(shasum -a 256 "$pkg" | cut -d ' ' -f 1)" | xxd -p | tr -d '\n')"
check "update: nothing changed" test "$old" = "$(pgrep -x network-mesh)"
check "update over a running service" sudo "$exe" install-update "$pkg" "$proof"
check "update: no copy is left" test -z "$(sudo find /private/var/tmp -maxdepth 1 -name 'network-mesh-*')"
check "service: answers after the update" until_ok "$exe" url
check "service: is a new process" test "$old" != "$(pgrep -x network-mesh)"
open -a "$app"
sleep 8
shot service
check "window beside the service" test "$(pgrep -x network-mesh | wc -l | tr -d ' ')" = 2
check "uninstall" sh "$app/Contents/Resources/uninstall.sh"
check "nothing runs" until_ok not running
check "nothing is left" test ! -e "$app" -a ! -e /usr/local/bin/network-mesh -a ! -e /Library/LaunchDaemons/com.blackkostia.networkmesh.service.plist
check "no key of the system is left" test -z "$(ls /Library/LaunchDaemons | grep networkmesh.key)" -a ! -e /var/db/netmost-key
check "the data stays" test -d "$data"
exit $bad
