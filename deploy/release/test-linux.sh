#!/bin/sh
# Tests the Linux package inside the Linux desktop's container: installs
# it as a person would, from the desktop session, checks it runs, then
# uninstalls it and checks nothing is left; then the same, with an update
# between, where XDG_DATA_HOME names the folder. The start at sign-in itself,
# by the desktop's autostart list, is not tried here.
#
# make builds the package and the container, mounts dist/<version> at
# /dist and this script at /test.sh, and runs it:
#
#   make package-test-linux
#
# Inside the container, the call is:
#
#   sh /test.sh openskydive-v0.4.0-linux-arm64.tar.gz
set -eu
package=$1

# A desktop session: an X display (Xvfb), a session bus and a window
# manager, as a person's sign-in would give.
export DISPLAY=:99 HOME=/tmp/home XDG_RUNTIME_DIR=/tmp/run
mkdir -p "$HOME" "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
Xvfb :99 -screen 0 1280x800x24 -ac -nolisten tcp &
for _ in $(seq 1 50); do xdpyinfo >/dev/null 2>&1 && break; sleep 0.1; done
eval "$(dbus-launch --sh-syntax)"
export DBUS_SESSION_BUS_ADDRESS
fluxbox >/tmp/fluxbox.log 2>&1 &

# Install from the unpacked package, keeping what it prints, then check
# the folder, the programs, commhead.env and its mode (600), the access
# token it made (48 characters) and the autostart entry.
cd /tmp
tar -xzf "/dist/$package"
status=0
"./${package%.tar.gz}/install.sh" >/tmp/install.out || status=$?
cat /tmp/install.out
test "$status" = 0
dir=$HOME/.local/share/openskydive
autostart=$HOME/.config/autostart/openskydive.desktop
test -x "$dir/commhead" && test -x "$dir/desktop-driver" && grep -q '^COMMHEAD_ADDR=' "$dir/commhead.env"
test "$(stat -c %a "$dir/commhead.env")" = 600
token=$(sed -n 's/^COMMHEAD_TOKEN=//p' "$dir/commhead.env")
test ${#token} = 48
grep -q "^Exec=\"$dir/start.sh\"$" "$autostart"
# The install printed the token it made and the fingerprint commhead
# fingerprint gives, which the Console is to pin.
fingerprint=$("$dir/commhead" fingerprint)
grep -q "^  its access token $token$" /tmp/install.out
grep -q "^  its fingerprint  $fingerprint$" /tmp/install.out
# Comm Head answers over https alone, with the certificate of that
# fingerprint, the token asked for; its driver running and its build the
# package's version, taken from the archive's name.
version=$(echo "$package" | sed -e 's/^openskydive-//' -e 's/-linux-[a-z0-9]*\.tar\.gz$//')
python3 - "$version" "$token" "$fingerprint" <<'EOF'
# Waits up to 20 seconds for Comm Head's health to say its driver runs,
# as Comm Head answers while the driver is still starting, then checks it.
# The certificate is checked by its fingerprint, as the Console does.
import hashlib, http.client, json, ssl, sys, time
version, token, fingerprint = sys.argv[1:4]
context = ssl.create_default_context()
context.check_hostname = False
context.verify_mode = ssl.CERT_NONE

def ask(headers):
    """Asks Comm Head's health; gives the status, the body and the certificate's fingerprint."""
    c = http.client.HTTPSConnection("127.0.0.1", 8080, context=context, timeout=1)
    try:
        c.request("GET", "/v1/health", headers=headers)
        sent = hashlib.sha256(c.sock.getpeercert(binary_form=True)).hexdigest()
        r = c.getresponse()
        return r.status, r.read(), sent
    finally:
        c.close()

health = None
for _ in range(40):
    try:
        status, body, sent = ask({"Authorization": "Bearer " + token})
        health = json.loads(body)
        if status == 200 and health["driver"] == "running":
            break
    except (OSError, ValueError):
        pass
    time.sleep(0.5)
else:
    sys.exit("Comm Head's driver was not running within 20 seconds; its last health: %s" % health)
if sent != fingerprint:
    sys.exit("Comm Head's certificate is %s, want %s" % (sent, fingerprint))
if health["build"] != version:
    sys.exit("health %s, want build %s" % (health, version))
if ask({})[0] != 401:
    sys.exit("Comm Head answered without its access token")
print("health:", health)
EOF

# Uninstall: the folder and the autostart entry gone, Comm Head stopped.
"$dir/uninstall.sh"
sleep 1
test ! -e "$dir" && test ! -e "$autostart"
if pgrep -f "$dir/commhead" >/dev/null; then
  echo "package-test-linux: Comm Head still runs after the uninstall" >&2
  exit 1
fi

# The folder named another way than start.sh runs Comm Head from:
# XDG_DATA_HOME with a trailing slash names "$HOME/data//openskydive",
# while Comm Head runs as "$HOME/data/openskydive/commhead serve".
# An update stops the Comm Head running (a new one takes its place), and
# the uninstall stops it too. Then, installed with XDG_DATA_HOME set, the
# uninstall run without it still finds the folder and stops Comm Head.
export XDG_DATA_HOME=$HOME/data/
dir=$HOME/data/openskydive
running="^$dir/commhead serve$"
"./${package%.tar.gz}/install.sh" >/dev/null
first=$(pgrep -f "$running")
"./${package%.tar.gz}/install.sh" >/dev/null
if pgrep -f "$running" | grep -qx "$first"; then
  echo "package-test-linux: the update left Comm Head $first running" >&2
  exit 1
fi
"$dir/uninstall.sh"
test ! -e "$dir" && test ! -e "$autostart"
if pgrep -f "$running" >/dev/null; then
  echo "package-test-linux: Comm Head still runs after the uninstall with XDG_DATA_HOME=$XDG_DATA_HOME" >&2
  exit 1
fi
export XDG_DATA_HOME=$HOME/data
"./${package%.tar.gz}/install.sh" >/dev/null
(unset XDG_DATA_HOME && "$dir/uninstall.sh")
test ! -e "$dir" && test ! -e "$autostart"
if pgrep -f "$running" >/dev/null; then
  echo "package-test-linux: Comm Head still runs after an uninstall without XDG_DATA_HOME" >&2
  exit 1
fi
echo "package-test-linux: passed"
