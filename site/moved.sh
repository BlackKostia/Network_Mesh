#!/bin/sh
# Pages for the earlier address of the site: moved.sh <built site> <output folder>
# Each one leads to the same page at the new address, at once: search engines
# count that as moved for good. install.sh stays, because people have the
# command with this address.
set -eu
in=$(realpath "$1")
mkdir -p "$2"
out=$(realpath "$2")
address=$(sed -n 's/^address=//p' "$(dirname "$0")/build.sh")
cd "$in"
find . -name index.html | while read -r page; do
  to=${page#./}
  to=$address/${to%index.html}
  lang=$(sed -n 's/.*<html lang="\([a-z]*\)".*/\1/p' "$page")
  mkdir -p "$out/$(dirname "$page")"
  cat > "$out/$page" <<EOF
<!DOCTYPE html>
<html lang="${lang:-en}">
<meta charset="utf-8">
<title>Netmost</title>
<link rel="canonical" href="$to">
<script>location.replace("$to" + location.search + location.hash)</script>
<meta http-equiv="refresh" content="0; url=$to">
<p><a href="$to">$to</a></p>
</html>
EOF
done
cp install.sh "$out/"
