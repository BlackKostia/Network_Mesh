#!/bin/sh
# Fetches ZeroTier's open core at a fixed commit and builds it as a static
# library: zerotier.sh OUT CXX AR [FLAGS...]. Only the parts under MPL 2.0 are
# used; nothing from "nonfree".
set -eu
commit=fe29cd88886e4f58547ba7f740b2d73eb49ab222 # 1.16.2
out=$1 cxx=$2 ar=$3
shift 3
cd "$(dirname "$0")"
src=build/zerotier
mkdir -p "$src" "$out"
[ -d $src/.git ] || git -C $src init -q
if [ "$(git -C $src rev-parse HEAD 2>/dev/null || true)" != $commit ]; then
  git -C $src fetch -q --depth 1 https://github.com/zerotier/ZeroTierOne $commit
  git -C $src checkout -q FETCH_HEAD
fi
out=$(cd "$out" && pwd)
cd $src
p=ext/prometheus-cpp-lite-1.0
export cxx out
export flags="-std=c++17 -O2 -fPIC -DNDEBUG -DZT_NO_TYPE_PUNNING $* -I. -Iinclude -isystem ext -I$p/core/include -I$p/3rdparty/http-client-lite/include -I$p/simpleapi/include -Iext/opentelemetry-cpp-api-only/include -w"
ls node/*.cpp osdep/OSUtils.cpp | xargs -P "$(nproc)" -I{} sh -c '$cxx $flags -c {} -o "$out/$(basename {} .cpp).o"'
"$ar" rcs "$out/libztcore.a" "$out"/*.o
