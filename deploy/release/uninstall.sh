#!/bin/sh
# Removes the desktop agent from this macOS or Linux computer: stops Comm
# Head, removes what install.sh set up to start it, and deletes its folder,
# commhead.env included.
#
# The sessions' event files and the vault settings the Console sent, in
# Comm Head's cache folder (~/Library/Caches/commhead on macOS,
# ~/.cache/commhead on Linux), are left: an install again finds the vault
# settings there.
#
#   ~/Library/Application\ Support/OpenSkydive/uninstall.sh   # macOS
#   ~/.local/share/openskydive/uninstall.sh                 # Linux
set -eu
label=run.openskydive.commhead

# Find the folder and remove what starts Comm Head at sign-in: the launch
# agent on macOS (unloading it also stops Comm Head), the autostart entry
# on Linux.
case $(uname -s) in
Darwin)
  dir="$HOME/Library/Application Support/OpenSkydive"
  launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  rm -f "$HOME/Library/LaunchAgents/$label.plist"
  ;;
Linux)
  # The folder the autostart entry starts, else this script's own when
  # commhead.env is beside it, else the default: a shell whose
  # XDG_DATA_HOME is not the desktop's still finds the folder.
  entry="${XDG_CONFIG_HOME:-$HOME/.config}/autostart/openskydive.desktop"
  dir=$(sed -n 's|^Exec="\(.*\)/start\.sh"$|\1|p' "$entry" 2>/dev/null | tail -n 1)
  here=$(cd "$(dirname "$0")" && pwd)
  if [ -z "$dir" ] && [ -f "$here/commhead.env" ]; then dir=$here; fi
  if [ -z "$dir" ]; then dir="${XDG_DATA_HOME:-$HOME/.local/share}/openskydive"; fi
  rm -f "$entry"
  ;;
*)
  echo "uninstall.sh: this is $(uname -s); on Windows, run uninstall.ps1" >&2
  exit 1
  ;;
esac
# Remove the browser extension's host from each browser it was registered
# in; the extension itself is the browser's to remove.
host=run.openskydive.agent.json
for hosts in "$HOME/Library/Application Support/Google/Chrome/NativeMessagingHosts" \
  "$HOME/Library/Application Support/Microsoft Edge/NativeMessagingHosts" \
  "$HOME/Library/Application Support/Chromium/NativeMessagingHosts" \
  "$HOME/Library/Application Support/BraveSoftware/Brave-Browser/NativeMessagingHosts" \
  "$HOME/Library/Application Support/Mozilla/NativeMessagingHosts" \
  "${XDG_CONFIG_HOME:-$HOME/.config}/google-chrome/NativeMessagingHosts" \
  "${XDG_CONFIG_HOME:-$HOME/.config}/microsoft-edge/NativeMessagingHosts" \
  "${XDG_CONFIG_HOME:-$HOME/.config}/chromium/NativeMessagingHosts" \
  "${XDG_CONFIG_HOME:-$HOME/.config}/BraveSoftware/Brave-Browser/NativeMessagingHosts" \
  "$HOME/.mozilla/native-messaging-hosts"; do
  rm -f "$hosts/$host"
done
# Stop Comm Head, then delete the folder. start.sh replaces itself with
# Comm Head, so "<folder>/commhead serve" is the one command to stop, matched
# whole and from its start, the folder's own characters taken as they are:
# a looser pattern would also stop a person's editor open on commhead.env.
#
# The folder is first written the way start.sh runs Comm Head from it (cd,
# then pwd): "/home/x/data//openskydive" runs as
# "/home/x/data/openskydive/commhead serve".
if [ -d "$dir" ]; then dir=$(cd "$dir" && pwd); fi
running="^$(printf '%s' "$dir" | sed 's/[][\\.*^$+?(){}|]/\\&/g')/commhead serve$"
pkill -f "$running" 2>/dev/null || true
for _ in 1 2 3 4 5 6 7 8 9 10; do
  pgrep -f "$running" >/dev/null 2>&1 || break
  sleep 1
done
# A Comm Head still running keeps answering with the token it read, so the
# uninstall fails and keeps the folder rather than say it removed it.
if pgrep -f "$running" >/dev/null 2>&1; then
  echo "uninstall.sh: Comm Head still runs as \"$dir/commhead serve\"; $dir is kept" >&2
  exit 1
fi
rm -rf "$dir"
echo "Removed $dir"
