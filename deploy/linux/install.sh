#!/bin/sh
# Installs the MacHarbor service on a Linux device, such as a Raspberry Pi, so
# that a MacHarbor panel on a Mac can manage its containers. Run it again to
# update; the pairing stays.
#
# Usage: sudo sh install.sh [--with-docker] [--version v1.2.3] [--from <url or folder>]
#
# Nothing is installed or started before the signature of the release is checked.
# The service can use Docker, which is as much as being root on this device. It
# accepts only the panel that you pair it with.
set -eu

RELEASES="https://github.com/hundajejlols/macharbor/releases"
NAME="macharbor-agent"
BIN="/usr/local/bin/$NAME"
UNIT="/etc/systemd/system/$NAME.service"
ACCOUNT="macharbor"

# The public key that checks every release, the same one as in
# internal/update/releasekey.go. It is not a secret.
release_key() {
	cat <<'EOF'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAlf5+X3k9h8tqml9ZqYLZRerW86KWyUdGu6nv2WJ8og8=
-----END PUBLIC KEY-----
EOF
}

fail() {
	echo "Error: $*" >&2
	exit 1
}

fetch() { # file
	case "$from" in
	http://* | https://*)
		if command -v curl >/dev/null 2>&1; then
			curl -fsSL --retry 2 -o "$tmp/$1" "$from/$1"
		else
			wget -q -O "$tmp/$1" "$from/$1"
		fi
		;;
	*) cp "$from/$1" "$tmp/$1" ;;
	esac || fail "could not get $1 from $from"
}

check_docker() {
	docker compose version >/dev/null 2>&1 && return 0
	if [ "$with_docker" = yes ]; then
		echo "Installing Docker and Docker Compose..."
		if [ -x /boot/dietpi/dietpi-software ]; then
			G_INTERACTIVE=0 /boot/dietpi/dietpi-software install 134 # Compose brings Docker with it
		else
			command -v curl >/dev/null 2>&1 || fail "curl is missing: apt install curl"
			curl -fsSL -o "$tmp/get-docker.sh" https://get.docker.com || fail "could not get the installer of Docker"
			sh "$tmp/get-docker.sh"
		fi
		docker compose version >/dev/null 2>&1 || fail "Docker was not installed"
		return 0
	fi
	if command -v docker >/dev/null 2>&1; then
		echo "Docker is here, but Docker Compose is missing." >&2
	else
		echo "Docker is missing." >&2
	fi
	if [ -x /boot/dietpi/dietpi-software ]; then
		echo "Install both with: sudo dietpi-software install 134" >&2
	else
		echo "See https://docs.docker.com/engine/install/" >&2
	fi
	fail "nothing was changed. Or run this again with --with-docker."
}

running() { # the service stays up for a few seconds
	i=0
	while [ "$i" -lt 4 ]; do
		sleep 1
		systemctl is-active --quiet "$NAME" || return 1
		i=$((i + 1))
	done
}

# Everything is in a function, so that a download that breaks off runs nothing.
main() {
	with_docker=no
	version=
	from=
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--with-docker) with_docker=yes ;;
		--version)
			[ "$#" -gt 1 ] || fail "--version needs a value"
			version=$2
			shift
			;;
		--from)
			[ "$#" -gt 1 ] || fail "--from needs a value"
			from=$2
			shift
			;;
		*) fail "unknown option $1" ;;
		esac
		shift
	done
	if [ -z "$from" ]; then
		from="$RELEASES/latest/download"
		[ -z "$version" ] || from="$RELEASES/download/$version"
	fi

	[ "$(uname -s)" = Linux ] || fail "this is for Linux. On a Mac, install MacHarbor itself."
	[ "$(id -u)" = 0 ] || fail "run this with sudo"
	[ -d /run/systemd/system ] || fail "this system does not use systemd"
	[ "$(getconf LONG_BIT)" = 64 ] || fail "a 64-bit system is needed. A Raspberry Pi 3 or newer can run one."
	case "$(uname -m)" in
	aarch64 | arm64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "this processor is not supported: $(uname -m)" ;;
	esac
	for tool in openssl sha256sum; do
		command -v "$tool" >/dev/null 2>&1 || fail "$tool is missing: apt install openssl coreutils"
	done

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' INT TERM
	check_docker

	file="$NAME-linux-$arch"
	echo "Getting the service..."
	fetch SHA256SUMS
	fetch SHA256SUMS.sig
	fetch "$file"
	release_key >"$tmp/key.pem"
	tr -d ' \n\r' <"$tmp/SHA256SUMS.sig" | openssl base64 -d -A >"$tmp/sig" 2>/dev/null || true
	openssl pkeyutl -verify -pubin -inkey "$tmp/key.pem" -rawin -in "$tmp/SHA256SUMS" -sigfile "$tmp/sig" >/dev/null 2>&1 ||
		fail "the signature of the release is not right. Nothing was installed."
	want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
	have=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
	[ -n "$want" ] && [ "$want" = "$have" ] || fail "$file is damaged. Nothing was installed."

	if ! id "$ACCOUNT" >/dev/null 2>&1; then
		useradd --system --user-group --home-dir "/var/lib/$NAME" --no-create-home --shell /usr/sbin/nologin "$ACCOUNT"
	fi
	usermod -aG docker "$ACCOUNT"

	# The file is replaced and not written over, because it may be running.
	rm -f "$BIN.old"
	[ ! -f "$BIN" ] || cp -p "$BIN" "$BIN.old"
	install -m 755 "$tmp/$file" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	cat >"$UNIT.new" <<EOF
[Unit]
Description=MacHarbor service for this device
Documentation=https://github.com/hundajejlols/macharbor
Wants=network-online.target
After=network-online.target docker.service

[Service]
User=$ACCOUNT
StateDirectory=$NAME
StateDirectoryMode=0700
ExecStart=$BIN run
Restart=always
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
EOF
	mv -f "$UNIT.new" "$UNIT"
	systemctl daemon-reload
	systemctl enable --quiet "$NAME"
	systemctl restart "$NAME" || true
	if ! running; then
		journalctl -u "$NAME" -n 5 --no-pager -o cat >&2 || true
		if [ -f "$BIN.old" ]; then
			mv -f "$BIN.old" "$BIN"
			systemctl restart "$NAME" || true
			fail "the new version does not run, so the one before is back."
		fi
		systemctl disable --quiet --now "$NAME" || true
		fail "the service does not run."
	fi
	rm -f "$BIN.old"

	echo "Installed: $("$BIN" version)"
	echo
	if "$BIN" status | grep -q '^Paired'; then
		echo "This device is still paired with your panel."
	else
		"$BIN" pair
	fi
}

main "$@"
