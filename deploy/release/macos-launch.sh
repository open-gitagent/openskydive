#!/bin/sh
# What OpenSkydive.app runs when it is opened: it starts the Console and
# Comm Head on this Mac and opens the Console's page. Opened again while
# it runs, it asks whether to show the page or to stop.
#
# The model's key is asked for once and kept in the person's keychain.
set -eu

res=$(cd "$(dirname "$0")/../Resources" && pwd)
home="$HOME/Library/Application Support/OpenSkydive"
page=http://127.0.0.1:8000
service=run.openskydive.openai-key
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

key=$(security find-generic-password -s "$service" -w 2>/dev/null || true)
if [ -z "$key" ]; then
	key=$(ask 'text returned of (display dialog "Paste your OpenAI API key. It is kept in your keychain and used for the agent and for speech." default answer "" with hidden answer with title "OpenSkydive")')
	[ -n "$key" ] || exit 0
	security add-generic-password -U -a "$USER" -s "$service" -w "$key"
fi

OPENAI_API_KEY="$key" OPENSKYDIVE_HOME="$home" sh "$res/deploy/quickstart/quickstart.sh" >"$home/start.log" 2>&1 &
echo $! >"$home/pid"
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
	curl -fsS -o /dev/null "$page/api/agents" 2>/dev/null && break
	sleep 0.5
done
if curl -fsS -o /dev/null "$page/" 2>/dev/null; then
	open "$page"
else
	ask "display dialog \"OpenSkydive did not start. See $home/start.log\" buttons {\"OK\"} with title \"OpenSkydive\"" >/dev/null
fi
wait
