#!/bin/sh
# Creates the certificate that signs the MacHarbor binaries, stores it as a
# secret of the public repository and writes its SHA-1 to certificate.sha1. The
# private key is never shown and does not stay on this Mac.
#
# macOS remembers permissions, such as access to a folder, by this certificate.
# With a new one macOS asks every user again, so run this only once.
#
# Usage: create-certificate.sh          store the certificate with gh
#        create-certificate.sh FILE     write it to FILE instead (tests)
set -eu
repo=hundajejlols/macharbor
secret=MACHARBOR_CODESIGN_P12
here=$(cd "$(dirname "$0")" && pwd)
umask 077
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

if [ $# -eq 0 ]; then
	names=$(gh secret list -R "$repo")
	if echo "$names" | grep -q "^$secret"; then
		echo "The certificate exists already. Nothing was changed." >&2
		exit 1
	fi
fi

cat > "$dir/config" <<'CONFIG'
[req]
prompt = no
distinguished_name = name
x509_extensions = usage
[name]
CN = MacHarbor
[usage]
basicConstraints = critical, CA:false
keyUsage = critical, digitalSignature
extendedKeyUsage = critical, codeSigning
CONFIG
/usr/bin/openssl req -x509 -newkey rsa:3072 -sha256 -nodes -days 10950 -config "$dir/config" \
	-keyout "$dir/key" -out "$dir/cert" 2>/dev/null
# The format needs a password. It protects nothing here: the whole file is the secret.
/usr/bin/openssl pkcs12 -export -inkey "$dir/key" -in "$dir/cert" -name MacHarbor \
	-passout pass:macharbor -out "$dir/p12"
/usr/bin/base64 -i "$dir/p12" > "$dir/p12.base64"

if [ $# -eq 0 ]; then
	gh secret set "$secret" -R "$repo" < "$dir/p12.base64"
else
	cp "$dir/p12.base64" "$1"
fi
umask 022
/usr/bin/openssl x509 -in "$dir/cert" -outform DER | /usr/bin/shasum | cut -d ' ' -f 1 > "$here/certificate.sha1"
echo "Done. The certificate's public SHA-1 is in tools/codesign/certificate.sha1."
