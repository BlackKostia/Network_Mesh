#!/bin/sh
# Puts the site together: build.sh <output folder> [version]. The
# version is that of the files to download, by default the one in wails.json. "Try it" is the program's
# own interface from ui/, answered by try/demo.js instead of the program;
# try/phone.* make it fit a phone.
set -eu
mkdir -p "$1"
out=$(realpath "$1") # before cd, or a relative path would end up in site/
cd "$(dirname "$0")"
version=${2:-$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' ../wails.json)}
mkdir -p "$out/try"
cp -r pages/. "$out/"
find "$out" -name index.html -exec sed -i "/releases\/download/s/VERSION/$version/g" {} +
cp ../icons/app.svg "$out/icon.svg"
cp ../ui/name-dark.svg "$out/name.svg" # the header is dark in both themes
cp ../icons/app.png "$out/icon.png"
cp ../ui/*.js ../ui/*.css ../ui/*.svg ../ui/icon.png ../CHANGELOG*.md try/*.js try/*.css "$out/try/"
sed 's|<script src="help.js">|<script src="demo.js"></script>\n&|; s|<title>|<meta name="robots" content="noindex">\n&|
  s|<link rel="stylesheet" href="style.css">|&\n<link rel="stylesheet" href="phone.css">|; s|<script src="app.js"></script>|&\n<script src="phone.js"></script>|' ../ui/index.html > "$out/try/index.html"
for f in demo.js phone.css phone.js; do
  grep -q "$f" "$out/try/index.html" || { echo "ui/index.html has changed: $f was not added" >&2; exit 1; }
done
sed -i "s/\"VERSION\"/\"$version\"/" "$out/try/demo.js"
