#!/bin/sh
# Puts the site together: build.sh <output folder> [version]. The
# version is that of the files to download, by default the one in wails.json.
# The name of the program and the addresses stand here once: all pages write them as
# APP_NAME, https://SITE/ and https://REPO. "Try it" is the program's
# own interface from ui/, answered by try/demo.js instead of the program;
# try/phone.* make it fit a phone.
set -eu
name=Netmost
address=https://netmost.github.io
repo=https://github.com/BlackKostia/Network_Mesh
mkdir -p "$1"
out=$(realpath "$1") # before cd, or a relative path would end up in site/
cd "$(dirname "$0")"
version=${2:-$(sed -n 's/.*"productVersion": "\(.*\)".*/\1/p' ../wails.json)}
mkdir -p "$out/try"
cp -r pages/. "$out/"
find "$out" -name index.html -exec sed -i "/releases\/download/s/VERSION/$version/g; s/\"softwareVersion\": \"VERSION\"/\"softwareVersion\": \"$version\"/" {} +
find "$out" \( -name index.html -o -name llms.txt -o -name robots.txt -o -name two-vpns.js -o -name home.js \) -exec sed -i "s|https://SITE|$address|g; s|https://REPO|$repo|g; s/APP_NAME/$name/g" {} +
# The map for search engines names every page by its own canonical address.
{
  echo '<?xml version="1.0" encoding="UTF-8"?>'
  echo '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">'
  (cd pages && find . -name index.html | LC_ALL=C sort) | while read -r page; do
    url=$(sed -n 's/^<link rel="canonical" href="\(.*\)">$/\1/p' "$out/$page")
    [ -n "$url" ] || { echo "$page has no canonical address" >&2; exit 1; }
    echo "  <url><loc>$url</loc></url>"
  done
  echo '</urlset>'
} > "$out/sitemap.xml"
sed -i "s/ VERSION\./ $version./" "$out/manual/index.html" "$out/uk/manual/index.html" # which version it describes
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
