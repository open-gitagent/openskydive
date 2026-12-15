# The desktop the Linux driver's real-desktop test runs on (make
# desktop-linux): an X server, a window manager, the accessibility bus, GTK
# for the fixture, and Chromium. The base image is pinned by its digest, as
# the Console's are; the packages apt installs are Debian 12's of the day.
FROM debian:12-slim@sha256:99c0b25c46d0214d5a2091092e7908907dcaecd6a962cde0ac700acee222b6f3
RUN apt-get update && apt-get install -y --no-install-recommends \
      xvfb x11-utils fluxbox dbus-x11 at-spi2-core \
      python3-gi gir1.2-gtk-3.0 chromium fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/*
# The test runs as root, where Chromium refuses to start without
# --no-sandbox, so "chromium" on the PATH adds it.
RUN printf '#!/bin/sh\nexec /usr/bin/chromium --no-sandbox "$@"\n' >/usr/local/bin/chromium \
    && chmod 755 /usr/local/bin/chromium
