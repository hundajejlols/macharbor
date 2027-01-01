#!/bin/sh
# Tests install.sh and uninstall.sh on a throwaway Linux system with Docker and
# Docker Compose. It installs and removes the service for real.
#
# Usage: sudo deploy/linux/test.sh <macharbor-agent binary for this system>
set -eu

bin=$(readlink -f "$1")
here=$(cd "$(dirname "$0")" && pwd)
[ ! -e /usr/local/bin/macharbor-agent ] || { echo "the service is installed here, not touching it" >&2; exit 1; }
t=$(mktemp -d)
trap 'sh "$here/uninstall.sh" --purge >/dev/null 2>&1 || true; rm -rf "$t"' EXIT

case "$(uname -m)" in aarch64 | arm64) arch=arm64 ;; *) arch=amd64 ;; esac
file="macharbor-agent-linux-$arch"
failures=0
ok() { # text, command...
	text=$1
	shift
	if "$@" >"$t/check" 2>&1; then echo "ok    $text"; else
		echo "FAIL  $text"
		cat "$t/check" "$t/out" 2>/dev/null
		failures=$((failures + 1))
	fi
}
no() { ! "$@"; }

# A release signed with a key made for this test.
openssl genpkey -algorithm ed25519 -out "$t/key"
pub=$(openssl pkey -in "$t/key" -pubout | sed '/-----/d')
sed "/^-----BEGIN PUBLIC KEY/{n;s|.*|$pub|;}" "$here/install.sh" >"$t/install.sh"
release() { # folder, binary
	mkdir -p "$1"
	cp "$2" "$1/$file"
	(cd "$1" && sha256sum "$file" >SHA256SUMS)
	openssl pkeyutl -sign -inkey "$t/key" -rawin -in "$1/SHA256SUMS" -out "$1/raw"
	openssl base64 -A -in "$1/raw" -out "$1/SHA256SUMS.sig"
}
run() { sh "$t/install.sh" --from "$1" >"$t/out" 2>&1; }
id_of() { sha256sum /var/lib/macharbor-agent/identity.pem; }

release "$t/good" "$bin"

cp -R "$t/good" "$t/changed" && echo x >>"$t/changed/$file"
ok "a changed file is refused" no run "$t/changed"
(cd "$t/changed" && sha256sum "$file" >SHA256SUMS)
ok "changed checksums are refused" no run "$t/changed"
cp -R "$t/good" "$t/unsigned" && rm "$t/unsigned/SHA256SUMS.sig"
ok "a release without a signature is refused" no run "$t/unsigned"
ok "the key of the project refuses a stranger's release" no sh "$here/install.sh" --from "$t/good"
ok "nothing was installed so far" no test -e /usr/local/bin/macharbor-agent

mkdir "$t/bin" && printf '#!/bin/sh\nexit 1\n' >"$t/bin/docker" && chmod +x "$t/bin/docker"
ok "without Docker Compose nothing is installed" no env PATH="$t/bin:$PATH" sh "$t/install.sh" --from "$t/good"
ok "still nothing" no test -e /etc/systemd/system/macharbor-agent.service

ok "install" run "$t/good"
ok "it shows a code" grep -qE 'Code: +[0-9A-Z]{4}(-[0-9A-Z]{4}){3}' "$t/out"
ok "the service runs" systemctl is-active --quiet macharbor-agent
ok "it is not root" test "$(ps -o user= -C macharbor-agent | head -1)" = macharbor
ok "it starts with the system" systemctl is-enabled --quiet macharbor-agent
ok "its folder is private" test "$(stat -c '%a %U' /var/lib/macharbor-agent)" = "700 macharbor"
ok "it can use Docker" runuser -u macharbor -- docker version

before=$(id_of)
ok "install again" run "$t/good"
ok "the identity stays" test "$before" = "$(id_of)"

printf '#!/bin/sh\nexit 1\n' >"$t/broken-binary" && chmod +x "$t/broken-binary"
release "$t/broken" "$t/broken-binary"
ok "a version that does not run is refused" no run "$t/broken"
ok "the one before is back" systemctl is-active --quiet macharbor-agent

ok "uninstall" sh "$here/uninstall.sh"
ok "the program is gone" no test -e /usr/local/bin/macharbor-agent
ok "the data stays" test -d /var/lib/macharbor-agent
ok "uninstall with the data" sh "$here/uninstall.sh" --purge
ok "the data is gone" no test -e /var/lib/macharbor-agent
ok "the account is gone" no id macharbor

[ "$failures" = 0 ] || { echo "$failures failed" >&2; exit 1; }
echo "all passed"
