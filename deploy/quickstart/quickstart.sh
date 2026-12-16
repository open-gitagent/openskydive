#!/bin/sh
# Starts OpenSkydive on this computer alone, for trying it out: Comm Head
# and the Console on loopback, this computer added to the Console, and an
# agent in the live harness ready to chat with.
#
# The model's key is entered on the page's Setup screen the first time,
# and kept in a file here that only this user reads: the Console writes
# it, and Comm Head reads it as its local vault. A key in OPENAI_API_KEY or
# ANTHROPIC_API_KEY is entered for the person. The Console keeps its
# records in memory, so they are gone when this stops. Ctrl+C stops both
# programs.
set -eu

root=$(cd "$(dirname "$0")/../.." && pwd)
home="${OPENSKYDIVE_HOME:-$HOME/.openskydive}"
console="${CONSOLE_ADDR:-127.0.0.1:8000}"
commhead="${COMMHEAD_ADDR:-127.0.0.1:8080}"

umask 077
mkdir -p "$home"
[ -f "$home/token" ] || openssl rand -hex 24 >"$home/token"
token=$(cat "$home/token")

pids=""
trap 'kill $pids 2>/dev/null' EXIT
trap 'exit 0' INT TERM

COMMHEAD_ADDR="$commhead" COMMHEAD_TOKEN="$token" COMMHEAD_SESSIONS="$home/sessions" \
	COMMHEAD_VAULT=local COMMHEAD_VAULT_KEYS="$home/keys.json" \
	"$root/bin/commhead" serve >"$home/commhead.log" 2>&1 &
pids="$pids $!"
CONSOLE_ADDR="$console" CONSOLE_KEYS_FILE="$home/keys.json" CONSOLE_WEB="$root/web/dist" \
	"$root/bin/console" serve >"$home/console.log" 2>&1 &
pids="$pids $!"

# Comm Head says its certificate's fingerprint as it starts; the Console
# pins it.
fingerprint=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
	fingerprint=$(sed -n 's/.*certificate.s fingerprint \([0-9a-f]*\).*/\1/p' "$home/commhead.log" | head -1)
	[ -n "$fingerprint" ] && curl -fsS -o /dev/null "http://$console/" 2>/dev/null && break
	sleep 0.5
done
[ -n "$fingerprint" ] || { echo "Comm Head did not start: see $home/commhead.log" >&2; exit 1; }

post() {
	curl -fsS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary @- "http://$console$1"
}
printf '{"name":"this computer","address":"https://%s","access_token":"%s","cert_sha256":"%s"}' "$commhead" "$token" "$fingerprint" |
	post /api/computers || { echo "the Console did not take this computer: see $home/console.log" >&2; exit 1; }

# enter gives the Console the key $2 for the connector $1, as the Setup
# screen does: it goes in the request's body, never on a command line.
enter() {
	printf '{"key":"%s"}' "$2" |
		curl -fsS -o /dev/null -X PUT -H 'Content-Type: application/json' --data-binary @- "http://$console/api/setup/keys/$1" ||
		echo "the $1 key was not taken: enter it on the Setup screen" >&2
}
[ -z "${OPENAI_API_KEY:-}" ] || enter openai "$OPENAI_API_KEY"
[ -z "${ANTHROPIC_API_KEY:-}" ] || enter anthropic "$ANTHROPIC_API_KEY"

# A packaged copy holds the agent ready to send, so it needs no python.
if [ -f "$root/agents/operator.json" ]; then
	post /api/agents <"$root/agents/operator.json"
elif command -v python3 >/dev/null; then
	python3 - "$root/agents/operator" <<'PY' | post /api/agents
import json, pathlib, sys
folder = pathlib.Path(sys.argv[1])
files = {name: (folder / name).read_text() for name in ("agent.yaml", "SOUL.md", "RULES.md")}
print(json.dumps({"model": "openai:gpt-realtime-2.1", "harness": "live", "files": files}))
PY
else
	echo "no python3 here, so no agent was added: add one on the Agents screen, with the harness Live"
fi

echo "OpenSkydive is running: open http://$console. It asks for your model key the first time."
echo "Where the system asks, let this terminal control the computer and record the screen."
echo "Logs are in $home. Ctrl+C stops it."
wait
