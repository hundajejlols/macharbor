#!/bin/sh
# Removes the MacHarbor service from a Linux device. Containers keep running, and
# so do their volumes and folders. The Compose files of projects made from the
# panel stay in /var/lib/macharbor-agent; --purge deletes them too.
#
# Usage: sudo sh uninstall.sh [--purge]
set -eu

NAME="macharbor-agent"
BIN="/usr/local/bin/$NAME"
DATA="/var/lib/$NAME"

main() {
	case "${1:-}" in
	"" | --purge) ;;
	*)
		echo "usage: uninstall.sh [--purge]" >&2
		exit 2
		;;
	esac
	if [ "$(id -u)" != 0 ]; then
		echo "Error: run this with sudo" >&2
		exit 1
	fi
	systemctl disable --quiet --now "$NAME" 2>/dev/null || true
	if [ -x "$BIN" ] && [ -d "$DATA" ]; then
		"$BIN" unpair >/dev/null || true
	fi
	rm -f "/etc/systemd/system/$NAME.service" "$BIN" "$BIN.old" "$BIN.new"
	systemctl daemon-reload
	if [ "${1:-}" = --purge ]; then
		rm -rf "$DATA"
		userdel macharbor 2>/dev/null || true
		echo "Removed the service and its data. Containers keep running."
	else
		echo "Removed the service. Containers keep running. Its data is still in $DATA."
	fi
}

main "$@"
