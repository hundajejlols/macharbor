#!/bin/sh
# Tests the two scripts with throwaway certificates. Run it on a build runner or
# a test Mac: sign.sh changes the keychain search list while it runs.
#
# Usage: test.sh BINARY...
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail() { echo "FAIL: $1" >&2; exit 1; }
requirement() { codesign -d -r- "$1" 2>/dev/null; }

mkdir "$dir/one" "$dir/two"
for d in one two; do
	cp "$here/create-certificate.sh" "$here/sign.sh" "$dir/$d/"
	"$dir/$d/create-certificate.sh" "$dir/$d/p12" >/dev/null
done
keychains=$(security list-keychains -d user)

for binary; do
	file=$dir/$(basename "$binary")
	cp "$binary" "$file"
	MACHARBOR_CODESIGN_P12=$(cat "$dir/one/p12") "$dir/one/sign.sh" "$file"
	want="designated => identifier \"io.github.hundajejlols.macharbor\" and certificate leaf = H\"$(cat "$dir/one/certificate.sha1")\""
	[ "$(requirement "$file")" = "$want" ] || fail "the requirement is $(requirement "$file")"
done

if MACHARBOR_CODESIGN_P12=$(cat "$dir/two/p12") "$dir/one/sign.sh" "$file" 2>/dev/null; then
	fail "a different certificate was accepted"
fi
if MACHARBOR_CODESIGN_P12='' "$dir/one/sign.sh" "$file" 2>/dev/null; then
	fail "a missing certificate was accepted"
fi
[ "$(security list-keychains -d user)" = "$keychains" ] || fail "the keychain search list changed"
echo "ok"
