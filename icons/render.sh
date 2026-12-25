#!/bin/sh
# Redraws every PNG and ICO from the SVG files. Needs Chrome and ImageMagick.
set -eu
cd "$(dirname "$0")"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
draw() { # svg size out
  printf '<style>*{margin:0}img{display:block;width:%spx;height:%spx}</style><img src="file://%s/%s">' "$2" "$2" "$PWD" "$1" > "$T/p.html"
  google-chrome --headless --no-sandbox --disable-gpu --allow-file-access-from-files --hide-scrollbars \
    --default-background-color=00000000 --window-size="$2,$2" --screenshot="$T/o.png" "file://$T/p.html" 2>/dev/null
  convert "$T/o.png" -crop "$2x$2+0+0" +repage "$3"
}
draw app.svg 512 "$T/512.png"; draw small.svg 512 "$T/s512.png"
mkdir -p ../build/windows
cp "$T/512.png" ../build/appicon.png
convert "$T/512.png" -filter Lanczos -resize 256x256 app.png
convert "$T/s512.png" -filter Lanczos -resize 64x64 tray.png
for s in 16 20 24 32; do convert "$T/s512.png" -filter Lanczos -resize ${s}x$s "$T/i$s.png"; done
for s in 48 64 128 256; do convert "$T/512.png" -filter Lanczos -resize ${s}x$s "$T/i$s.png"; done
draw menubar.svg 512 "$T/m512.png"; convert "$T/m512.png" -filter Lanczos -resize 32x32 menubar.png
convert "$T/i16.png" "$T/i20.png" "$T/i24.png" "$T/i32.png" "$T/i48.png" tray.ico
convert "$T/i16.png" "$T/i20.png" "$T/i24.png" "$T/i32.png" "$T/i48.png" "$T/i64.png" "$T/i128.png" "$T/i256.png" ../build/windows/icon.ico
convert "$T/512.png" -filter Lanczos -resize 52x52 ../ui/icon.png
