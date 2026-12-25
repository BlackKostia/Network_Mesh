#!/bin/sh
# Makes the key that signs the apt and dnf repositories, once for the whole
# life of the project. Run it on your own computer. The key goes into the
# secret SIGNING_KEY of the GitHub repository; nobody else should see it.
set -eu
file=$PWD/network-mesh-signing-key.asc
[ ! -e "$file" ] || { echo "$file is already there" >&2; exit 1; }
GNUPGHOME=$(mktemp -d)
export GNUPGHOME
trap 'gpgconf --kill all; rm -rf "$GNUPGHOME"' EXIT
gpg --batch --quiet --passphrase '' --quick-generate-key "Network_Mesh packages" rsa4096 sign never
(umask 077 && gpg --batch --armor --export-secret-keys > "$file")
cat <<EOT
The key is in $file

1. Open https://github.com/BlackKostia/Network_Mesh/settings/secrets/actions/new
2. Name: SIGNING_KEY. Secret: the whole text of the file.
3. Keep the file in a safe place, such as a password manager, and delete it
   here. With a different key, installed copies would stop getting updates.
EOT
