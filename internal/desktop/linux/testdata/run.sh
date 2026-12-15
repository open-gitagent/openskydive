#!/bin/sh
# Inside the test's container: bring up an X desktop with a window manager
# and the accessibility bus, then run the real-desktop test from /t, where
# make desktop-linux put the test binary and testdata. Arguments go to the
# test binary.
set -e
export DISPLAY=:99 HOME=/tmp/home XDG_RUNTIME_DIR=/tmp/run
mkdir -p "$HOME" "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
Xvfb :99 -screen 0 1280x800x24 -ac -nolisten tcp &
for _ in $(seq 1 50); do xdpyinfo >/dev/null 2>&1 && break; sleep 0.1; done
eval "$(dbus-launch --sh-syntax)"
export DBUS_SESSION_BUS_ADDRESS
# An app takes keys only once a window manager has made its window active,
# so nothing starts before the window manager says it runs.
fluxbox >/tmp/fluxbox.log 2>&1 &
for _ in $(seq 1 50); do
  xprop -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id' && break
  sleep 0.1
done
cd /t
exec env DRIVER_TEST_DESKTOP=1 ./linux.test -test.v -test.count=1 -test.run TestLinuxDesktop "$@"
