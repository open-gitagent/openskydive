#!/bin/sh
# Starts Comm Head with the settings in commhead.env beside it. The launch
# agent (macOS) or the desktop's autostart entry (Linux) runs it at
# sign-in; install.sh sets both up.
#
# To run it by hand, say after stopping the agent to watch the log:
#
#   ~/Library/Application\ Support/OpenSkydive/start.sh   # macOS
#   ~/.local/share/openskydive/start.sh                 # Linux
set -eu
here=$(cd "$(dirname "$0")" && pwd)

# Each line NAME=value is set in the environment as it is, never run as
# shell: "COMMHEAD_TOKEN=a$b" keeps the "$b". Empty lines and lines
# starting # are skipped.
while IFS= read -r line || [ -n "$line" ]; do
  case $line in
  "" | \#*) continue ;;
  *=*) export "${line%%=*}=${line#*=}" ;;
  esac
done <"$here/commhead.env"

# exec replaces this script with Comm Head, so the launch agent watches
# Comm Head itself.
exec "$here/commhead" serve
