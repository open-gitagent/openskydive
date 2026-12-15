#!/bin/sh
# Tests the Console's image: builds it and starts it with Postgres from
# compose.yaml, checks it, and removes it all as it ends, the database's
# volume included. Needs Docker. It runs as a compose project of its own,
# so a Console already running is not touched.
#
# Run it from the repository's root:
#
#   make console-image-test
#   sh deploy/console/test.sh
#
# The checks: the page is served, the API refuses a call without the
# access token and answers one with it, and a computer added is kept
# across a restart of the Console.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
project=osd-console-test
port=18800

# Made-up secrets, in a temporary settings file.
settings=$(mktemp)
cat >"$settings" <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 16)
CONSOLE_KEY=$(openssl rand -hex 32)
CONSOLE_TOKEN=$(openssl rand -hex 24)
CONSOLE_PORT=$port
VERSION=test
EOF
token=$(sed -n 's/^CONSOLE_TOKEN=//p' "$settings")
# compose runs docker compose on this test's own project and settings.
compose() { docker compose -p "$project" -f "$here/compose.yaml" --env-file "$settings" "$@"; }
# Whatever happens, remove the containers, the volume and the settings.
trap 'compose down -v >/dev/null 2>&1; rm -f "$settings"' EXIT

# Build and start, waiting for Postgres to be healthy.
compose up -d --build --wait
url=http://127.0.0.1:$port

# answers prints the status of a call to path on the Console, with the
# access token when the second argument is "token".
answers() {
  if [ "${2:-}" = token ]; then
    curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "$url$1"
  else
    curl -s -o /dev/null -w '%{http_code}' "$url$1"
  fi
}

# The Console listens once its database is ready, a moment after its
# container runs.
for _ in $(seq 1 30); do
  test "$(answers /)" = 200 && break
  sleep 1
done
# The page, the API without and with the token.
test "$(answers /)" = 200 || { echo "console-test: the page is not served" >&2; exit 1; }
test "$(answers /api/computers)" = 401 || { echo "console-test: the API answers without the token" >&2; exit 1; }
test "$(answers /api/computers token)" = 200 || { echo "console-test: the API refuses its token" >&2; exit 1; }
# A computer added, the Console restarted, the computer still listed.
# Its fingerprint is given, so the Console does not reach for the
# computer to read it; changes are sent as JSON, which the Console asks.
curl -sf -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
  -d '{"name":"Kept computer","address":"https://10.0.0.1:8080","cert_sha256":"'"$(openssl rand -hex 32)"'"}' "$url/api/computers" >/dev/null
compose restart console >/dev/null
for _ in $(seq 1 30); do
  test "$(answers /api/computers token)" = 200 && break
  sleep 1
done
curl -sf -H "Authorization: Bearer $token" "$url/api/computers" | grep -q '"Kept computer"' ||
  { echo "console-test: the computer was not kept across a restart" >&2; exit 1; }
echo "console-test: passed"
