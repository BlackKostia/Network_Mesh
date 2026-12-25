#!/bin/sh
# Makes signed apt and dnf repositories: build.sh <folder with packages> <output folder>
# The folder has network-mesh_*.deb, network-mesh-*.rpm or both. The signing key
# is the only secret key of gpg (GNUPGHOME). Needs apt-utils, createrepo-c and rpm.
set -eu
in=$(realpath "$1")
mkdir -p "$2"
out=$(realpath "$2")
key=$(gpg --batch --with-colons --list-secret-keys | awk -F: '$1 == "fpr" { print $10; exit }')
[ -n "$key" ] || { echo "There is no signing key" >&2; exit 1; }
sign() { gpg --batch --yes --local-user "$key" --digest-algo SHA512 --armor "$@"; }
gpg --batch --yes --armor --export "$key" > "$out/network-mesh.asc"

if ls "$in"/*.deb >/dev/null 2>&1; then
  mkdir -p "$out/apt/pool" "$out/apt/dists/stable/main/binary-amd64"
  cp "$in"/*.deb "$out/apt/pool/"
  cd "$out/apt"
  apt-ftparchive packages pool > dists/stable/main/binary-amd64/Packages
  gzip -9nk dists/stable/main/binary-amd64/Packages
  apt-ftparchive -o APT::FTPArchive::Release::Origin=Network_Mesh -o APT::FTPArchive::Release::Label=Network_Mesh \
    -o APT::FTPArchive::Release::Suite=stable -o APT::FTPArchive::Release::Codename=stable \
    -o APT::FTPArchive::Release::Architectures=amd64 -o APT::FTPArchive::Release::Components=main \
    release dists/stable > "$out/Release"
  mv "$out/Release" dists/stable/Release
  sign --clearsign -o dists/stable/InRelease dists/stable/Release
  sign --detach-sign -o dists/stable/Release.gpg dists/stable/Release
fi

if ls "$in"/*.rpm >/dev/null 2>&1; then
  mkdir -p "$out/rpm"
  cp "$in"/*.rpm "$out/rpm/"
  rpmsign --define "_gpg_name $key" --define "_gpg_digest_algo sha512" --addsign "$out"/rpm/*.rpm >/dev/null
  createrepo_c --quiet "$out/rpm"
  sign --detach-sign -o "$out/rpm/repodata/repomd.xml.asc" "$out/rpm/repodata/repomd.xml"
  # zypper wants the key next to the signature.
  cp "$out/network-mesh.asc" "$out/rpm/repodata/repomd.xml.key"
fi
