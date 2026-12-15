#!/bin/sh
# Installs the desktop agent on this macOS or Linux computer for the person
# running it: Comm Head, the desktop driver and gitagent, from the unpacked
# package this script sits in.
#
# Run it from the unpacked package, in a terminal, as the person (or robot)
# the agent will work as. No sudo is needed. On Linux, run it from a
# terminal inside the desktop session so Comm Head starts at once:
#
#   tar -xzf openskydive-v0.4.0-darwin-arm64.tar.gz
#   cd openskydive-v0.4.0-darwin-arm64
#   ./install.sh
#
# Run it again from a newer package to update; commhead.env is kept.
#
# The steps, in order:
#  1. find the folder for this system;
#  2. check every file against SHA256SUMS;
#  3. stop a Comm Head already running;
#  4. copy the programs in;
#  5. write commhead.env the first time, and an access token into it when
#     it holds none long enough;
#  6. read the fingerprint of Comm Head's certificate, made the first time;
#  7. register the driver as the browser extension's native messaging
#     host, for each browser on the computer;
#  8. start Comm Head now and at each sign-in: a launch agent on macOS,
#     the desktop's autostart list on Linux;
#  9. wait for Comm Head to answer, and print what the Console needs to
#     add this computer: its access token and its fingerprint.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
label=run.openskydive.commhead

# 1. The folder: in the person's own Library on macOS, in their data folder
# on Linux (~/.local/share unless XDG_DATA_HOME says otherwise).
case $(uname -s) in
Darwin) dir="$HOME/Library/Application Support/OpenSkydive" ;;
Linux) dir="${XDG_DATA_HOME:-$HOME/.local/share}/openskydive" ;;
*)
  echo "install.sh: this is $(uname -s); on Windows, run install.ps1" >&2
  exit 1
  ;;
esac
# The folder written the way start.sh runs Comm Head from it (cd, then
# pwd), so the Comm Head of step 3, the autostart entry and the hosts'
# manifests all name it alike: "/home/x/data//openskydive" is
# "/home/x/data/openskydive". A new folder is made, and written so,
# only in step 4, once the files are checked.
if [ -d "$dir" ]; then dir=$(cd "$dir" && pwd); fi

# 2. Check the files. Linux has sha256sum, macOS shasum; either stops the
# install (set -e) on a file that does not match, before anything changes.
cd "$here"
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c --quiet SHA256SUMS
else
  shasum -a 256 -c --quiet SHA256SUMS
fi

# 3. Stop a running Comm Head, so its programs can be replaced. On macOS
# the launch agent is unloaded first, or launchd would start it again;
# launchctl answers before the agent has gone, so this waits up to 10
# seconds for it. pkill then stops a Comm Head started any other way, and
# this waits up to 10 seconds for it to go. One still running then stops
# the install: it would keep the port, and the new Comm Head never start.
#
# The pattern is the whole command start.sh runs, "<folder>/commhead
# serve", from its start, with the folder's own characters taken as they
# are: a looser one would also stop a person's editor open on
# commhead.env, or a tail of commhead.log.
if [ "$(uname -s)" = Darwin ]; then
  launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    launchctl print "gui/$(id -u)/$label" >/dev/null 2>&1 || break
    sleep 1
  done
fi
running="^$(printf '%s' "$dir" | sed 's/[][\\.*^$+?(){}|]/\\&/g')/commhead serve$"
pkill -f "$running" 2>/dev/null || true
for _ in 1 2 3 4 5 6 7 8 9 10; do
  pgrep -f "$running" >/dev/null 2>&1 || break
  sleep 1
done
if pgrep -f "$running" >/dev/null 2>&1; then
  echo "install.sh: Comm Head still runs as \"$dir/commhead serve\"; stop it, then run this again" >&2
  exit 1
fi

# 4. Copy the programs and scripts in, the folder closed to other people.
# Each is copied beside the old one and then renamed over it, so a program
# is never half written. One the package lacks, such as an older gitagent,
# is removed.
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
chmod 700 "$dir"
for file in commhead desktop-driver gitagent start.sh uninstall.sh; do
  if [ -f "$here/$file" ]; then
    cp "$here/$file" "$dir/$file.next"
    mv -f "$dir/$file.next" "$dir/$file"
    chmod 755 "$dir/$file"
  else
    rm -f "$dir/$file"
  fi
done
rm -rf "$dir/extension"
cp -R "$here/extension" "$dir/extension"

# 5. Write commhead.env the first time only; an update keeps the person's
# settings. Only this person may read it, as the access token is in it.
# start.sh reads it each time Comm Head starts.
#
# Comm Head does not start without an access token of at least 32
# characters. When the file holds none that long (a first install, or one
# from before tokens were needed), a new one is written into it: 48 hex
# digits from the system's random source. A long enough one set by hand is
# kept. made is the new token, printed at the end, as the Console needs it.
settings="$dir/commhead.env"
(
  umask 077
  if [ ! -f "$settings" ]; then
    cat >"$settings" <<'EOF'
# Comm Head's settings: one NAME=value a line, read as it starts.
# The address it listens on: 127.0.0.1 is this computer alone; for the
# Console to reach it, an address on the network, such as 0.0.0.0:8080.
COMMHEAD_ADDR=127.0.0.1:8080
# The computer's vault: azure or aws, with its settings (docs/install.md).
# COMMHEAD_VAULT=
EOF
  fi
)
chmod 600 "$settings"
token=$(sed -n 's/^COMMHEAD_TOKEN=//p' "$settings" | tail -n 1)
made=""
if [ ${#token} -lt 32 ]; then
  made=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')
  token=$made
  (
    umask 077
    grep -v '^COMMHEAD_TOKEN=' "$settings" >"$settings.next" || true
    printf '%s\n' "# The access token the Console gives with each call: at least 32 characters." "COMMHEAD_TOKEN=$token" >>"$settings.next"
  )
  mv -f "$settings.next" "$settings"
fi

# 6. The fingerprint of Comm Head's certificate, which the Console pins.
# commhead fingerprint makes the certificate the first time, in Comm Head's
# own folder (an uninstall keeps it, so the fingerprint stays). It runs
# with commhead.env's settings, as start.sh gives them.
#
# with_settings runs a command with each NAME=value line of commhead.env
# set in its environment as it is, in a subshell, so none stays here.
with_settings() {
  (
    while IFS= read -r line || [ -n "$line" ]; do
      case $line in
      "" | \#*) continue ;;
      *=*) export "${line%%=*}=${line#*=}" ;;
      esac
    done <"$settings"
    exec "$@"
  )
}
fingerprint=$(with_settings "$dir/commhead" fingerprint)

# 7. Register the driver as the browser extension's native messaging host,
# in each browser's own folder for hosts, for the browsers this person has
# (a browser's folder for hosts is made only where the browser's own folder
# is). A browser starts the host only for the extension the manifest
# names: Chrome, Edge, Chromium and Brave by its id, Firefox by its own.
host=run.openskydive.agent
origin=chrome-extension://aolgjgifehloahplohbhbhklfgbdaifd/
if [ "$(uname -s)" = Darwin ]; then
  base="$HOME/Library/Application Support"
  firefox="$base/Mozilla/NativeMessagingHosts"
  set -- "Google/Chrome" "Microsoft Edge" "Chromium" "BraveSoftware/Brave-Browser"
else
  base="${XDG_CONFIG_HOME:-$HOME/.config}"
  firefox="$HOME/.mozilla/native-messaging-hosts"
  set -- "google-chrome" "microsoft-edge" "chromium" "BraveSoftware/Brave-Browser"
fi
for browser in "$@"; do
  [ -d "$base/$browser" ] || continue
  mkdir -p "$base/$browser/NativeMessagingHosts"
  printf '{"name": "%s", "description": "The driver of OpenSkydive", "path": "%s", "type": "stdio", "allowed_origins": ["%s"]}\n' \
    "$host" "$dir/desktop-driver" "$origin" >"$base/$browser/NativeMessagingHosts/$host.json"
done
# Firefox's own folder is there only once it has run: its app counts too.
if [ -d "$base/Firefox" ] || [ -d "$HOME/.mozilla" ] || [ -d "/Applications/Firefox.app" ] || [ -d "/Applications/Firefox Developer Edition.app" ]; then
  mkdir -p "$firefox"
  printf '{"name": "%s", "description": "The driver of OpenSkydive", "path": "%s", "type": "stdio", "allowed_extensions": ["agent@openskydive.run"]}\n' \
    "$host" "$dir/desktop-driver" >"$firefox/$host.json"
fi

# 8. Start Comm Head now and at each sign-in.
#
# macOS: a launch agent, loaded into this person's session. RunAtLoad
# starts it now, KeepAlive starts it again if it stops (at most every 10
# seconds), and Interactive keeps macOS from slowing it down. Comm Head's
# log goes to commhead.log.
#
# Linux: an entry in the desktop's autostart list, which every freedesktop
# desktop reads at sign-in.
started=yes
if [ "$(uname -s)" = Darwin ]; then
  # The programs are not signed yet, and a download's quarantine mark
  # would have Gatekeeper refuse them: it is cleared for these alone.
  xattr -dr com.apple.quarantine "$dir" 2>/dev/null || true
  mkdir -p "$HOME/Library/LaunchAgents"
  plist="$HOME/Library/LaunchAgents/$label.plist"
  cat >"$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key><array><string>$dir/start.sh</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>ProcessType</key><string>Interactive</string>
  <key>StandardErrorPath</key><string>$dir/commhead.log</string>
</dict>
</plist>
EOF
  launchctl bootstrap "gui/$(id -u)" "$plist"
else
  autostart="${XDG_CONFIG_HOME:-$HOME/.config}/autostart"
  mkdir -p "$autostart"
  cat >"$autostart/openskydive.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=OpenSkydive
Comment=Comm Head, which the Console reaches to play workflows on this desktop
Exec="$dir/start.sh"
NoDisplay=true
X-GNOME-Autostart-enabled=true
EOF
  # Started now only from a desktop session, where the driver sees its
  # windows; else at the next sign-in.
  if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
    nohup "$dir/start.sh" >>"$dir/commhead.log" 2>&1 &
  else
    started=""
  fi
fi

# 9. Ask Comm Head's health for up to 20 seconds, over https with its
# access token, at the address in commhead.env. An address on every
# interface ("0.0.0.0:8080", ":8080") is asked on 127.0.0.1. Its
# certificate is not checked here (curl -k): this asks this computer
# itself, and the fingerprint printed below is what the Console pins. The
# token goes to curl on its standard input, never on its command line,
# which other people on the computer can see. Without curl, or when Comm
# Head starts only at the next sign-in, it is not asked.
addr=$(sed -n 's/^COMMHEAD_ADDR=//p' "$settings" | tail -n 1)
addr=$(echo "${addr:-127.0.0.1:8080}" | sed -E 's/^(0\.0\.0\.0|\[::\])?:/127.0.0.1:/')
if [ -z "$started" ]; then
  echo "Installed in $dir: Comm Head starts at the next sign-in."
elif ! command -v curl >/dev/null 2>&1; then
  echo "Installed in $dir: Comm Head started; its health is at https://$addr/v1/health"
else
  answer=""
  for _ in $(seq 1 20); do
    answer=$(printf 'header = "Authorization: Bearer %s"\n' "$token" |
      curl -sk -K - -o /dev/null -w '%{http_code}' "https://$addr/v1/health" || true)
    case $answer in 200 | 401) break ;; esac
    sleep 1
  done
  case $answer in
  200) echo "Installed in $dir: Comm Head answers on https://$addr." ;;
  401)
    echo "Installed in $dir, but Comm Head on $addr refuses the access token in $settings: is another Comm Head listening there?" >&2
    exit 1
    ;;
  *)
    echo "Installed in $dir, but Comm Head did not answer on https://$addr within 20 seconds: see $dir/commhead.log" >&2
    exit 1
    ;;
  esac
fi
if [ "$(uname -s)" = Darwin ]; then
  echo "macOS asks, the first time the driver reads or acts on a window, to allow it under Accessibility and Screen Recording."
fi
echo "Settings: $settings"
echo "Browser extension: install it by the browsers' policy, or load $dir/extension unpacked (Developer mode)."
echo
echo "To add this computer in the Console, give it:"
echo "  its address      https://<this computer's address>:${addr##*:}"
if [ -n "$made" ]; then
  echo "  its access token $made"
else
  echo "  its access token COMMHEAD_TOKEN in $settings"
fi
echo "  its fingerprint  $fingerprint"
