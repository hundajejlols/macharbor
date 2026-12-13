#!/bin/sh
# Stops the MacHarbor launchd user agent and removes it. The binary, its log and
# its data directory are left in place.
set -eu

LABEL="com.macharbor.serve"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
DOMAIN="gui/$(id -u)"

if launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; then
	launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
	echo "stopped $LABEL"
fi
if [ -f "$PLIST" ]; then
	rm -f "$PLIST"
	echo "removed $PLIST"
fi
