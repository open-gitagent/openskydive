#!/bin/sh
# What OpenSkydive.app runs when it is opened: it starts the Console and
# Comm Head on this Mac and opens the Console's page. Opened again while
# it runs, it asks whether to show the page or to stop.
#
# The page asks for the model's key and the system's permissions the first
# time.
set -eu

res=$(cd "$(dirname "$0")/../Resources" && pwd)
home="$HOME/Library/Application Support/OpenSkydive"
# Ports of its own: 8000 and 8080, the quick start's, are often held by
# another program on a person's Mac, and then nothing here would start.
console=127.0.0.1:47800
commhead=127.0.0.1:47880
page=http://$console
mkdir -p "$home"

# ask shows a dialog and prints the button or the text the person gave.
ask() {
	osascript -e "$1" 2>/dev/null || true
}

if curl -fsS -o /dev/null "$page/" 2>/dev/null; then
	choice=$(ask 'button returned of (display dialog "OpenSkydive is running." buttons {"Stop", "Open"} default button "Open" with title "OpenSkydive")')
	if [ "$choice" = "Stop" ] && [ -f "$home/pid" ]; then
		kill "$(cat "$home/pid")" 2>/dev/null || true
	elif [ "$choice" = "Open" ]; then
		open "$page"
	fi
	exit 0
fi

OPENSKYDIVE_HOME="$home" CONSOLE_ADDR="$console" COMMHEAD_ADDR="$commhead" \
	sh "$res/deploy/quickstart/quickstart.sh" >"$home/start.log" 2>&1 &
echo $! >"$home/pid"

# It has started once the Console holds this computer: the Console alone
# answers a moment before, also when Comm Head did not start.
started=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
	if curl -fsS "$page/api/computers" 2>/dev/null | grep -q '"id"'; then
		started=yes
		break
	fi
	sleep 0.5
done
if [ -n "$started" ]; then
	open "$page"
else
	ask "display dialog \"OpenSkydive did not start. See $home/start.log\" buttons {\"OK\"} with title \"OpenSkydive\"" >/dev/null
fi
wait
