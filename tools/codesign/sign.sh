#!/bin/sh
# Signs MacHarbor binaries with the project's certificate, then checks them
# against certificate.sha1. Fails without the certificate or with another one.
#
# Usage: MACHARBOR_CODESIGN_P12=... sign.sh FILE...
#
# It changes the keychain search list while it runs, so use it on a build runner
# or a test Mac.
set -eu
# macOS ties permissions to these two: never change the identifier.
identifier=io.github.hundajejlols.macharbor
hash=$(cat "$(dirname "$0")/certificate.sha1")
requirement="identifier \"$identifier\" and certificate leaf = H\"$hash\""
[ -n "${MACHARBOR_CODESIGN_P12:-}" ] || { echo "MACHARBOR_CODESIGN_P12 is not set" >&2; exit 1; }
[ $# -gt 0 ] || { echo "usage: sign.sh FILE..." >&2; exit 2; }

umask 077
dir=$(mktemp -d)
keychain=$dir/sign.keychain-db
before=$(security list-keychains -d user | sed 's/^ *"//; s/"$//')
cleanup() {
	(IFS='
'; security list-keychains -d user -s $before) || true
	security delete-keychain "$keychain" 2>/dev/null || true
	rm -rf "$dir"
}
trap cleanup EXIT

printf %s "$MACHARBOR_CODESIGN_P12" | /usr/bin/base64 -D > "$dir/p12"
password=$(/usr/bin/openssl rand -hex 24)
security create-keychain -p "$password" "$keychain"
security set-keychain-settings "$keychain" # no automatic lock
security unlock-keychain -p "$password" "$keychain"
security import "$dir/p12" -f pkcs12 -k "$keychain" -P macharbor -T /usr/bin/codesign >/dev/null
security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain"

for file; do
	codesign --force --sign "$hash" --keychain "$keychain" --identifier "$identifier" \
		--requirements "=designated => $requirement" --timestamp=none "$file"
	codesign --verify --strict -R "=$requirement" "$file"
done
