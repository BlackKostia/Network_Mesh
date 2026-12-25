#!/bin/sh
# Puts the site together: build.sh <output folder>. "Try it" is the program's
# own interface from ui/, answered by try/demo.js instead of the program.
set -eu
cd "$(dirname "$0")"
out=$1
version=$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' ../wails.json)
mkdir -p "$out/try"
cp -r pages/. "$out/"
cp ../icons/app.svg "$out/icon.svg"
cp ../icons/app.png "$out/icon.png"
cp ../ui/*.js ../ui/*.css ../ui/icon.png try/demo.js "$out/try/"
sed 's|<script src="i18n.js">|<script src="demo.js"></script>\n&|; s|<title>|<meta name="robots" content="noindex">\n&|' ../ui/index.html > "$out/try/index.html"
grep -q demo.js "$out/try/index.html" || { echo "ui/index.html has changed: demo.js was not added" >&2; exit 1; }
sed -i "s/\"VERSION\"/\"$version\"/" "$out/try/demo.js"
