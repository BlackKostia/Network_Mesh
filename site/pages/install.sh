#!/bin/sh
# Installs Network_Mesh on Linux from its own package repository:
#   curl -fsSL https://blackkostia.github.io/Network_Mesh/install.sh | sh
# New versions then come together with the other updates of the system.
# To undo: remove the package network-mesh and the files that this script lists.
set -eu

main() {
  site=${NETWORK_MESH_SITE:-https://blackkostia.github.io/Network_Mesh}
  releases=https://github.com/BlackKostia/Network_Mesh/releases
  say() { printf '%s\n' "$*"; }
  fail() { say "$*" >&2; exit 1; }

  [ "$(uname -s)" = Linux ] || fail "This script is for Linux. For Windows see $site"
  case $(uname -m) in
    x86_64 | amd64) ;;
    *) fail "There is a package only for 64-bit Intel and AMD computers. The version without a window also runs on ARM: $releases" ;;
  esac
  root=
  if [ "$(id -u)" != 0 ]; then
    command -v sudo >/dev/null || fail "Run this as root: sudo is not installed."
    root=sudo
  fi
  if command -v curl >/dev/null; then get() { curl -fsSL "$1"; }
  elif command -v wget >/dev/null; then get() { wget -qO- "$1"; }
  else fail "This needs curl or wget."; fi

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  get "$site/network-mesh.asc" > "$tmp/key" || fail "Could not download $site/network-mesh.asc"

  if command -v apt-get >/dev/null; then
    say "Adding the repository: /etc/apt/sources.list.d/network-mesh.list, /etc/apt/keyrings/network-mesh.asc"
    echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/network-mesh.asc] $site/apt stable main" > "$tmp/list"
    $root install -d -m755 /etc/apt/keyrings
    $root install -m644 "$tmp/key" /etc/apt/keyrings/network-mesh.asc
    $root install -m644 "$tmp/list" /etc/apt/sources.list.d/network-mesh.list
    $root apt-get update
    $root apt-get install -y network-mesh </dev/null
  elif command -v dnf >/dev/null || command -v zypper >/dev/null; then
    get "$site/rpm/repodata/repomd.xml" >/dev/null || fail "There is no package for this system yet."
    dir=/etc/yum.repos.d
    command -v dnf >/dev/null || dir=/etc/zypp/repos.d
    say "Adding the repository: $dir/network-mesh.repo"
    cat > "$tmp/repo" <<EOT
[network-mesh]
name=Network_Mesh
baseurl=$site/rpm
enabled=1
autorefresh=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$site/network-mesh.asc
EOT
    $root install -m644 "$tmp/repo" "$dir/network-mesh.repo"
    $root rpm --import "$tmp/key"
    if command -v dnf >/dev/null; then $root dnf install -y network-mesh </dev/null
    else $root zypper --non-interactive --gpg-auto-import-keys install network-mesh </dev/null; fi
  else
    fail "This system has none of apt, dnf and zypper. The version without a window runs on any Linux: $releases"
  fi
  say "Network_Mesh is installed. Open it from the menu of programs or with the command network-mesh."
}

main
