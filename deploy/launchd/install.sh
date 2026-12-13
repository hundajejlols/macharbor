#!/bin/sh
# Installs MacHarbor as a launchd user agent for the current user.
#
# The agent starts `macharbor serve` when the user logs in and starts it again
# if it exits with an error (a crash, a port in use, no password set yet),
# every 10 seconds until it runs. A clean stop (exit code 0, e.g. after SIGTERM)
# is not restarted. It is a user agent, not a system daemon, because OrbStack
# only runs inside a logged-in user session. To start after a reboot without
# anyone at the Mac, turn on automatic login for this user (see README.md).
#
# Usage: deploy/launchd/install.sh /path/to/macharbor [serve flags...]
# Example: deploy/launchd/install.sh "$HOME/macharbor/macharbor" --allow-tailscale
# Use absolute paths in flags: the agent runs in the binary's directory.
set -eu

LABEL="com.macharbor.serve"

if [ "$#" -lt 1 ]; then
	echo "usage: $0 /path/to/macharbor [serve flags...]" >&2
	exit 2
fi

if [ ! -f "$1" ] || [ ! -x "$1" ]; then
	echo "error: $1 is not an executable file" >&2
	exit 1
fi
DIR=$(cd "$(dirname "$1")" && pwd -P)
BIN="$DIR/$(basename "$1")"
shift

LOG="$DIR/macharbor.log"
AGENTS="$HOME/Library/LaunchAgents"
PLIST="$AGENTS/$LABEL.plist"
DOMAIN="gui/$(id -u)"
# launchd starts agents with a minimal PATH; MacHarbor needs the orb and docker CLIs.
AGENT_PATH="/opt/homebrew/bin:/usr/local/bin:$HOME/.orbstack/bin:/usr/bin:/bin:/usr/sbin:/sbin"

xml() {
	printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'
}

args="		<string>$(xml "$BIN")</string>
		<string>serve</string>"
for a in "$@"; do
	args="$args
		<string>$(xml "$a")</string>"
done

mkdir -p "$AGENTS"
tmp=$(mktemp "$AGENTS/.$LABEL.XXXXXX")
trap 'rm -f "$tmp"' EXIT INT TERM
cat >"$tmp" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>$LABEL</string>
	<key>ProgramArguments</key>
	<array>
$args
	</array>
	<key>WorkingDirectory</key>
	<string>$(xml "$DIR")</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>$(xml "$AGENT_PATH")</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>StandardOutPath</key>
	<string>$(xml "$LOG")</string>
	<key>StandardErrorPath</key>
	<string>$(xml "$LOG")</string>
</dict>
</plist>
EOF
plutil -lint "$tmp" >/dev/null
chmod 644 "$tmp"
mv "$tmp" "$PLIST"
trap - EXIT INT TERM

# The log can contain client addresses; keep it private to the user.
(umask 077 && : >>"$LOG")
chmod 600 "$LOG"

if ! launchctl print "$DOMAIN" >/dev/null 2>&1; then
	echo "installed $PLIST"
	echo "no login session for this user right now; MacHarbor will start at the next login"
	exit 0
fi

# Stop a running copy and wait until launchd forgets it: bootout returns before
# the old process has exited (MacHarbor saves its metrics on shutdown).
stop_agent() {
	if launchctl print "$DOMAIN/$1" >/dev/null 2>&1; then
		launchctl bootout "$DOMAIN/$1" 2>/dev/null || true
		i=0
		while launchctl print "$DOMAIN/$1" >/dev/null 2>&1; do
			i=$((i + 1))
			if [ "$i" -gt 30 ]; then
				echo "error: the previous agent $1 did not stop within 15 seconds" >&2
				exit 1
			fi
			sleep 0.5
		done
	fi
}

stop_agent "$LABEL"

launchctl enable "$DOMAIN/$LABEL"
n=0
until launchctl bootstrap "$DOMAIN" "$PLIST" 2>/dev/null; do
	n=$((n + 1))
	if [ "$n" -ge 3 ]; then
		echo "error: launchctl bootstrap failed; try: launchctl bootstrap $DOMAIN $PLIST" >&2
		exit 1
	fi
	sleep 1
done

echo "installed $PLIST"
echo "log: $LOG"
echo "status: launchctl print $DOMAIN/$LABEL"
echo "restart: launchctl kickstart -k $DOMAIN/$LABEL"
